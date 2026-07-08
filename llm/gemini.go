package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const defaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta/models"

// errGeminiEmptyResponse marks an HTTP 200 whose candidates carry no text — a
// safety block, recitation stop, or otherwise empty generation. It surfaces
// as a provider-named error rather than flowing downstream as empty input,
// and is eligible for exactly one bounded retry (a genuine safety refusal is
// deterministic and fails again cheaply on the second attempt; one probe
// distinguishes it from a transient blip, and bounding it to one keeps it from
// looping against a permanent block — llm-transient-failure-retry's default-
// permanent posture). doWithRetry is status-code-based and cannot host this
// body-shaped case, so Complete carries a small local retry loop.
var errGeminiEmptyResponse = errors.New("gemini: empty response (no text in candidates)")

// geminiEmptyRetryAttempts bounds the empty-200 retry to a single probe retry.
const geminiEmptyRetryAttempts = 2

// gemini implements Provider against the Generative Language API
// (generativelanguage.googleapis.com) for Gemini models. Caching is implicit
// and server-side: Gemini applies zero-config prefix caching to requests
// sharing a common prefix (subject to per-model minimum token thresholds), so
// the provider sends no caching directives. Cache hits are reported via
// usageMetadata.cachedContentTokenCount and surfaced as
// Stats.CacheReadInputTokens.
type gemini struct {
	apiKey  string
	baseURL string
	model   string
}

var _ Provider = (*gemini)(nil)

// NewGemini returns a provider backed by the Generative Language API. apiKey
// and model are required.
func NewGemini(apiKey, model string) (Provider, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("gemini: api key is required")
	}
	if model == "" {
		return nil, fmt.Errorf("gemini: model is required")
	}
	return &gemini{apiKey: apiKey, model: model}, nil
}

type geminiReq struct {
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	Contents          []geminiContent         `json:"contents"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiGenerationConfig struct {
	MaxOutputTokens int      `json:"maxOutputTokens,omitempty"`
	Temperature     *float64 `json:"temperature,omitempty"`
}

func (g *gemini) buildRequest(req Request) geminiReq {
	out := geminiReq{
		Contents: toGeminiContents(req.Messages),
	}
	if req.System != "" {
		out.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: req.System}},
		}
	}
	if req.MaxTokens > 0 || req.Temperature != nil {
		out.GenerationConfig = &geminiGenerationConfig{
			Temperature: req.Temperature,
		}
		if req.MaxTokens > 0 {
			out.GenerationConfig.MaxOutputTokens = req.MaxTokens
		}
	}
	return out
}

func toGeminiContents(msgs []Message) []geminiContent {
	out := make([]geminiContent, 0, len(msgs))
	for _, m := range msgs {
		role := string(m.Role)
		if role == string(RoleAssistant) {
			role = "model"
		}
		out = append(out, geminiContent{
			Role:  role,
			Parts: []geminiPart{{Text: m.Content}},
		})
	}
	return out
}

func (g *gemini) endpoint() string {
	if g.baseURL != "" {
		return strings.TrimRight(g.baseURL, "/")
	}
	return defaultGeminiBaseURL
}

func (g *gemini) completeEndpoint() string {
	return fmt.Sprintf("%s/%s:generateContent", g.endpoint(), g.model)
}

func (g *gemini) streamEndpoint() string {
	return fmt.Sprintf("%s/%s:streamGenerateContent?alt=sse", g.endpoint(), g.model)
}

func (g *gemini) httpRequest(ctx context.Context, url string, body []byte) (*http.Request, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("x-goog-api-key", g.apiKey)
	return r, nil
}

type geminiUsageMetadata struct {
	PromptTokenCount        int `json:"promptTokenCount"`
	CandidatesTokenCount    int `json:"candidatesTokenCount"`
	TotalTokenCount         int `json:"totalTokenCount"`
	CachedContentTokenCount int `json:"cachedContentTokenCount"`
}

func (u *geminiUsageMetadata) stats(durationMS int) *Stats {
	s := &Stats{DurationMS: durationMS}
	if u == nil {
		return s
	}
	s.InputTokens = u.PromptTokenCount
	s.OutputTokens = u.CandidatesTokenCount
	// cachedContentTokenCount is a subset of promptTokenCount; reported
	// without subtraction, like the OpenAI-compatible cached_tokens mapping.
	s.CacheReadInputTokens = u.CachedContentTokenCount
	return s
}

type geminiCandidate struct {
	Content      geminiContent `json:"content"`
	FinishReason string        `json:"finishReason"`
}

type geminiResponse struct {
	Candidates    []geminiCandidate    `json:"candidates"`
	UsageMetadata *geminiUsageMetadata `json:"usageMetadata"`
	Error         *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Complete issues the generateContent request. HTTP-status transients are
// retried inside doWithRetry; a 200 whose candidates join to empty text (a
// safety block) is retried here, exactly once, before surfacing as
// errGeminiEmptyResponse — never flowing downstream as empty input.
func (g *gemini) Complete(ctx context.Context, req Request) (Response, error) {
	body, err := json.Marshal(g.buildRequest(req))
	if err != nil {
		return Response{}, fmt.Errorf("gemini: marshal request: %w", err)
	}
	var lastErr error
	for attempt := 1; ; attempt++ {
		// Time each attempt independently so a request that recovers on the
		// retry reports only the winning attempt's duration, not the failed
		// probe plus backoff.
		start := time.Now()
		resp, err := g.completeOnce(ctx, body, start)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if attempt >= geminiEmptyRetryAttempts || !errors.Is(err, errGeminiEmptyResponse) {
			return Response{}, lastErr
		}
		delay := retryDelay(attempt, httpRetryBaseDelay)
		fmt.Fprintf(os.Stderr, "  llm: gemini empty response (attempt %d/%d), retrying in %s\n",
			attempt, geminiEmptyRetryAttempts, delay.Round(time.Second))
		if !sleepCtx(ctx, delay) {
			return Response{}, lastErr
		}
	}
}

// completeOnce runs a single generateContent request. An empty-text 200
// surfaces as errGeminiEmptyResponse (retryable by Complete); all other
// failures are terminal.
func (g *gemini) completeOnce(ctx context.Context, body []byte, start time.Time) (Response, error) {
	httpReq, err := g.httpRequest(ctx, g.completeEndpoint(), body)
	if err != nil {
		return Response{}, fmt.Errorf("gemini: build request: %w", err)
	}
	resp, err := doWithRetry("gemini", httpReq)
	if err != nil {
		return Response{}, fmt.Errorf("gemini: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return Response{}, fmt.Errorf("gemini: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("gemini: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed geminiResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return Response{}, fmt.Errorf("gemini: unmarshal response: %w", err)
	}
	if parsed.Error != nil {
		return Response{}, fmt.Errorf("gemini: %s", parsed.Error.Message)
	}
	if len(parsed.Candidates) == 0 {
		return Response{}, fmt.Errorf("gemini: no candidates in response")
	}

	var text strings.Builder
	for _, p := range parsed.Candidates[0].Content.Parts {
		text.WriteString(p.Text)
	}
	// An HTTP 200 whose candidates carry no text is a safety block (or an
	// otherwise empty generation): surface it naming the provider and the
	// finish reason, eligible for one retry rather than passing "" downstream.
	if strings.TrimSpace(text.String()) == "" {
		reason := parsed.Candidates[0].FinishReason
		if reason == "" {
			reason = "unspecified"
		}
		return Response{}, fmt.Errorf("%w (finish reason: %s)", errGeminiEmptyResponse, reason)
	}
	return Response{
		Text:         text.String(),
		FinishReason: normalizeFinishReason(parsed.Candidates[0].FinishReason),
		Stats:        parsed.UsageMetadata.stats(int(time.Since(start).Milliseconds())),
	}, nil
}

func (g *gemini) Stream(ctx context.Context, req Request) (Stream, error) {
	body, err := json.Marshal(g.buildRequest(req))
	if err != nil {
		return nil, fmt.Errorf("gemini: marshal request: %w", err)
	}
	streamCtx, cancel := context.WithCancel(ctx)
	httpReq, err := g.httpRequest(streamCtx, g.streamEndpoint(), body)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("gemini: build request: %w", err)
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	start := time.Now()
	resp, err := doWithRetry("gemini", httpReq)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("gemini: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("gemini: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	s := newChanStream(64, cancel)
	go func() {
		defer resp.Body.Close()
		var usage *geminiUsageMetadata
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
			var ev geminiResponse
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				continue
			}
			if ev.UsageMetadata != nil {
				usage = ev.UsageMetadata
			}
			for _, c := range ev.Candidates {
				if c.FinishReason != "" {
					finish = c.FinishReason
				}
				for _, p := range c.Content.Parts {
					s.push(p.Text)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("gemini: read stream: %w", err))
			return
		}
		s.finish(Response{
			FinishReason: normalizeFinishReason(finish),
			Stats:        usage.stats(int(time.Since(start).Milliseconds())),
		}, nil)
	}()
	return s, nil
}
