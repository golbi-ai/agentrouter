package llm

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// This file holds two provider-internal resilience mechanisms for the claude
// CLI. Both live behind the provider seam — no batch call site or neutral-API
// surface knows they exist:
//
//   - a spawn gate serializing the process-launch window, because the CLI
//     rewrites its global state file (~/.claude.json) through a fixed-name
//     temp file on startup, and two processes launched simultaneously race
//     on that path and one dies (observed under a concurrency-4 batch pool
//     driving many claude CLI calls at once);
//   - a bounded retry on recognized-transient failures, covering what the
//     gate cannot: exit-time state-file rewrites, collisions with claude
//     processes launched outside this gate, and API-side 429/overloaded
//     blips.
//
// The gate covers every claude spawn in this package (batch, agentic,
// streaming provider). A caller-built interactive chat REPL over BuildArgs
// stays outside it deliberately: it is one human-driven process per session,
// not a fan-out participant. The gate stays claude-only (claude-spawn-
// serialization-gate); no other agent CLI has an observed fixed-name-temp
// startup race, so the retry — not serialization — is their mitigation.
//
// The bounded-retry building blocks below (the shared attempt budget,
// retryDelay's jittered backoff, sleepCtx, truncateErr) are no longer
// claude-only: the agent-CLI seam (agentcli.go's runSingleShot) and the HTTP
// providers (http_retry.go) reuse them under the one shared policy
// (llm-transient-failure-retry). runRawWithRetry here is the claude batch
// path's own wrapper over runRaw.

// claudeSpawnMu serializes claude process launches within this process. It
// cannot protect against foreign writers (another process using this
// package, the operator's own interactive session) — the transient retry is
// the answer there.
var claudeSpawnMu sync.Mutex

// claudeSpawnSettle is how long the gate stays held after a successful
// Start, giving the CLI time to finish its startup state-file rewrite
// before the next claude process launches. The cost is (N-1)×settle per
// batch — milliseconds against multi-minute LLM calls. A var so tests can
// shrink it.
var claudeSpawnSettle = 500 * time.Millisecond

// startClaudeGated starts cmd under the spawn gate. On Start failure the
// gate releases immediately (nothing launched, nothing to settle).
func startClaudeGated(cmd *exec.Cmd) error {
	claudeSpawnMu.Lock()
	defer claudeSpawnMu.Unlock()
	if err := cmd.Start(); err != nil {
		return err
	}
	time.Sleep(claudeSpawnSettle)
	return nil
}

// Retry policy for the batch entry points (Run, runJSON). Deliberately
// bounded and deliberately narrow: an unrecognized failure is treated as
// permanent by default, because claude-cli-error-surfacing's ambiguity is
// real — an empty-output exit is usually transient but can be a terminal
// billing failure, and an unbounded or broad retry would loop against it.
// Streaming and agentic runs are not retried here: replaying a mid-stream
// or multi-turn run is not a safe transparent operation the way re-issuing
// a single-shot batch prompt is.
// llmRetryAttempts is the total number of attempts (1 initial + 2 retries)
// for the claude CLI, the agent-CLI seam (agentcli.go), and the HTTP retry
// paths — the one shared budget under llm-transient-failure-retry.
const llmRetryAttempts = 3

// retryFactor multiplies the delay between successive retries.
const retryFactor = 4

// claudeRetryBaseDelay is the first backoff delay for claude CLI retries;
// each subsequent retry multiplies by retryFactor, with ±25% jitter so a
// batch pool's cells don't re-collide in lockstep. A var so tests can
// shrink it.
var claudeRetryBaseDelay = 2 * time.Second

// transientClaudeSignatures are the error-detail substrings recognized as
// transient. The detail is assembled by cliErrorDetail (envelope result,
// then stdout, then stderr), so these match what the CLI actually reports
// for API-side throttling and for the concurrent-instance state-file
// collision. Keep this list narrow — see the retry-policy comment above.
var transientClaudeSignatures = []string{
	"429",
	"rate limit",
	"rate_limit",
	"overloaded",
	"529",
	".claude.json", // concurrent-instance state-file collision
}

// isTransientClaudeErr reports whether a batch invocation failure is worth
// a bounded retry. ErrNoOutput is included: its own message advises
// retry-then-check-credits, and a bounded retry is exactly that advice —
// the terminal-billing case simply fails again twice, cheaply.
func isTransientClaudeErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNoOutput) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, sig := range transientClaudeSignatures {
		if strings.Contains(msg, sig) {
			return true
		}
	}
	return false
}

// invokeRaw is the injectable seam over runRaw so the retry loop is
// testable without a claude binary on PATH.
var invokeRaw = runRaw

// runRawWithRetry wraps runRaw with the bounded transient retry. Retries
// stay inside the caller's context: the backoff sleep aborts when the
// context ends, and a context-deadline failure surfaces as the timeout
// error runRaw already builds (which is not classified transient). Each
// retry is surfaced to stderr — the calling application's LLM correction
// loops are visible, never silent.
func runRawWithRetry(opts Opts) (runResult, error) {
	var lastErr error
	for attempt := 1; ; attempt++ {
		result, err := invokeRaw(opts)
		if err == nil {
			return result, nil
		}
		lastErr = err
		if attempt >= llmRetryAttempts || !isTransientClaudeErr(err) {
			return runResult{}, lastErr
		}
		delay := retryDelay(attempt, claudeRetryBaseDelay)
		fmt.Fprintf(os.Stderr, "  llm: transient claude failure (attempt %d/%d), retrying in %s: %s\n",
			attempt, llmRetryAttempts, delay.Round(time.Second), truncateErr(lastErr, 200))
		if !sleepCtx(opts.Ctx, delay) {
			return runResult{}, lastErr
		}
	}
}

// retryDelay computes the backoff for the given attempt (1-based) from the
// given base, with ±25% jitter.
func retryDelay(attempt int, base time.Duration) time.Duration {
	d := base
	for i := 1; i < attempt; i++ {
		d *= retryFactor
	}
	jitter := 1 + (rand.Float64()-0.5)/2 // 0.75 – 1.25
	return time.Duration(float64(d) * jitter)
}

// sleepCtx sleeps for d, aborting early (returning false) when ctx ends
// first. A nil ctx sleeps unconditionally.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if ctx == nil {
		time.Sleep(d)
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// truncateErr renders err bounded to n bytes for a one-line notice.
func truncateErr(err error, n int) string {
	s := err.Error()
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
