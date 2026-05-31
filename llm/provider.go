// Package llm is a model-agnostic provider abstraction for LLM completions
// and streaming, with implementations for the Claude CLI, the Anthropic
// Messages API, and OpenAI-compatible Chat Completions endpoints (OpenAI,
// Ollama, OpenRouter, DeepSeek, vLLM, ...).
//
// It is a public, shared package: decide's own commands and the separate
// decide-hub module both consume it. The API surface is therefore a
// committed contract — keep it minimal.
//
// v0: the exported surface may still change until decide-hub actually adopts
// it; the decide/decide-hub coordination model for breaking changes is not yet
// settled (see decisions/pkg-llm-public-placement.md).
//
// # Caching
//
// Caching is always on and is a provider responsibility, not a caller
// concern. Callers build a Request.Messages list and the provider
// transparently reuses the cacheable prefix (everything before the final,
// variable message):
//
//   - Anthropic places a cache_control breakpoint on the trailing block;
//     reads use the API's backward prefix lookback.
//   - OpenAI-compatible endpoints cache prefixes automatically.
//   - ClaudeCLI writes the stable prefix to a temp file and passes it via
//     --system-prompt-file (a byte-stable system prompt), so separate
//     `claude -p` processes reuse the server-side prompt cache; the final
//     message goes on stdin.
//
// There is no per-request cache flag and no continuation handle: the
// stable prefix is content-addressed. Cross-call cache warming (issue one
// "prime" request, await it, then fan out) is the caller's responsibility,
// because no provider benefits from concurrent cold requests racing the
// same prefix.
package llm

import "context"

// Role identifies the author of a Message. System content is carried on
// Request.System rather than as a Role so providers can place it natively.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one turn in a conversation.
type Message struct {
	Role    Role
	Content string
}

// Request describes a single completion or streaming call.
//
// Conversation state is the Messages slice: to continue a conversation,
// append the assistant reply and the next user turn and resend. The final
// message is treated as the variable tail; everything before it (plus
// System) is the cacheable prefix.
type Request struct {
	// System is the system prompt; empty means none. Each provider places
	// it natively (Anthropic top-level system, OpenAI leading system
	// message, Claude CLI --append-system-prompt).
	System string

	// Messages is the conversation in order. Must be non-empty.
	Messages []Message

	// MaxTokens caps output tokens; 0 means the provider default. Honored
	// by the Anthropic and OpenAI providers. The ClaudeCLI provider has no
	// equivalent flag and ignores it (uses the model default).
	MaxTokens int
}

// Response is the result of Complete, or the terminal result of a Stream.
type Response struct {
	Text string

	// FinishReason is the normalized stop reason: "stop" (natural end),
	// "length" (hit MaxTokens / truncated), or "" if not reported. Lets
	// callers detect truncated output.
	FinishReason string

	Stats *Stats
}

// Stats holds provider-normalized usage and timing. Fields are
// best-effort; a zero value means the provider did not report that metric.
type Stats struct {
	InputTokens              int
	OutputTokens             int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
	DurationMS               int
	CostUSD                  float64
}

// TotalInputTokens sums all input token categories.
func (s *Stats) TotalInputTokens() int {
	if s == nil {
		return 0
	}
	return s.InputTokens + s.CacheCreationInputTokens + s.CacheReadInputTokens
}

// Completer executes a single blocking completion.
type Completer interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

// Streamer executes a streaming completion, yielding incremental text.
type Streamer interface {
	Stream(ctx context.Context, req Request) (Stream, error)
}

// Provider implements both Completer and Streamer. NewProvider returns a
// Provider; callers may narrow it to Completer or Streamer at their own
// boundaries to depend only on what they use.
type Provider interface {
	Completer
	Streamer
}

// Stream iterates over a streaming response. Typical use:
//
//	s, err := p.Stream(ctx, req)
//	if err != nil { return err }
//	defer s.Close()
//	for s.Next() {
//		fmt.Print(s.Delta())
//	}
//	if err := s.Err(); err != nil { return err }
//	final := s.Response() // accumulated text + Stats
type Stream interface {
	// Next advances to the next chunk, returning false at end of stream or
	// on error. Check Err after the loop to distinguish the two.
	Next() bool
	// Delta returns the incremental text for the current chunk.
	Delta() string
	// Response returns the accumulated text and final Stats. Valid once
	// Next has returned false with no error.
	Response() Response
	// Err returns the first error encountered, or nil.
	Err() error
	// Close releases resources (terminates the subprocess, closes the HTTP
	// body). Safe to call more than once.
	Close() error
}

// normalizeFinishReason maps provider-specific stop reasons to the
// normalized set used by Response.FinishReason.
func normalizeFinishReason(raw string) string {
	switch raw {
	case "stop", "end_turn", "stop_sequence":
		return "stop"
	case "length", "max_tokens":
		return "length"
	default:
		return ""
	}
}
