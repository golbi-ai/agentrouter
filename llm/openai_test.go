package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStripThinkTags(t *testing.T) {
	cases := []struct{ in, want string }{
		{"no tags here", "no tags here"},
		{"<think>reasoning</think>answer", "answer"},
		{"before<think>mid</think>after", "beforeafter"},
		{"<think>a</think>x<think>b</think>y", "xy"},
		{"<think>unterminated reasoning", ""},
		{"Hello <think>thinking world", "Hello"},
		{"  <think>r</think>  spaced  ", "spaced"},
	}
	for _, c := range cases {
		if got := stripThinkTags(c.in); got != c.want {
			t.Errorf("stripThinkTags(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestOpenAIBuildRequest(t *testing.T) {
	o := &openAI{model: "m", routeProvider: "DeepSeek", reasoningEffort: "high"}
	req := Request{
		System:    "sys",
		Messages:  []Message{{RoleUser, "u1"}, {RoleAssistant, "a1"}, {RoleUser, "u2"}},
		MaxTokens: 256,
	}

	out := o.buildRequest(req, true)
	if len(out.Messages) != 4 || out.Messages[0].Role != "system" || out.Messages[0].Content != "sys" {
		t.Fatalf("messages = %+v, want leading system + 3 turns", out.Messages)
	}
	if out.MaxTokens != 256 {
		t.Errorf("MaxTokens = %d, want 256", out.MaxTokens)
	}
	if out.StreamOptions == nil || !out.StreamOptions.IncludeUsage {
		t.Error("stream request missing stream_options.include_usage")
	}
	if out.Provider == nil || len(out.Provider.Order) != 1 || out.Provider.Order[0] != "DeepSeek" || out.Provider.AllowFallbacks {
		t.Errorf("provider routing = %+v", out.Provider)
	}
	if out.Reasoning == nil || out.Reasoning.Effort != "high" {
		t.Errorf("reasoning = %+v", out.Reasoning)
	}

	out2 := o.buildRequest(Request{Messages: []Message{{RoleUser, "x"}}}, false)
	if out2.StreamOptions != nil {
		t.Error("non-stream request set stream_options")
	}
	if out2.Messages[0].Role != "user" {
		t.Errorf("first message = %q, want user (no system)", out2.Messages[0].Role)
	}
}

func TestOpenAIComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q, want /chat/completions", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		w.Write([]byte(`{"choices":[{"message":{"content":"<think>reasoning</think>hi there"},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":5}}}`))
	}))
	defer srv.Close()

	// WithStripThinkTags on: the <think> block is removed.
	o := &openAI{apiKey: "sk-test", baseURL: srv.URL, model: "m", stripThinkTags: true}
	resp, err := o.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if resp.Text != "hi there" {
		t.Errorf("Text = %q, want %q (think tags stripped)", resp.Text, "hi there")
	}
	if resp.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", resp.FinishReason)
	}
	if resp.Stats == nil || resp.Stats.InputTokens != 7 || resp.Stats.OutputTokens != 3 || resp.Stats.CacheReadInputTokens != 5 {
		t.Errorf("Stats = %+v", resp.Stats)
	}

	// Default (stripping off): think tags pass through.
	off := &openAI{apiKey: "sk-test", baseURL: srv.URL, model: "m"}
	resp, err = off.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Complete (strip off) = %v", err)
	}
	if resp.Text != "<think>reasoning</think>hi there" {
		t.Errorf("strip-off Text = %q, want raw with think tags", resp.Text)
	}
}

func TestOpenAICompleteReasoningFallback(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "content present wins over reasoning fields",
			body: `{"choices":[{"message":{"content":"pong","reasoning":"thinking about pong","reasoning_content":"more thinking"},"finish_reason":"stop"}]}`,
			want: "pong",
		},
		{
			name: "empty content falls back to reasoning_content (DeepSeek-native)",
			body: `{"choices":[{"message":{"content":"","reasoning_content":"pong"},"finish_reason":"stop"}]}`,
			want: "pong",
		},
		{
			name: "empty content + empty reasoning_content falls back to reasoning (OpenRouter-normalized)",
			body: `{"choices":[{"message":{"content":"","reasoning":"pong"},"finish_reason":"stop"}]}`,
			want: "pong",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write([]byte(c.body))
			}))
			defer srv.Close()

			o := &openAI{baseURL: srv.URL, model: "m"}
			resp, err := o.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
			if err != nil {
				t.Fatalf("Complete = %v", err)
			}
			if resp.Text != c.want {
				t.Errorf("Text = %q, want %q", resp.Text, c.want)
			}
		})
	}
}

func TestOpenAIStream(t *testing.T) {
	body := `data: {"choices":[{"delta":{"content":"hi"}}]}` + "\n\n" +
		`data: {"choices":[{"delta":{"content":" there"}}]}` + "\n\n" +
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":7,"completion_tokens":3}}` + "\n\n" +
		"data: [DONE]\n\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(body))
	}))
	defer srv.Close()

	o := &openAI{baseURL: srv.URL, model: "m"}
	s, err := o.Stream(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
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
	if got != "hi there" {
		t.Errorf("streamed text = %q, want %q", got, "hi there")
	}
	r := s.Response()
	if r.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", r.FinishReason)
	}
	if r.Stats == nil || r.Stats.InputTokens != 7 || r.Stats.OutputTokens != 3 {
		t.Errorf("Stats = %+v", r.Stats)
	}
}
