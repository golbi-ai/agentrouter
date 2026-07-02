package llm

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Bounded transient retry for the HTTP providers (anthropic, openai,
// gemini), mirroring the claude CLI's policy in claude_resilience.go:
// same attempt budget, same backoff-with-jitter, retries inside the
// caller's context, surfaced to stderr. Only throttling and server-side
// transient statuses retry; 4xx client errors (bad key, bad request,
// prompt too long) fail immediately as they do today, and transport-level
// errors keep their existing fail-fast behavior.

// httpRetryBaseDelay is the first backoff delay for HTTP retries. A var so
// tests can shrink it.
var httpRetryBaseDelay = 2 * time.Second

// httpRetryAfterCap bounds how long a server-supplied Retry-After header
// can push a single backoff, keeping retries inside the shared per-call
// LLM time budget rather than parking on an hour-long hint.
const httpRetryAfterCap = 30 * time.Second

// retryableHTTPStatus reports whether a response status is worth a bounded
// retry: throttling (429), Anthropic's overloaded (529), and the transient
// 5xx family a healthy endpoint recovers from.
func retryableHTTPStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, // 429
		http.StatusInternalServerError, // 500
		http.StatusBadGateway,          // 502
		http.StatusServiceUnavailable,  // 503
		529:                            // Anthropic "overloaded"
		return true
	}
	return false
}

// doWithRetry issues req via the shared httpClient, retrying bounded times
// on retryable statuses. The caller's fully-built request is reused: retry
// attempts clone it and refresh the body via GetBody (always available —
// every provider builds its request from a bytes.Reader). On the final
// attempt the response is returned untouched, body intact, so the caller's
// existing status handling and error formatting stay exactly as they are.
// name is the provider prefix for the stderr retry notice.
func doWithRetry(name string, req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	for attempt := 1; ; attempt++ {
		attemptReq := req
		if attempt > 1 {
			attemptReq = req.Clone(ctx)
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return nil, fmt.Errorf("refreshing request body for retry: %w", err)
				}
				attemptReq.Body = body
			}
		}
		resp, err := httpClient.Do(attemptReq)
		if err != nil {
			// Transport errors keep the pre-retry fail-fast behavior.
			return nil, err
		}
		if !retryableHTTPStatus(resp.StatusCode) || attempt >= llmRetryAttempts {
			return resp, nil
		}

		// Drain a bounded prefix and close before sleeping so the
		// connection is reusable and the ctx-death path below can still
		// surface the status detail.
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()

		delay := retryDelay(attempt, httpRetryBaseDelay)
		if ra := retryAfterDelay(resp.Header); ra > delay {
			delay = ra
		}
		fmt.Fprintf(os.Stderr, "  llm: %s HTTP %d (attempt %d/%d), retrying in %s\n",
			name, resp.StatusCode, attempt, llmRetryAttempts, delay.Round(time.Second))
		if !sleepCtx(ctx, delay) {
			return nil, fmt.Errorf("HTTP %d: %s (context ended during retry backoff)",
				resp.StatusCode, strings.TrimSpace(string(detail)))
		}
	}
}

// retryAfterDelay parses a Retry-After header (delta-seconds or HTTP-date)
// into a wait duration, capped at httpRetryAfterCap. Zero when absent or
// unparseable.
func retryAfterDelay(h http.Header) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.Atoi(v); err == nil {
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(v); err == nil {
		d = time.Until(t)
	}
	if d < 0 {
		return 0
	}
	if d > httpRetryAfterCap {
		return httpRetryAfterCap
	}
	return d
}
