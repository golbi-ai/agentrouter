package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// shrinkRetryDelays makes the backoff instant for the duration of a test,
// restoring the package defaults afterwards. Tests that touch these
// package-level knobs must not use t.Parallel().
func shrinkRetryDelays(t *testing.T) {
	t.Helper()
	prevClaude, prevHTTP, prevCLI := claudeRetryBaseDelay, httpRetryBaseDelay, cliRetryBaseDelay
	claudeRetryBaseDelay, httpRetryBaseDelay, cliRetryBaseDelay = time.Millisecond, time.Millisecond, time.Millisecond
	t.Cleanup(func() {
		claudeRetryBaseDelay, httpRetryBaseDelay, cliRetryBaseDelay = prevClaude, prevHTTP, prevCLI
	})
}

// TestStartClaudeGated_SerializesLaunchWindow: N concurrent gated starts
// must each hold the gate for at least the settle window, so total elapsed
// is at least N×settle even though the commands themselves are instant.
func TestStartClaudeGated_SerializesLaunchWindow(t *testing.T) {
	prev := claudeSpawnSettle
	claudeSpawnSettle = 60 * time.Millisecond
	t.Cleanup(func() { claudeSpawnSettle = prev })

	const n = 3
	start := time.Now()
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cmd := exec.Command("git", "--version")
			if err := startClaudeGated(cmd); err != nil {
				errs[idx] = err
				return
			}
			errs[idx] = cmd.Wait()
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("gated start %d: %v", i, err)
		}
	}
	if elapsed := time.Since(start); elapsed < n*claudeSpawnSettle {
		t.Errorf("launches not serialized: %d starts took %s, want >= %s",
			n, elapsed, n*claudeSpawnSettle)
	}
}

func TestIsTransientClaudeErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"no-output sentinel", fmt.Errorf("exit status 1: %w", ErrNoOutput), true},
		{"api 429", errors.New(`exit status 1: API Error: 429 {"type":"rate_limit_error"}`), true},
		{"rate limit text", errors.New("exit status 1: Rate limit reached"), true},
		{"overloaded", errors.New("exit status 1: Overloaded"), true},
		{"529", errors.New("exit status 1: API Error: 529"), true},
		{"state-file collision", errors.New(`exit status 1: | stderr: EPERM: operation not permitted, rename 'C:\Users\x\.claude.json.tmp'`), true},
		{"prompt too long", errors.New("exit status 1: Prompt is too long"), false},
		{"timeout", errors.New("claude timed out after 15m0s"), false},
		{"generic failure", errors.New("exit status 1: something broke"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTransientClaudeErr(tc.err); got != tc.want {
				t.Errorf("isTransientClaudeErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// swapInvokeRaw substitutes the runRaw seam for a test.
func swapInvokeRaw(t *testing.T, fn func(Opts) (runResult, error)) {
	t.Helper()
	prev := invokeRaw
	invokeRaw = fn
	t.Cleanup(func() { invokeRaw = prev })
}

func TestRunRawWithRetry_TransientThenSuccess(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	swapInvokeRaw(t, func(Opts) (runResult, error) {
		calls++
		if calls < 3 {
			return runResult{}, errors.New("exit status 1: Overloaded")
		}
		return runResult{Text: "ok"}, nil
	})

	res, err := runRawWithRetry(Opts{})
	if err != nil {
		t.Fatalf("runRawWithRetry: %v", err)
	}
	if res.Text != "ok" || calls != 3 {
		t.Errorf("Text=%q calls=%d, want ok/3", res.Text, calls)
	}
}

func TestRunRawWithRetry_PermanentFailsImmediately(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	swapInvokeRaw(t, func(Opts) (runResult, error) {
		calls++
		return runResult{}, errors.New("exit status 1: Prompt is too long")
	})

	if _, err := runRawWithRetry(Opts{}); err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Errorf("permanent failure retried: %d calls, want 1", calls)
	}
}

func TestRunRawWithRetry_TransientExhaustsBudget(t *testing.T) {
	shrinkRetryDelays(t)
	calls := 0
	swapInvokeRaw(t, func(Opts) (runResult, error) {
		calls++
		return runResult{}, errors.New("exit status 1: API Error: 429")
	})

	_, err := runRawWithRetry(Opts{})
	if err == nil {
		t.Fatal("want error after budget exhausted")
	}
	if calls != llmRetryAttempts {
		t.Errorf("calls = %d, want %d", calls, llmRetryAttempts)
	}
}

func TestRunRawWithRetry_ContextEndsDuringBackoff(t *testing.T) {
	// Full-size backoff, cancelled context: the sleep must abort and the
	// original error return without waiting out the delay.
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	swapInvokeRaw(t, func(Opts) (runResult, error) {
		calls++
		return runResult{}, errors.New("exit status 1: Overloaded")
	})

	start := time.Now()
	_, err := runRawWithRetry(Opts{Ctx: ctx})
	if err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1 (no retry once ctx is done)", calls)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("backoff did not abort on dead context (took %s)", elapsed)
	}
}

func TestDoWithRetry_TransientThenSuccess(t *testing.T) {
	shrinkRetryDelays(t)
	var bodies []string
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if hits < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "done")
	}))
	defer srv.Close()

	a := &anthropic{apiKey: "k", baseURL: srv.URL, model: "m"}
	resp, err := a.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	_ = resp
	// The 200 body is not a valid anthropic envelope, so Complete errors on
	// unmarshal — irrelevant here. What matters: three attempts arrived and
	// every retry carried the full request body (GetBody refresh).
	_ = err
	if hits != 3 {
		t.Fatalf("server hits = %d, want 3", hits)
	}
	for i := 1; i < len(bodies); i++ {
		if bodies[i] != bodies[0] || bodies[i] == "" {
			t.Errorf("attempt %d body diverged or empty: %q vs %q", i+1, bodies[i], bodies[0])
		}
	}
}

func TestDoWithRetry_FinalResponseBodyIntact(t *testing.T) {
	shrinkRetryDelays(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"error":{"type":"rate_limit","message":"slow down"}}`)
	}))
	defer srv.Close()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := doWithRetry("test", req)
	if err != nil {
		t.Fatalf("doWithRetry: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Errorf("status = %d, want 429 surfaced after exhaustion", resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	if string(b) == "" {
		t.Error("final response body was consumed; callers need it for the error detail")
	}
}

func TestDoWithRetry_ClientErrorNoRetry(t *testing.T) {
	shrinkRetryDelays(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL, nil)
	resp, err := doWithRetry("test", req)
	if err != nil {
		t.Fatalf("doWithRetry: %v", err)
	}
	resp.Body.Close()
	if hits != 1 {
		t.Errorf("400 was retried: %d hits, want 1", hits)
	}
}

func TestRetryAfterDelay(t *testing.T) {
	h := http.Header{}
	if d := retryAfterDelay(h); d != 0 {
		t.Errorf("absent header: %s, want 0", d)
	}
	h.Set("Retry-After", "7")
	if d := retryAfterDelay(h); d != 7*time.Second {
		t.Errorf("delta-seconds: %s, want 7s", d)
	}
	h.Set("Retry-After", "3600")
	if d := retryAfterDelay(h); d != httpRetryAfterCap {
		t.Errorf("uncapped: %s, want cap %s", d, httpRetryAfterCap)
	}
	h.Set("Retry-After", time.Now().Add(5*time.Second).UTC().Format(http.TimeFormat))
	if d := retryAfterDelay(h); d <= 0 || d > 6*time.Second {
		t.Errorf("http-date: %s, want ~5s", d)
	}
	h.Set("Retry-After", "garbage")
	if d := retryAfterDelay(h); d != 0 {
		t.Errorf("unparseable: %s, want 0", d)
	}
}
