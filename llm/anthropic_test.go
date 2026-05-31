package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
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

func TestBuildRequestCacheBreakpointOnTrailingBlock(t *testing.T) {
	a := &Anthropic{Model: "m"}
	req := Request{
		System:   "instructions",
		Messages: []Message{{RoleUser, "corpus"}, {RoleUser, "diff"}},
	}
	out := a.buildRequest(req, false)

	if out.MaxTokens != anthropicDefaultMaxTokens {
		t.Errorf("MaxTokens = %d, want default %d", out.MaxTokens, anthropicDefaultMaxTokens)
	}
	if len(out.System) != 1 || out.System[0].Text != "instructions" {
		t.Errorf("system not set: %+v", out.System)
	}
	// Single message (merged), two blocks; cache_control only on the last.
	last := out.Messages[len(out.Messages)-1]
	if last.Content[0].CacheControl != nil {
		t.Error("cache_control set on non-trailing block")
	}
	tb := last.Content[len(last.Content)-1]
	if tb.CacheControl == nil || tb.CacheControl.Type != "ephemeral" {
		t.Errorf("trailing block cache_control = %+v, want ephemeral", tb.CacheControl)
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

	a := &Anthropic{APIKey: "sk-test", BaseURL: srv.URL, Model: "m"}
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
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"type":"rate_limit","message":"slow down"}}`))
	}))
	defer srv.Close()

	a := &Anthropic{APIKey: "k", BaseURL: srv.URL}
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

	a := &Anthropic{APIKey: "k", BaseURL: srv.URL}
	s, err := a.Stream(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Stream = %v", err)
	}
	defer s.Close()

	var got string
	for s.Next() {
		got += s.Delta()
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
