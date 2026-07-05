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

// runSingleShot runs a fully-wired command to completion and returns its
// trimmed stdout. ctx (which must be the context the command was created
// with, or nil) shapes a deadline expiry into "<name>: timed out"; other
// failures append trimmed stderr. name prefixes all errors, e.g. "agy cli".
func runSingleShot(name string, ctx context.Context, cmd *exec.Cmd) (string, error) {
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
	return strings.TrimSpace(stdout.String()), nil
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
