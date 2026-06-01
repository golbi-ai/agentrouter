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

// skipIfRateLimited turns an upstream 429 into a skip. Free models (e.g. on
// OpenRouter) are shared and frequently rate-limited; that's an environmental
// condition, not a code defect — the request/auth/parse path is still exercised
// — so it must not fail CI.
func skipIfRateLimited(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "429") || strings.Contains(msg, "rate-limit") || strings.Contains(msg, "rate limit") {
		t.Skipf("provider rate-limited (free tier): %v", err)
	}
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
	model := os.Getenv("OPENROUTER_FREE_MODEL")
	if model == "" {
		// openrouter/free auto-selects an available free model, routing around
		// rate-limited ones.
		model = "openrouter/free"
	}
	p, err := llm.NewOpenAI("https://openrouter.ai/api/v1", key, model)
	if err != nil {
		t.Fatal(err)
	}
	assertCompletes(t, p)
	assertStreams(t, p)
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
