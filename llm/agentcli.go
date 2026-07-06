package llm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// Shared plumbing for agent-CLI subprocess adapters (claude, agy, and the
// other agent CLIs). Each adapter owns its binary name, flag vocabulary,
// env-strip list, and output parsing; these helpers hold the invocation
// scaffolding that is identical across adapters so it cannot drift per
// adapter. All helpers are unexported: they are implementation detail, not
// part of the package's committed public surface.

// stripEnv returns a copy of os.Environ() with the named variables removed,
// so a CLI subprocess authenticates and routes only via its own stored
// credentials, never the caller's ambient environment. Adapters pass their
// vendor's routing/auth variables as a set (claude-subprocess-env-isolation).
func stripEnv(strip []string) []string {
	env := os.Environ()
	return slices.DeleteFunc(env, func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		return slices.Contains(strip, key)
	})
}

// flattenRequest merges a Request into a single prompt string for CLIs with
// no native system-prompt or conversation channel: the system text first,
// then each turn prefixed with its role label.
func flattenRequest(req Request) string {
	var b strings.Builder
	if req.System != "" {
		b.WriteString(req.System)
		b.WriteString("\n\n")
	}
	for i, m := range req.Messages {
		if i > 0 {
			b.WriteString("\n\n")
		}
		switch m.Role {
		case RoleAssistant:
			b.WriteString("Assistant: ")
		case RoleUser:
			b.WriteString("User: ")
		}
		b.WriteString(m.Content)
	}
	return b.String()
}

// combinePrompts joins an optional system prompt and the user prompt for
// single-shot agent runs on CLIs with no --append-system-prompt analogue.
func combinePrompts(system, user string) string {
	if system == "" {
		return user
	}
	return system + "\n\n" + user
}

// cliWaitDelay bounds Wait after a spawn's context is cancelled (or after
// the process exits with I/O pipes still open). On Windows several agent
// CLIs resolve to a .cmd shim whose real work happens in a node grandchild:
// killing the direct child at a context deadline orphans node, which still
// holds the pipe write ends and would otherwise block Wait — and with it
// the caller — until it exits on its own, possibly never (observed as a
// seed --from-code area scan hanging forever past its 15-minute budget).
// WaitDelay force-closes the pipes after this grace period. It is not an
// operation timeout: it starts only once the caller's own context has
// ended or the process has exited, so cancellation contracts are unchanged
// (pkg-llm-caching-contract's no-hardcoded-timeout rule holds). Every
// context-bearing spawn in the package must set it — the shared helpers
// below apply it to their commands; direct spawn sites set it themselves.
const cliWaitDelay = 10 * time.Second

// errCLIEmptyOutput marks an agent-CLI subprocess that exited 0 (success) yet
// produced empty output — a successful-but-empty completion. It is a distinct
// class from claude's ErrNoOutput (which is a non-zero exit): here the process
// claims success but returned nothing usable, and that must never flow
// downstream as empty input to a map-reduce fan-out. It is retry-eligible on
// the batch paths (llm-transient-failure-retry, extended to the agent-CLI
// seam); the agentic Run paths surface it but do not replay.
var errCLIEmptyOutput = errors.New("produced empty output")

// transientCLISignatures are the error-detail substrings recognized as
// transient across the agent CLIs' upstream providers and local state stores.
// Kept narrow and default-permanent per llm-transient-failure-retry: only
// recognized throttling / overload / shared-store-contention classes retry;
// an unrecognized failure is permanent. The sqlite-lock markers cover the
// shared-store contention (codex's ~/.codex, kiro's data.sqlite3 next to the
// binary) that the spawn gate is deliberately NOT extended to serialize
// (claude-spawn-serialization-gate stays claude-only) — the retry is the
// mitigation there instead.
var transientCLISignatures = []string{
	"429",
	"rate limit",
	"rate_limit",
	"overloaded",
	"529",
	"503",
	"service unavailable",
	"too many requests",
	"database is locked",
	"database is busy",
}

// cliRetryBaseDelay is the first backoff delay for the agent-CLI seam's
// bounded transient retry; each subsequent retry multiplies by retryFactor
// with ±25% jitter (retryDelay), mirroring the claude and HTTP paths. A var
// so tests can shrink it (resilience_test.shrinkRetryDelays).
var cliRetryBaseDelay = 2 * time.Second

// cliEmptyMaxRetries caps retries of the empty-success sentinel on batch paths
// to a single probe, even when the shared transient budget (llmRetryAttempts)
// is larger. An exit-0-empty completion is near-deterministic: one retry
// separates a transient blip from a permanent empty result, and further probes
// only loop against a permanent condition (empty-output-as-provider-error,
// mirroring gemini's geminiEmptyRetryAttempts one-probe bound). Recognized
// transient signatures keep the full budget; only the sentinel is capped here.
const cliEmptyMaxRetries = 1

// cliRetryPolicy configures runSingleShot's bounded transient retry and its
// empty-success guard. attempts is the total attempt count (1 = single-shot,
// no retry). transient lists the error-detail substrings treated as
// retryable; the empty-success sentinel is always retryable. clean, when set,
// normalizes the trimmed stdout before the empty-success check runs — kiro's
// ANSI strip is the case that needs it (raw output is non-empty but cleans to
// empty).
type cliRetryPolicy struct {
	attempts  int
	transient []string
	clean     func(string) string
}

// batchRetry is the policy for batch Complete paths: the shared bounded
// attempt budget, retrying the given transient signatures plus the empty-
// success sentinel. A single-shot batch prompt is safe to re-issue
// transparently, so batch completions retry like the claude batch path.
func batchRetry(transient []string) cliRetryPolicy {
	return cliRetryPolicy{attempts: llmRetryAttempts, transient: transient}
}

// runOnce is the policy for workspace-mutating agentic Run paths: exactly one
// attempt, never replayed. Replaying an agent run that may already have
// mutated the tree is not the transparent operation a batch re-issue is
// (llm-transient-failure-retry, claude_resilience). The empty-success guard
// still fires; it is just not retried.
var runOnce = cliRetryPolicy{attempts: 1}

// withClean returns a copy of the policy with the output normalizer set.
func (p cliRetryPolicy) withClean(f func(string) string) cliRetryPolicy {
	p.clean = f
	return p
}

// runSingleShot runs a command to completion and returns its trimmed (and
// optionally cleaned) stdout, applying policy's bounded transient retry.
// build rebuilds the command and its stdin for each attempt, because an
// exec.Cmd and its stdin Reader are single-use and cannot be replayed — the
// factory is what makes the retry possible. ctx (the context the commands are
// created with, or nil) shapes a deadline expiry into "<name>: timed out";
// other failures append trimmed stderr. A successful exit with empty output
// surfaces as errCLIEmptyOutput naming the adapter. name prefixes all errors,
// e.g. "agy cli".
func runSingleShot(name string, ctx context.Context, policy cliRetryPolicy, build func() *exec.Cmd) (string, error) {
	attempts := policy.attempts
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	emptyRetries := 0
	for attempt := 1; ; attempt++ {
		out, err := runSingleShotOnce(name, ctx, policy.clean, build())
		if err == nil {
			return out, nil
		}
		lastErr = err
		if attempt >= attempts || !isTransientCLIErr(err, policy.transient) {
			return "", lastErr
		}
		// The empty-success sentinel is near-deterministic, so it gets at most
		// one retry even under the larger shared batch budget: one probe
		// separates a transient blip from a permanent empty completion and more
		// only loop against it (cliEmptyMaxRetries). Recognized transient
		// signatures keep the full budget.
		if errors.Is(err, errCLIEmptyOutput) {
			if emptyRetries >= cliEmptyMaxRetries {
				return "", lastErr
			}
			emptyRetries++
		}
		delay := retryDelay(attempt, cliRetryBaseDelay)
		fmt.Fprintf(os.Stderr, "  llm: transient %s failure (attempt %d/%d), retrying in %s: %s\n",
			name, attempt, attempts, delay.Round(time.Second), truncateErr(lastErr, 200))
		if !sleepCtx(ctx, delay) {
			return "", lastErr
		}
	}
}

// runSingleShotOnce runs one attempt of a fully-wired command and normalizes
// its result. See runSingleShot for the ctx and empty-output contracts.
func runSingleShotOnce(name string, ctx context.Context, clean func(string) string, cmd *exec.Cmd) (string, error) {
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = cliWaitDelay
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The process itself exited successfully; only inherited pipe
		// write ends (an orphaned grandchild) stayed open past the grace
		// period. The child's output is complete — treat as success.
		err = nil
	}
	if err != nil {
		if ctx != nil && ctx.Err() == context.DeadlineExceeded {
			return "", fmt.Errorf("%s: timed out", name)
		}
		return "", fmt.Errorf("%s: %w (stderr: %s)", name, err, strings.TrimSpace(stderr.String()))
	}
	out := strings.TrimSpace(stdout.String())
	if clean != nil {
		out = clean(out)
	}
	// A successful exit with empty output is a failure at the provider seam:
	// it must never flow downstream as empty map-reduce input. The empty
	// check runs after the ErrWaitDelay success-normalization above and after
	// any clean transform (kiro's all-ANSI output cleans to empty).
	if out == "" {
		return "", fmt.Errorf("%s: %w", name, errCLIEmptyOutput)
	}
	return out, nil
}

// isTransientCLIErr reports whether a runSingleShot failure is worth a bounded
// retry: the empty-success sentinel, or a recognized transient substring from
// the adapter's signature list.
func isTransientCLIErr(err error, signatures []string) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errCLIEmptyOutput) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, sig := range signatures {
		if strings.Contains(msg, strings.ToLower(sig)) {
			return true
		}
	}
	return false
}

// startLineStream starts an already-wired command and returns a Stream that
// yields each stdout line as an appended chunk — the pseudo-streaming shape
// for CLIs with no incremental output format. cancel must tear down the
// command's context; Close cancels and kills the subprocess.
func startLineStream(name string, cmd *exec.Cmd, cancel context.CancelFunc) (Stream, error) {
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = cliWaitDelay
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("%s: stdout pipe: %w", name, err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("%s: start: %w", name, err)
	}

	s := newChanStream(64, func() { cancel(); _ = cmd.Process.Kill() })
	go func() {
		defer func() { _ = cmd.Wait() }()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			s.push(scanner.Text() + "\n")
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("%s: read stream: %w", name, err))
			return
		}
		s.finish(Response{}, nil)
	}()
	return s, nil
}
