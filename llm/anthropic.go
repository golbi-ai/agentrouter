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

const (
	defaultAnthropicURL       = "https://api.anthropic.com"
	defaultAnthropicModel     = "claude-sonnet-4-6"
	anthropicAPIVersion       = "2023-06-01"
	anthropicDefaultMaxTokens = 16384
)

// Anthropic implements Provider against the Anthropic Messages API.
//
// Caching is always on: a single cache_control: {type: ephemeral} breakpoint
// is placed on the trailing content block, so the whole input prefix
// (system + all prior content) is cached. Reads rely on the API's backward
// prefix lookback, so a "prime" request that writes the stable prefix lets
// later requests sharing that prefix read it. See package docs.
type Anthropic struct {
	APIKey  string
	BaseURL string
	Model   string
}

var _ Provider = (*Anthropic)(nil)

type anthropicReq struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	Stream    bool               `json:"stream,omitempty"`
	System    []anthropicBlock   `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicBlock struct {
	Type         string            `json:"type"`
	Text         string            `json:"text"`
	CacheControl *anthropicCacheCC `json:"cache_control,omitempty"`
}

type anthropicCacheCC struct {
	Type string `json:"type"`
}

func (a *Anthropic) model() string {
	if a.Model != "" {
		return a.Model
	}
	return defaultAnthropicModel
}

func (a *Anthropic) baseURL() string {
	if a.BaseURL != "" {
		return strings.TrimRight(a.BaseURL, "/")
	}
	return defaultAnthropicURL
}

// buildRequest assembles the wire request. The trailing content block of
// the final message carries the cache_control breakpoint (cache-to-end).
func (a *Anthropic) buildRequest(req Request, stream bool) anthropicReq {
	maxTokens := req.MaxTokens
	if maxTokens == 0 {
		maxTokens = anthropicDefaultMaxTokens
	}

	out := anthropicReq{
		Model:     a.model(),
		MaxTokens: maxTokens,
		Stream:    stream,
		Messages:  toAnthropicMessages(req.Messages),
	}
	if req.System != "" {
		out.System = []anthropicBlock{{Type: "text", Text: req.System}}
	}
	// Place the single cache breakpoint on the last block of the last
	// message: the entire prefix (system + messages up to here) is cached.
	if n := len(out.Messages); n > 0 {
		last := &out.Messages[n-1]
		if b := len(last.Content); b > 0 {
			last.Content[b-1].CacheControl = &anthropicCacheCC{Type: "ephemeral"}
		}
	}
	return out
}

// toAnthropicMessages converts the neutral message list to the wire format,
// merging consecutive same-role messages into one message with multiple
// content blocks. Merging satisfies the API's role-alternation requirement
// and keeps each original message as a distinct block, so the prefix hash
// at the stable/variable boundary stays stable across prime and follow-up
// requests (required for cache lookback to hit).
func toAnthropicMessages(msgs []Message) []anthropicMessage {
	var out []anthropicMessage
	for _, m := range msgs {
		role := string(m.Role)
		block := anthropicBlock{Type: "text", Text: m.Content}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Content = append(out[n-1].Content, block)
			continue
		}
		out = append(out, anthropicMessage{Role: role, Content: []anthropicBlock{block}})
	}
	return out
}

func (a *Anthropic) httpRequest(ctx context.Context, body []byte) (*http.Request, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL()+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-API-Key", a.APIKey)
	r.Header.Set("Anthropic-Version", anthropicAPIVersion)
	return r, nil
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (u anthropicUsage) stats(durationMS int) *Stats {
	return &Stats{
		InputTokens:              u.InputTokens,
		OutputTokens:             u.OutputTokens,
		CacheCreationInputTokens: u.CacheCreationInputTokens,
		CacheReadInputTokens:     u.CacheReadInputTokens,
		DurationMS:               durationMS,
	}
}

func (a *Anthropic) Complete(ctx context.Context, req Request) (Response, error) {
	body, err := json.Marshal(a.buildRequest(req, false))
	if err != nil {
		return Response{}, fmt.Errorf("anthropic: marshal request: %w", err)
	}
	start := time.Now()
	httpReq, err := a.httpRequest(ctx, body)
	if err != nil {
		return Response{}, fmt.Errorf("anthropic: build request: %w", err)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return Response{}, fmt.Errorf("anthropic: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("anthropic: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("anthropic: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string         `json:"stop_reason"`
		Usage      anthropicUsage `json:"usage"`
		Error      *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return Response{}, fmt.Errorf("anthropic: unmarshal response: %w", err)
	}
	if parsed.Error != nil {
		return Response{}, fmt.Errorf("anthropic: %s: %s", parsed.Error.Type, parsed.Error.Message)
	}

	var text strings.Builder
	for _, c := range parsed.Content {
		if c.Type == "text" {
			text.WriteString(c.Text)
		}
	}
	return Response{
		Text:         text.String(),
		FinishReason: normalizeFinishReason(parsed.StopReason),
		Stats:        parsed.Usage.stats(int(time.Since(start).Milliseconds())),
	}, nil
}

func (a *Anthropic) Stream(ctx context.Context, req Request) (Stream, error) {
	body, err := json.Marshal(a.buildRequest(req, true))
	if err != nil {
		return nil, fmt.Errorf("anthropic: marshal request: %w", err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	httpReq, err := a.httpRequest(streamCtx, body)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("anthropic: build request: %w", err)
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	start := time.Now()
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("anthropic: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("anthropic: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	s := newChanStream(64, cancel)
	go func() {
		defer resp.Body.Close()
		var usage anthropicUsage
		var stop string
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			data, ok := strings.CutPrefix(line, "data:")
			if !ok {
				continue
			}
			data = strings.TrimSpace(data)
			var ev struct {
				Type  string `json:"type"`
				Delta struct {
					Type       string `json:"type"`
					Text       string `json:"text"`
					StopReason string `json:"stop_reason"`
				} `json:"delta"`
				Message struct {
					Usage anthropicUsage `json:"usage"`
				} `json:"message"`
				Usage anthropicUsage `json:"usage"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				continue
			}
			switch ev.Type {
			case "message_start":
				usage.InputTokens = ev.Message.Usage.InputTokens
				usage.CacheCreationInputTokens = ev.Message.Usage.CacheCreationInputTokens
				usage.CacheReadInputTokens = ev.Message.Usage.CacheReadInputTokens
			case "content_block_delta":
				if ev.Delta.Type == "text_delta" {
					s.push(ev.Delta.Text)
				}
			case "message_delta":
				if ev.Delta.StopReason != "" {
					stop = ev.Delta.StopReason
				}
				if ev.Usage.OutputTokens > 0 {
					usage.OutputTokens = ev.Usage.OutputTokens
				}
			case "error":
				msg := "stream error"
				if ev.Error != nil {
					msg = ev.Error.Message
				}
				s.finish(Response{}, fmt.Errorf("anthropic: %s", msg))
				return
			}
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("anthropic: read stream: %w", err))
			return
		}
		s.finish(Response{
			FinishReason: normalizeFinishReason(stop),
			Stats:        usage.stats(int(time.Since(start).Milliseconds())),
		}, nil)
	}()
	return s, nil
}
