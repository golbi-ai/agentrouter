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

	// Temperature sets the sampling temperature; nil means the provider
	// default. Honored by the Anthropic, OpenAI, and Gemini HTTP providers
	// (set on the wire request only when non-nil, matching the Stats-pointer
	// idiom used elsewhere on Request/Response). Agent-CLI providers
	// (ClaudeCLI, opencode, codex, cursor, pi, kiro, agy) have no exposed
	// sampling-control flag and ignore it, sampling at the vendor default.
	// A universal per-call sampling parameter, unlike provider-specific
	// tuning (route provider, reasoning effort), which stays a
	// construction-time option.
	Temperature *float64

	// Cwd is the working directory for CLI-backed providers' subprocesses.
	// Empty means inherit the calling process's CWD (the default behavior,
	// correct for direct CLI invocations, which run inside the target repo).
	// Callers that resolve a repository explicitly — e.g. a long-lived
	// server handling one request per repo — must set it so the
	// subprocess's directory-anchored behavior (claude --setting-sources
	// project,local; cursor/opencode/codex/kiro workspace binding) tracks
	// the target repo rather than wherever the server process was spawned.
	// HTTP providers ignore it.
	Cwd string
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

// Chunk is one streaming event. Text is incremental output to append — unless
// Replace is true, in which case Text is the full content so far and replaces
// whatever was accumulated. API providers only ever append; the Claude CLI
// sets Replace when the assistant rewrites its output mid-stream.
type Chunk struct {
	Text    string
	Replace bool
}

// Stream iterates over a streaming response. Typical use:
//
//	s, err := p.Stream(ctx, req)
//	if err != nil { return err }
//	defer s.Close()
//	var buf strings.Builder
//	for s.Next() {
//		if c := s.Chunk(); c.Replace {
//			buf.Reset()
//			buf.WriteString(c.Text)
//		} else {
//			buf.WriteString(c.Text)
//		}
//	}
//	if err := s.Err(); err != nil { return err }
//	final := s.Response() // accumulated text + Stats
type Stream interface {
	// Next advances to the next chunk, returning false at end of stream or
	// on error. Check Err after the loop to distinguish the two.
	Next() bool
	// Chunk returns the current streaming event (append or replace).
	Chunk() Chunk
	// Response returns the accumulated text and final Stats. Valid once
	// Next has returned false with no error.
	Response() Response
	// Err returns the first error encountered, or nil.
	Err() error
	// Close releases resources (terminates the subprocess, closes the HTTP
	// body). Safe to call more than once.
	Close() error
}

// normalizeFinishReason maps common provider stop reasons to "stop"/"length".
// An unrecognized reason is passed through unchanged so information isn't lost;
// "" means the provider reported no reason.
func normalizeFinishReason(raw string) string {
	switch raw {
	case "stop", "end_turn", "stop_sequence", "STOP":
		return "stop"
	case "length", "max_tokens", "MAX_TOKENS":
		return "length"
	default:
		return raw
	}
}
