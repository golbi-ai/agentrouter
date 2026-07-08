package llm

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToAnthropicMessagesMergesSameRole(t *testing.T) {
	// Consecutive same-role messages (decide's corpus + diff) merge into one
	// message with multiple blocks; an assistant turn breaks the run.
	msgs := []Message{
		{RoleUser, "corpus"},
		{RoleUser, "diff"},
		{RoleAssistant, "reply"},
		{RoleUser, "next"},
	}
	got := toAnthropicMessages(msgs)
	if len(got) != 3 {
		t.Fatalf("merged messages = %d, want 3", len(got))
	}
	if got[0].Role != "user" || len(got[0].Content) != 2 {
		t.Errorf("first message = %+v, want user with 2 blocks", got[0])
	}
	if got[0].Content[0].Text != "corpus" || got[0].Content[1].Text != "diff" {
		t.Errorf("merged block text = %+v", got[0].Content)
	}
	if got[1].Role != "assistant" || got[2].Role != "user" {
		t.Errorf("roles after merge = %q,%q", got[1].Role, got[2].Role)
	}
}

func TestBuildRequestTopLevelCacheControl(t *testing.T) {
	a := &anthropic{model: "m"}
	out := a.buildRequest(Request{
		System:   "instructions",
		Messages: []Message{{RoleUser, "corpus"}, {RoleUser, "diff"}},
	}, false)

	if out.MaxTokens != anthropicDefaultMaxTokens {
		t.Errorf("MaxTokens = %d, want default %d", out.MaxTokens, anthropicDefaultMaxTokens)
	}
	if len(out.System) != 1 || out.System[0].Text != "instructions" {
		t.Errorf("system not set: %+v", out.System)
	}
	// Automatic caching: a single top-level cache_control, no per-block markup.
	if out.CacheControl == nil || out.CacheControl.Type != "ephemeral" {
		t.Errorf("top-level cache_control = %+v, want ephemeral", out.CacheControl)
	}
}

// TestBuildRequestTemperature pins the nil-means-default idiom at the
// buildRequest layer: a nil Request.Temperature carries no wire value, and a
// set-but-zero pointer (review's temperature-0 pin) round-trips unchanged.
func TestBuildRequestTemperature(t *testing.T) {
	a := &anthropic{model: "m"}

	out := a.buildRequest(Request{Messages: []Message{{RoleUser, "hi"}}}, false)
	if out.Temperature != nil {
		t.Errorf("Temperature = %v, want nil for unset Request.Temperature", out.Temperature)
	}

	zero := 0.0
	out2 := a.buildRequest(Request{Messages: []Message{{RoleUser, "hi"}}, Temperature: &zero}, false)
	if out2.Temperature == nil || *out2.Temperature != 0 {
		t.Errorf("Temperature = %v, want pointer to 0", out2.Temperature)
	}
}

// TestAnthropicCompleteSendsTemperature asserts the marshaled HTTP request
// body carries "temperature":0 for a request with Temperature=&zero, and
// carries no "temperature" key at all when Temperature is nil (provider
// default) — the wire-level contract review's temperature-0 pin depends on.
func TestAnthropicCompleteSendsTemperature(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{}}`))
	}))
	defer srv.Close()
	a := &anthropic{apiKey: "k", baseURL: srv.URL, model: "m"}

	zero := 0.0
	if _, err := a.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}, Temperature: &zero}); err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if !strings.Contains(string(body), `"temperature":0`) {
		t.Errorf("request body = %s, want it to contain \"temperature\":0", body)
	}

	if _, err := a.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}}); err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if strings.Contains(string(body), `"temperature"`) {
		t.Errorf("request body = %s, want no temperature key for nil Request.Temperature", body)
	}
}

func TestAnthropicComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %q, want /v1/messages", r.URL.Path)
		}
		if r.Header.Get("X-API-Key") != "sk-test" || r.Header.Get("Anthropic-Version") != anthropicAPIVersion {
			t.Errorf("missing auth/version headers: %v", r.Header)
		}
		w.Write([]byte(`{"content":[{"type":"text","text":"hello world"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":100}}`))
	}))
	defer srv.Close()

	a := &anthropic{apiKey: "sk-test", baseURL: srv.URL, model: "m"}
	resp, err := a.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if resp.Text != "hello world" {
		t.Errorf("Text = %q", resp.Text)
	}
	if resp.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", resp.FinishReason)
	}
	if resp.Stats == nil || resp.Stats.InputTokens != 10 || resp.Stats.OutputTokens != 5 || resp.Stats.CacheReadInputTokens != 100 {
		t.Errorf("Stats = %+v", resp.Stats)
	}
}

func TestAnthropicCompleteHTTPError(t *testing.T) {
	shrinkRetryDelays(t) // 429 now retries (bounded) before surfacing
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"type":"rate_limit","message":"slow down"}}`))
	}))
	defer srv.Close()

	a := &anthropic{apiKey: "k", baseURL: srv.URL, model: "m"}
	if _, err := a.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}}); err == nil {
		t.Fatal("Complete on 429 = nil error, want error")
	}
}

func TestAnthropicStream(t *testing.T) {
	body := "event: message_start\n" +
		`data: {"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":100}}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"hel"}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"lo"}}` + "\n\n" +
		"event: message_delta\n" +
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n" +
		"event: message_stop\n" +
		`data: {"type":"message_stop"}` + "\n\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(body))
	}))
	defer srv.Close()

	a := &anthropic{apiKey: "k", baseURL: srv.URL, model: "m"}
	s, err := a.Stream(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Stream = %v", err)
	}
	defer s.Close()

	var got string
	for s.Next() {
		got += s.Chunk().Text
	}
	if err := s.Err(); err != nil {
		t.Fatalf("stream Err = %v", err)
	}
	if got != "hello" {
		t.Errorf("streamed text = %q, want hello", got)
	}
	r := s.Response()
	if r.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", r.FinishReason)
	}
	if r.Stats == nil || r.Stats.InputTokens != 10 || r.Stats.OutputTokens != 5 || r.Stats.CacheReadInputTokens != 100 {
		t.Errorf("Stats = %+v", r.Stats)
	}
}
