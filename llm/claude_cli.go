package llm

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/golbi-ai/decide/internal/claude"
)

const (
	cliTimeout  = "5m"
	cliCacheTTL = 5 * time.Minute
)

// ClaudeCLI implements Provider by shelling out to the claude CLI via
// internal/claude (the single subprocess entry point). It is the zero-config
// default: no API key, just the claude binary installed and authenticated.
//
// Caching is content-addressed locally. The claude CLI gives no cache hits
// on a fresh `claude -p` (its dynamic system preamble differs each run), so
// the provider keeps a prefix-hash -> session-id map and exploits the CLI's
// server-side session cache:
//
//   - Complete: on a prefix match it forks the primed session (independent,
//     concurrency-safe reuse — fan-out batches don't pollute each other);
//     otherwise it starts a fresh session and records it under its input
//     prefix so later requests extending that prefix reuse it.
//   - Stream: on a match it resumes (the conversation advances) and re-keys
//     the session by input+reply for the next turn.
//
// Cross-request warming (prime once, await, then fan out) is the caller's
// responsibility; concurrent cold requests sharing a prefix will each miss.
// MaxTokens has no CLI equivalent and is ignored (model default is used).
type ClaudeCLI struct {
	Model string

	now      func() time.Time // injectable clock for tests
	mu       sync.Mutex
	sessions map[string]sessionEntry
}

type sessionEntry struct {
	id      string
	created time.Time
}

// NewClaudeCLI constructs a ClaudeCLI provider. model may be empty to use
// the claude CLI default.
func NewClaudeCLI(model string) *ClaudeCLI {
	return &ClaudeCLI{
		Model:    model,
		now:      time.Now,
		sessions: map[string]sessionEntry{},
	}
}

func (c *ClaudeCLI) modelName() string {
	if c.Model != "" {
		return c.Model
	}
	return claude.DefaultModel
}

func (c *ClaudeCLI) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// lookupSession returns a live (non-expired) session id for key.
func (c *ClaudeCLI) lookupSession(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.sessions[key]
	if !ok {
		return "", false
	}
	if c.clock().Sub(e.created) > cliCacheTTL {
		delete(c.sessions, key)
		return "", false
	}
	return e.id, true
}

func (c *ClaudeCLI) storeSession(key, id string) {
	if id == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessions[key] = sessionEntry{id: id, created: c.clock()}
}

func (c *ClaudeCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("claude cli: request has no messages")
	}
	tail := req.Messages[len(req.Messages)-1]
	lookupKey := hashMessages(req.System, req.Messages[:len(req.Messages)-1])

	if sid, ok := c.lookupSession(lookupKey); ok {
		// Warm: fork the primed session, send only the variable tail.
		r, err := claude.RunJSON(claude.Opts{
			Ctx:          ctx,
			Prompt:       tail.Content,
			PromptViaArg: true,
			SessionID:    sid,
			ForkSession:  true,
			Model:        c.modelName(),
			Timeout:      cliTimeout,
		})
		if err != nil {
			return Response{}, fmt.Errorf("claude cli: %w", err)
		}
		return cliResponse(r), nil
	}

	// Cold: fresh session with the full conversation. Key it by the input
	// prefix so fan-out follow-ups extending it fork this session.
	r, err := claude.RunJSON(claude.Opts{
		Ctx:          ctx,
		Prompt:       flatten(req.Messages),
		SystemPrompt: req.System,
		Model:        c.modelName(),
		Timeout:      cliTimeout,
	})
	if err != nil {
		return Response{}, fmt.Errorf("claude cli: %w", err)
	}
	c.storeSession(hashMessages(req.System, req.Messages), r.SessionID)
	return cliResponse(r), nil
}

func (c *ClaudeCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("claude cli: request has no messages")
	}
	tail := req.Messages[len(req.Messages)-1]
	lookupKey := hashMessages(req.System, req.Messages[:len(req.Messages)-1])

	opts := claude.Opts{
		Model:                  c.modelName(),
		OutputFormat:           "stream-json",
		Verbose:                true,
		IncludePartialMessages: true,
		PromptViaArg:           true,
	}
	if sid, ok := c.lookupSession(lookupKey); ok {
		// Resume the conversation (advance it), sending only the new turn.
		opts.Prompt = tail.Content
		opts.SessionID = sid
	} else {
		opts.Prompt = flatten(req.Messages)
		opts.SystemPrompt = req.System
	}

	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "claude", claude.BuildArgs(opts)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("claude cli: stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("claude cli: start: %w", err)
	}

	s := newChanStream(64, func() { cancel(); _ = cmd.Process.Kill() })
	go func() {
		defer func() { _ = cmd.Wait() }()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 256*1024), 4*1024*1024)

		last := ""
		final := Response{}
		for scanner.Scan() {
			var ev cliStreamEvent
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				continue
			}
			switch ev.Type {
			case "assistant":
				full := ev.text()
				// Assistant events carry accumulated text; emit the
				// suffix on a clean append, skip backtracks (the result
				// event provides the authoritative final text).
				if strings.HasPrefix(full, last) {
					s.push(full[len(last):])
				}
				last = full
			case "result":
				final = Response{
					Text:         strings.TrimSpace(ev.Result),
					FinishReason: normalizeFinishReason(ev.StopReason),
					Stats:        ev.stats(),
				}
				// Re-key the advanced session by input+reply so the next
				// turn (which includes this reply) resumes it.
				next := append(append([]Message{}, req.Messages...), Message{Role: RoleAssistant, Content: final.Text})
				c.storeSession(hashMessages(req.System, next), ev.SessionID)
			}
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("claude cli: read stream: %w", err))
			return
		}
		s.finish(final, nil)
	}()
	return s, nil
}

// cliResponse maps an internal/claude result to the neutral Response. Stats
// (including the modelUsage-summed token counts) come straight from
// internal/claude, so the canonical summing rules are inherited.
func cliResponse(r claude.RunResult) Response {
	resp := Response{Text: r.Text}
	if r.Stats != nil {
		resp.Stats = &Stats{
			InputTokens:              r.Stats.Usage.InputTokens,
			OutputTokens:             r.Stats.Usage.OutputTokens,
			CacheCreationInputTokens: r.Stats.Usage.CacheCreationInputTokens,
			CacheReadInputTokens:     r.Stats.Usage.CacheReadInputTokens,
			DurationMS:               r.Stats.DurationMS,
			CostUSD:                  r.Stats.TotalCostUSD,
		}
	}
	return resp
}

// hashMessages content-addresses a (system, messages) prefix.
func hashMessages(system string, msgs []Message) string {
	h := sha256.New()
	io.WriteString(h, system)
	for _, m := range msgs {
		h.Write([]byte{0})
		io.WriteString(h, string(m.Role))
		h.Write([]byte{0})
		io.WriteString(h, m.Content)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// flatten renders a conversation into a single CLI prompt. The common cases
// (a single message, or a forked/resumed tail) are content-only; multi-turn
// cold starts get minimal role labels.
func flatten(msgs []Message) string {
	if len(msgs) == 1 {
		return msgs[0].Content
	}
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if m.Role == RoleAssistant {
			b.WriteString("Assistant: ")
		} else {
			b.WriteString("User: ")
		}
		b.WriteString(m.Content)
	}
	return b.String()
}

// cliStreamEvent covers the NDJSON event types emitted by
// `claude --output-format stream-json` (see claude-stream-json-ndjson-schema).
type cliStreamEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`

	Message *struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`

	Result       string                   `json:"result"`
	StopReason   string                   `json:"stop_reason"`
	TotalCostUSD float64                  `json:"total_cost_usd"`
	DurationMS   int                      `json:"duration_ms"`
	Usage        *cliUsage                `json:"usage"`
	ModelUsage   map[string]cliModelUsage `json:"modelUsage"`
}

func (e cliStreamEvent) text() string {
	if e.Message == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range e.Message.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

// stats builds Stats from a result event, summing modelUsage when present
// (per review-stats-model-usage-sums) and otherwise using top-level usage.
func (e cliStreamEvent) stats() *Stats {
	s := &Stats{DurationMS: e.DurationMS, CostUSD: e.TotalCostUSD}
	if len(e.ModelUsage) > 0 {
		for _, m := range e.ModelUsage {
			s.InputTokens += m.InputTokens
			s.OutputTokens += m.OutputTokens
			s.CacheReadInputTokens += m.CacheReadInputTokens
			s.CacheCreationInputTokens += m.CacheCreationInputTokens
		}
		return s
	}
	if e.Usage != nil {
		s.InputTokens = e.Usage.InputTokens
		s.OutputTokens = e.Usage.OutputTokens
		s.CacheReadInputTokens = e.Usage.CacheReadInputTokens
		s.CacheCreationInputTokens = e.Usage.CacheCreationInputTokens
	}
	return s
}

type cliUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type cliModelUsage struct {
	InputTokens              int `json:"inputTokens"`
	OutputTokens             int `json:"outputTokens"`
	CacheReadInputTokens     int `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int `json:"cacheCreationInputTokens"`
}
