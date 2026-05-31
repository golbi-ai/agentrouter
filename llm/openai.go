package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultOpenAIModel = "gpt-4o"

// OpenAI implements Provider against the OpenAI Chat Completions API and any
// OpenAI-compatible endpoint (Ollama, OpenRouter, DeepSeek, vLLM, Together,
// Groq, ...).
//
// These endpoints cache prompt prefixes automatically, so there is no
// explicit cache handling here — reusing a stable message prefix across
// calls yields cache hits with no extra work.
type OpenAI struct {
	APIKey  string
	BaseURL string
	Model   string

	// RouteProvider and ReasoningEffort are construction-time, provider-
	// specific knobs (not part of the neutral Request).
	RouteProvider   string
	ReasoningEffort string
}

var _ Provider = (*OpenAI)(nil)

type openaiReq struct {
	Model         string               `json:"model"`
	Messages      []openaiMessage      `json:"messages"`
	MaxTokens     int                  `json:"max_tokens,omitempty"`
	Stream        bool                 `json:"stream,omitempty"`
	StreamOptions *openaiStreamOptions `json:"stream_options,omitempty"`
	Provider      *openaiRoute         `json:"provider,omitempty"`
	Reasoning     *openaiReasoning     `json:"reasoning,omitempty"`
}

type openaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openaiStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openaiRoute struct {
	Order          []string `json:"order"`
	AllowFallbacks bool     `json:"allow_fallbacks"`
}

type openaiReasoning struct {
	Effort string `json:"effort"`
}

type openaiUsage struct {
	PromptTokens        int     `json:"prompt_tokens"`
	CompletionTokens    int     `json:"completion_tokens"`
	Cost                float64 `json:"cost"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *openaiUsage) stats(durationMS int) *Stats {
	s := &Stats{DurationMS: durationMS}
	if u == nil {
		return s
	}
	s.InputTokens = u.PromptTokens
	s.OutputTokens = u.CompletionTokens
	s.CostUSD = u.Cost
	if d := u.PromptTokensDetails; d != nil {
		s.CacheReadInputTokens = d.CachedTokens
	}
	return s
}

func (o *OpenAI) model() string {
	if o.Model != "" {
		return o.Model
	}
	return defaultOpenAIModel
}

func (o *OpenAI) buildRequest(req Request, stream bool) openaiReq {
	msgs := make([]openaiMessage, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, openaiMessage{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		msgs = append(msgs, openaiMessage{Role: string(m.Role), Content: m.Content})
	}
	out := openaiReq{
		Model:     o.model(),
		Messages:  msgs,
		MaxTokens: req.MaxTokens,
		Stream:    stream,
	}
	if stream {
		out.StreamOptions = &openaiStreamOptions{IncludeUsage: true}
	}
	if o.RouteProvider != "" {
		out.Provider = &openaiRoute{Order: []string{o.RouteProvider}, AllowFallbacks: false}
	}
	if o.ReasoningEffort != "" {
		out.Reasoning = &openaiReasoning{Effort: o.ReasoningEffort}
	}
	return out
}

func (o *OpenAI) httpRequest(ctx context.Context, body []byte) (*http.Request, error) {
	url := strings.TrimRight(o.BaseURL, "/") + "/chat/completions"
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	// An empty APIKey omits Authorization on purpose: local OpenAI-compatible
	// endpoints (Ollama, vLLM) need no auth. Hosted OpenAI will return 401.
	if o.APIKey != "" {
		r.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	return r, nil
}

func (o *OpenAI) Complete(ctx context.Context, req Request) (Response, error) {
	body, err := json.Marshal(o.buildRequest(req, false))
	if err != nil {
		return Response{}, fmt.Errorf("openai: marshal request: %w", err)
	}
	start := time.Now()
	httpReq, err := o.httpRequest(ctx, body)
	if err != nil {
		return Response{}, fmt.Errorf("openai: build request: %w", err)
	}
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		return Response{}, fmt.Errorf("openai: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("openai: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("openai: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *openaiUsage `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return Response{}, fmt.Errorf("openai: unmarshal response: %w", err)
	}
	if parsed.Error != nil {
		return Response{}, fmt.Errorf("openai: %s", parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return Response{}, fmt.Errorf("openai: no choices in response")
	}
	return Response{
		Text:         stripThinkTags(parsed.Choices[0].Message.Content),
		FinishReason: normalizeFinishReason(parsed.Choices[0].FinishReason),
		Stats:        parsed.Usage.stats(int(time.Since(start).Milliseconds())),
	}, nil
}

func (o *OpenAI) Stream(ctx context.Context, req Request) (Stream, error) {
	body, err := json.Marshal(o.buildRequest(req, true))
	if err != nil {
		return nil, fmt.Errorf("openai: marshal request: %w", err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	httpReq, err := o.httpRequest(streamCtx, body)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("openai: build request: %w", err)
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	start := time.Now()
	resp, err := httpClient.Do(httpReq)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("openai: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("openai: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	s := newChanStream(64, cancel)
	go func() {
		defer resp.Body.Close()
		var usage *openaiUsage
		var finish string
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			data, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			data = strings.TrimSpace(data)
			if data == "[DONE]" {
				break
			}
			var ev struct {
				Choices []struct {
					Delta struct {
						Content string `json:"content"`
					} `json:"delta"`
					FinishReason string `json:"finish_reason"`
				} `json:"choices"`
				Usage *openaiUsage `json:"usage"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				continue
			}
			if ev.Usage != nil {
				usage = ev.Usage
			}
			for _, c := range ev.Choices {
				s.push(c.Delta.Content)
				if c.FinishReason != "" {
					finish = c.FinishReason
				}
			}
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("openai: read stream: %w", err))
			return
		}
		s.finish(Response{
			FinishReason: normalizeFinishReason(finish),
			Stats:        usage.stats(int(time.Since(start).Milliseconds())),
		}, nil)
	}()
	return s, nil
}

// stripThinkTags removes <think>...</think> reasoning blocks emitted by some
// reasoning models (DeepSeek R1, Qwen thinking variants). Applied to
// Complete output, where the reasoning would otherwise break downstream
// XML/JSON parsers. Stream deltas are left raw.
func stripThinkTags(s string) string {
	for {
		before, after, found := strings.Cut(s, "<think>")
		if !found {
			return strings.TrimSpace(s)
		}
		_, rest, closed := strings.Cut(after, "</think>")
		if !closed {
			// Unterminated reasoning (e.g. truncated output): keep the text
			// before the open tag, drop the reasoning that follows.
			return strings.TrimSpace(before)
		}
		s = before + rest
	}
}
