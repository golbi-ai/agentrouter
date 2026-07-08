package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestToGeminiContents(t *testing.T) {
	msgs := []Message{
		{RoleUser, "hello"},
		{RoleAssistant, "hi there"},
		{RoleUser, "how are you"},
	}
	got := toGeminiContents(msgs)
	if len(got) != 3 {
		t.Fatalf("contents = %d, want 3", len(got))
	}
	if got[0].Role != "user" || got[0].Parts[0].Text != "hello" {
		t.Errorf("first content: role=%q text=%q", got[0].Role, got[0].Parts[0].Text)
	}
	if got[1].Role != "model" {
		t.Errorf("assistant role = %q, want model", got[1].Role)
	}
	if got[2].Role != "user" {
		t.Errorf("second user role = %q", got[2].Role)
	}
}

func TestGeminiBuildRequest(t *testing.T) {
	g := &gemini{model: "gemini-2.0-flash"}
	out := g.buildRequest(Request{
		System:    "be helpful",
		Messages:  []Message{{RoleUser, "hello"}},
		MaxTokens: 256,
	})
	if out.SystemInstruction == nil || out.SystemInstruction.Parts[0].Text != "be helpful" {
		t.Error("system instruction not set")
	}
	if len(out.Contents) != 1 || out.Contents[0].Parts[0].Text != "hello" {
		t.Error("contents not set")
	}
	if out.GenerationConfig == nil || out.GenerationConfig.MaxOutputTokens != 256 {
		t.Errorf("generation config = %+v", out.GenerationConfig)
	}

	out2 := g.buildRequest(Request{Messages: []Message{{RoleUser, "x"}}})
	if out2.SystemInstruction != nil {
		t.Error("system instruction set on empty system")
	}
	if out2.GenerationConfig != nil {
		t.Error("generation config set on zero MaxTokens and nil Temperature")
	}

	zero := 0.0
	out3 := g.buildRequest(Request{Messages: []Message{{RoleUser, "x"}}, Temperature: &zero})
	if out3.GenerationConfig == nil || out3.GenerationConfig.Temperature == nil || *out3.GenerationConfig.Temperature != 0 {
		t.Errorf("generation config = %+v, want temperature pointer to 0", out3.GenerationConfig)
	}
	if out3.GenerationConfig.MaxOutputTokens != 0 {
		t.Errorf("MaxOutputTokens = %d, want 0 (unset by Temperature-only request)", out3.GenerationConfig.MaxOutputTokens)
	}
}

// TestGeminiCompleteSendsTemperature asserts the marshaled HTTP request body
// carries "temperature":0 in generationConfig for a request with
// Temperature=&zero.
func TestGeminiCompleteSendsTemperature(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer srv.Close()
	g := &gemini{apiKey: "k", baseURL: srv.URL, model: "gm"}

	zero := 0.0
	if _, err := g.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}, Temperature: &zero}); err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if !strings.Contains(string(body), `"temperature":0`) {
		t.Errorf("request body = %s, want it to contain \"temperature\":0", body)
	}

	if _, err := g.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}}); err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if strings.Contains(string(body), `"temperature"`) {
		t.Errorf("request body = %s, want no temperature key for nil Request.Temperature", body)
	}
}

func TestGeminiComplete(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("api key header = %q", r.Header.Get("x-goog-api-key"))
		}
		w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello world"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":7,"candidatesTokenCount":3,"totalTokenCount":10,"cachedContentTokenCount":4}}`))
	}))
	defer srv.Close()

	g := &gemini{apiKey: "test-key", baseURL: srv.URL, model: "gm"}
	resp, err := g.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Complete = %v", err)
	}
	if resp.Text != "hello world" {
		t.Errorf("Text = %q", resp.Text)
	}
	if resp.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", resp.FinishReason)
	}
	if resp.Stats == nil || resp.Stats.InputTokens != 7 || resp.Stats.OutputTokens != 3 {
		t.Errorf("Stats = %+v", resp.Stats)
	}
	// Implicit-cache hits are a subset of promptTokenCount, reported without
	// subtraction (the OpenAI-compatible convention).
	if resp.Stats != nil && resp.Stats.CacheReadInputTokens != 4 {
		t.Errorf("CacheReadInputTokens = %d, want 4", resp.Stats.CacheReadInputTokens)
	}
}

func TestGeminiCompleteHTTPError(t *testing.T) {
	shrinkRetryDelays(t) // 429 now retries (bounded) before surfacing
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		w.Write([]byte(`{"error":{"code":429,"message":"Rate limit exceeded"}}`))
	}))
	defer srv.Close()

	g := &gemini{apiKey: "k", baseURL: srv.URL, model: "m"}
	if _, err := g.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}}); err == nil {
		t.Fatal("Complete on 429 = nil error, want error")
	}
}

// TestGeminiComplete_EmptySafetyBlock: an HTTP 200 whose candidates carry no
// text (a safety block) surfaces as errGeminiEmptyResponse naming the
// provider, after exactly one retry — never flowing downstream as empty input.
func TestGeminiComplete_EmptySafetyBlock(t *testing.T) {
	shrinkRetryDelays(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"SAFETY"}],"usageMetadata":{"promptTokenCount":5}}`))
	}))
	defer srv.Close()

	g := &gemini{apiKey: "k", baseURL: srv.URL, model: "m"}
	_, err := g.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if !errors.Is(err, errGeminiEmptyResponse) {
		t.Fatalf("err = %v, want errGeminiEmptyResponse", err)
	}
	if !strings.Contains(err.Error(), "gemini") {
		t.Errorf("error should name the provider: %v", err)
	}
	if hits != geminiEmptyRetryAttempts {
		t.Errorf("server hits = %d, want %d (exactly one retry)", hits, geminiEmptyRetryAttempts)
	}
}

// TestGeminiComplete_EmptyThenRecovers: a transient empty-200 that returns
// text on the retry succeeds without surfacing an error.
func TestGeminiComplete_EmptyThenRecovers(t *testing.T) {
	shrinkRetryDelays(t)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"OTHER"}]}`))
			return
		}
		w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"recovered"}]},"finishReason":"STOP"}]}`))
	}))
	defer srv.Close()

	g := &gemini{apiKey: "k", baseURL: srv.URL, model: "m"}
	resp, err := g.Complete(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Text != "recovered" || hits != 2 {
		t.Errorf("Text=%q hits=%d, want recovered/2", resp.Text, hits)
	}
}

func TestGeminiStream(t *testing.T) {
	body := `data: {"candidates":[{"content":{"parts":[{"text":"hel"}],"role":"model"}}],"usageMetadata":{"promptTokenCount":5}}
data: {"candidates":[{"content":{"parts":[{"text":"lo"}],"role":"model"}}]}
data: {"candidates":[{"content":{"parts":[{"text":" world"}],"role":"model"},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3,"totalTokenCount":8,"cachedContentTokenCount":2}}
`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte(body))
	}))
	defer srv.Close()

	g := &gemini{apiKey: "k", baseURL: srv.URL, model: "m"}
	s, err := g.Stream(context.Background(), Request{Messages: []Message{{RoleUser, "hi"}}})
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
	if got != "hello world" {
		t.Errorf("streamed text = %q, want hello world", got)
	}
	r := s.Response()
	if r.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", r.FinishReason)
	}
	if r.Stats == nil || r.Stats.InputTokens != 5 || r.Stats.OutputTokens != 3 {
		t.Errorf("Stats = %+v", r.Stats)
	}
	if r.Stats != nil && r.Stats.CacheReadInputTokens != 2 {
		t.Errorf("CacheReadInputTokens = %d, want 2", r.Stats.CacheReadInputTokens)
	}
}

func TestNormalizeFinishReasonGemini(t *testing.T) {
	if got := normalizeFinishReason("STOP"); got != "stop" {
		t.Errorf("STOP -> %q, want stop", got)
	}
	if got := normalizeFinishReason("MAX_TOKENS"); got != "length" {
		t.Errorf("MAX_TOKENS -> %q, want length", got)
	}
	if got := normalizeFinishReason("SAFETY"); got != "SAFETY" {
		t.Errorf("SAFETY -> %q, want SAFETY (raw)", got)
	}
}
