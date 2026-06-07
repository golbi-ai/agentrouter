//go:build integration

// Integration tests make real provider calls. They are gated behind the
// `integration` build tag so they never run in the default unit suite:
//
//	go test -tags integration ./pkg/llm/
//
// Each test skips unless its precondition is met: ClaudeCLI needs the claude
// binary in PATH; the OpenAI-compatible test needs OPENROUTER_API_KEY (a :free
// model costs nothing per token); Anthropic needs ANTHROPIC_API_KEY.
package llm_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/golbi-ai/decide/pkg/llm"
)

const pingPrompt = "Reply with only the single word: pong"

func testCtx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	return c
}

// isRateLimit reports whether err is an upstream rate-limit (HTTP 429). Free
// models are shared and frequently rate-limited; that's an environmental
// condition, not a code defect — the request/auth/parse path is still exercised.
func isRateLimit(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "429") || strings.Contains(msg, "rate-limit") || strings.Contains(msg, "rate limit")
}

// skipIfRateLimited turns an upstream 429 into a skip, so a rate limit on a
// shared free model never fails CI.
func skipIfRateLimited(t *testing.T, err error) {
	t.Helper()
	if isRateLimit(err) {
		t.Skipf("provider rate-limited (free tier): %v", err)
	}
}

// openRouterFreeModels is a curated list of general-purpose instruct :free
// models, tried in order with rate-limit fallback by TestIntegrationOpenAICompatible.
// A curated list is required because OpenRouter's free pool also contains models
// that don't follow a plain instruction — guard/safety models (e.g.
// nvidia/nemotron-3.5-content-safety:free returns a "User Safety: safe" verdict)
// and reasoning models (output in reasoning_content, empty content). The
// openrouter/free auto-router can route to those and hard-fail the test, while a
// single pinned model risks consistent 429s — fallback across a curated instruct
// list avoids both. Override with OPENROUTER_FREE_MODEL to force a single model.
// The free catalog churns; refresh from OpenRouter /models filtered to :free
// instruct when entries 404.
var openRouterFreeModels = []string{
	"meta-llama/llama-3.3-70b-instruct:free",
	"qwen/qwen3-next-80b-a3b-instruct:free",
	"google/gemma-4-31b-it:free",
	"meta-llama/llama-3.2-3b-instruct:free",
}

func assertCompletes(t *testing.T, p llm.Provider) {
	t.Helper()
	resp, err := p.Complete(testCtx(t), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: pingPrompt}},
	})
	skipIfRateLimited(t, err)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if !strings.Contains(strings.ToLower(resp.Text), "pong") {
		t.Errorf("Complete text = %q, want it to contain 'pong'", resp.Text)
	}
	t.Logf("Complete ok: %q stats=%+v", resp.Text, resp.Stats)
}

func assertStreams(t *testing.T, p llm.Provider) {
	t.Helper()
	s, err := p.Stream(testCtx(t), llm.Request{
		Messages: []llm.Message{{Role: llm.RoleUser, Content: pingPrompt}},
	})
	skipIfRateLimited(t, err)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	defer s.Close()

	var buf strings.Builder
	for s.Next() {
		if c := s.Chunk(); c.Replace {
			buf.Reset()
			buf.WriteString(c.Text)
		} else {
			buf.WriteString(c.Text)
		}
	}
	if err := s.Err(); err != nil {
		skipIfRateLimited(t, err)
		t.Fatalf("Stream err: %v", err)
	}
	got := buf.String()
	if got == "" {
		got = s.Response().Text
	}
	if !strings.Contains(strings.ToLower(got), "pong") {
		t.Errorf("Stream text = %q, want it to contain 'pong'", got)
	}
	t.Logf("Stream ok: %q", got)
}

func TestIntegrationClaudeCLI(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude binary not in PATH")
	}
	p := llm.NewClaudeCLI("")
	assertCompletes(t, p)
	assertStreams(t, p)
}

func TestIntegrationOpenAICompatible(t *testing.T) {
	key := os.Getenv("OPENROUTER_API_KEY")
	if key == "" {
		t.Skip("OPENROUTER_API_KEY not set")
	}

	models := openRouterFreeModels
	if m := os.Getenv("OPENROUTER_FREE_MODEL"); m != "" {
		models = []string{m} // explicit override: a single model, no fallback
	}

	// Try each curated instruct model in turn; a 429 rolls to the next. The
	// first model that responds handles both Complete and Stream. If every model
	// is rate-limited, skip (environmental, not a code defect).
	var lastRate error
	for _, model := range models {
		p, err := llm.NewOpenAI("https://openrouter.ai/api/v1", key, model)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := p.Complete(testCtx(t), llm.Request{
			Messages: []llm.Message{{Role: llm.RoleUser, Content: pingPrompt}},
		})
		if isRateLimit(err) {
			lastRate = err
			t.Logf("model %s rate-limited, trying next", model)
			continue
		}
		if err != nil {
			t.Fatalf("Complete [%s]: %v", model, err)
		}
		if !strings.Contains(strings.ToLower(resp.Text), "pong") {
			t.Errorf("Complete [%s] text = %q, want it to contain 'pong'", model, resp.Text)
		}
		t.Logf("Complete ok [%s]: %q stats=%+v", model, resp.Text, resp.Stats)
		assertStreams(t, p)
		return
	}
	t.Skipf("all curated free models rate-limited (free tier): %v", lastRate)
}

func TestIntegrationAnthropic(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("ANTHROPIC_API_KEY not set")
	}
	model := os.Getenv("ANTHROPIC_MODEL")
	if model == "" {
		model = "claude-sonnet-4-6"
	}
	p, err := llm.NewAnthropic(key, model)
	if err != nil {
		t.Fatal(err)
	}
	assertCompletes(t, p)
	assertStreams(t, p)
}
