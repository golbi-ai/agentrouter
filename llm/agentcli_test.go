package llm

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestHelperProcess is the fault-injection subprocess for the agent-CLI seam
// tests: not a real test, it runs only when GO_WANT_HELPER_PROCESS=1 (set by
// helperCmd) and exits with output/status driven by HELPER_MODE. This is the
// standard os/exec helper-process pattern — it lets the seam's retry be
// exercised without any real agent-CLI binary on PATH.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	switch os.Getenv("HELPER_MODE") {
	case "ok":
		fmt.Fprint(os.Stdout, "final answer")
	case "transient":
		// A recognized transient signature (429 / rate limit) on a non-zero
		// exit — retry-eligible on batch paths.
		fmt.Fprint(os.Stderr, "API Error: 429 rate limit reached")
		os.Exit(1)
	case "permanent":
		// An unrecognized failure — permanent, never retried.
		fmt.Fprint(os.Stderr, "Prompt is too long")
		os.Exit(1)
	case "empty":
		// Exit 0 with no stdout: a successful-but-empty completion.
	case "ansi":
		// Raw-non-empty output that cleans to empty (all ANSI), the kiro case.
		fmt.Fprint(os.Stdout, "\x1b[0m\x1b[38;5;2m")
	}
	os.Exit(0)
}

// helperCmd builds a command that re-execs the test binary into
// TestHelperProcess with the given fault-injection mode.
func helperCmd(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", "HELPER_MODE="+mode)
	return cmd
}

// TestRunSingleShot_BatchTransientThenSuccess: one transient failure inside a
// batch does not fail the call — the seam retries and the next attempt wins.
// This is the plain single-shot adapter class (agy/kiro Complete).
func TestRunSingleShot_BatchTransientThenSuccess(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	out, err := runSingleShot("codex cli", nil, batchRetry(transientCLISignatures), func() *exec.Cmd {
		calls++
		if calls == 1 {
			return helperCmd("transient")
		}
		return helperCmd("ok")
	})
	if err != nil {
		t.Fatalf("runSingleShot: %v", err)
	}
	if out != "final answer" || calls != 2 {
		t.Errorf("out=%q calls=%d, want \"final answer\"/2", out, calls)
	}
}

// TestRunSingleShot_UnrecognizedNoRetry: an unrecognized failure is permanent
// and is not retried (default-permanent classification).
func TestRunSingleShot_UnrecognizedNoRetry(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	_, err := runSingleShot("codex cli", nil, batchRetry(transientCLISignatures), func() *exec.Cmd {
		calls++
		return helperCmd("permanent")
	})
	if err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Errorf("unrecognized failure retried: %d calls, want 1", calls)
	}
}

// TestRunSingleShot_EmptyOutputErrorsAndRetries: an exit-0 empty stdout
// surfaces as errCLIEmptyOutput naming the adapter and is retry-eligible on
// the batch path — it recovers if a later attempt succeeds, and is capped at a
// single probe retry (cliEmptyMaxRetries) rather than the full transient budget
// because an empty-success completion is near-deterministic.
func TestRunSingleShot_EmptyOutputErrorsAndRetries(t *testing.T) {
	shrinkRetryDelays(t)

	// Empty then ok: the empty-success error is retried and the batch recovers.
	calls := 0
	out, err := runSingleShot("opencode cli", nil, batchRetry(transientCLISignatures), func() *exec.Cmd {
		calls++
		if calls == 1 {
			return helperCmd("empty")
		}
		return helperCmd("ok")
	})
	if err != nil {
		t.Fatalf("empty-then-ok: %v", err)
	}
	if out != "final answer" || calls != 2 {
		t.Errorf("out=%q calls=%d, want \"final answer\"/2", out, calls)
	}

	// Persistent empty: capped at one retry (not the full shared budget),
	// surfacing errCLIEmptyOutput named.
	calls = 0
	_, err = runSingleShot("opencode cli", nil, batchRetry(transientCLISignatures), func() *exec.Cmd {
		calls++
		return helperCmd("empty")
	})
	if !errors.Is(err, errCLIEmptyOutput) {
		t.Fatalf("err = %v, want errCLIEmptyOutput", err)
	}
	if !strings.Contains(err.Error(), "opencode cli") {
		t.Errorf("error should name the adapter: %v", err)
	}
	if calls != cliEmptyMaxRetries+1 {
		t.Errorf("calls = %d, want %d (empty-success capped at one retry)", calls, cliEmptyMaxRetries+1)
	}
}

// TestRunSingleShot_AgenticRunNoRetry: the workspace-mutating agentic Run
// variant (runOnce) is never replayed, even on a transient failure.
func TestRunSingleShot_AgenticRunNoRetry(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	_, err := runSingleShot("agy agent", nil, runOnce, func() *exec.Cmd {
		calls++
		return helperCmd("transient")
	})
	if err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Errorf("agentic Run retried: %d calls, want 1", calls)
	}
}

// TestRunSingleShot_CleanToEmptyErrors: kiro's clean transform runs before the
// empty check, so all-ANSI output (raw-non-empty, cleans to empty) surfaces as
// errCLIEmptyOutput and is retry-eligible — capped at one probe like any
// empty-success case.
func TestRunSingleShot_CleanToEmptyErrors(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	_, err := runSingleShot("kiro cli", nil, batchRetry(transientCLISignatures).withClean(cleanKiroOutput), func() *exec.Cmd {
		calls++
		return helperCmd("ansi")
	})
	if !errors.Is(err, errCLIEmptyOutput) {
		t.Fatalf("err = %v, want errCLIEmptyOutput", err)
	}
	if calls != cliEmptyMaxRetries+1 {
		t.Errorf("calls = %d, want %d (clean-to-empty retry-eligible, capped at one probe)", calls, cliEmptyMaxRetries+1)
	}
}

// TestIsTransientCLIErr pins the seam's transient classifier.
func TestIsTransientCLIErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"empty-success sentinel", fmt.Errorf("codex cli: %w", errCLIEmptyOutput), true},
		{"429", errors.New("codex cli: exit status 1 (stderr: API Error: 429)"), true},
		{"rate limit", errors.New("pi cli: exit status 1 (stderr: rate limit reached)"), true},
		{"overloaded", errors.New("opencode cli: exit status 1 (stderr: Overloaded)"), true},
		{"sqlite lock", errors.New("kiro cli: exit status 1 (stderr: database is locked)"), true},
		{"permanent", errors.New("codex cli: exit status 1 (stderr: Prompt is too long)"), false},
		{"timeout", errors.New("codex cli: timed out"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientCLIErr(tc.err, transientCLISignatures); got != tc.want {
				t.Errorf("isTransientCLIErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
