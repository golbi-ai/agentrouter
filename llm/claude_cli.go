package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// cliDefaultSystem is used when a request carries no system prompt and no
// cacheable prefix, so the stable --system-prompt-file content is never empty
// and the Claude Code default system prompt is always suppressed.
const cliDefaultSystem = "You are a helpful assistant."

// claudeCLI implements Provider by shelling out to the claude CLI through this
// package's runJSON/BuildArgs (the single subprocess entry point). It is the
// zero-config default: no API key, just the claude binary installed and
// authenticated.
//
// # Caching and parity
//
// The provider is stateless and caches by content prefix, like the Anthropic
// and OpenAI providers. The stable prefix (System + all messages except the
// last) is written to a temp file and passed via --system-prompt-file, which
// REPLACES the default Claude Code system prompt. Replacing it strips the
// per-invocation preamble (cwd, git status, env, memory, CLAUDE.md) so the
// prefix is byte-stable across separate `claude -p` processes — which lets
// them reuse Anthropic's server-side prompt cache. The varying tail (the last
// message) goes on stdin. Fan-out callers that share a prefix get cache hits
// after one warming call, the same prime-then-fan-out contract as the API
// providers.
//
// For API parity and reproducibility every call disables tools, MCP servers,
// skills, and user-level settings (hooks). MaxTokens has no CLI equivalent
// and is ignored (model default). The claude CLI likewise exposes no
// sampling-control flag; Request.Temperature is ignored and every call
// samples at the vendor default.
//
// Putting the stable prefix in the system prompt means a multi-turn history
// is rendered as system context rather than discrete turns — a fidelity
// trade-off acceptable for the zero-config fallback provider; callers needing
// exact turn structure should use an API provider.
type claudeCLI struct {
	model string
}

var (
	_ Provider = (*claudeCLI)(nil)
	_ Runner   = (*claudeCLI)(nil)
)

// NewClaudeCLI returns the zero-config Claude CLI provider (no API key, just the
// claude binary installed and authenticated). model may be empty to defer to
// the package default; this package reads no environment variables — a
// caller-side override is resolved by the caller and passed in here
// explicitly.
func NewClaudeCLI(model string) Provider {
	return &claudeCLI{model: model}
}

// split separates a request into the stable system-prompt content (System +
// every message but the last) and the variable tail (the last message). The
// system content is never empty so the Claude Code default is always replaced.
func split(req Request) (system, tail string) {
	n := len(req.Messages)
	tail = req.Messages[n-1].Content

	system = req.System
	if prefix := req.Messages[:n-1]; len(prefix) > 0 {
		if system != "" {
			system += "\n\n"
		}
		system += flatten(prefix)
	}
	if system == "" {
		system = cliDefaultSystem
	}
	return system, tail
}

// resolveAgentModel applies explicit-beats-constructor precedence for
// agentic Run calls: opts.Model wins when set, else this provider's own
// constructor model (c.model), matching the precedence every other
// agent-CLI adapter (agy, codex, cursor, kiro, opencode, pi) already
// applies. Without this fallback a caller that resolved a model only at
// NewClaudeCLI construction time would see it silently dropped for agentic
// runs, since claudeAgentRunner itself carries no model state of its own.
func (c *claudeCLI) resolveAgentModel(opts AgentOpts) string {
	if opts.Model != "" {
		return opts.Model
	}
	return c.model
}

// Run implements Runner by delegating to claudeAgentRunner. Multi-turn tool-use
// is a third surface in this package alongside Completer and Streamer; the
// claude CLI provider supports it because it is an agent CLI — HTTP-only
// providers do not.
func (c *claudeCLI) Run(opts AgentOpts) (*AgentResult, error) {
	opts.Model = c.resolveAgentModel(opts)
	return (claudeAgentRunner{}).Run(opts)
}

func (c *claudeCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("claude cli: request has no messages")
	}
	system, tail := split(req)
	sysFile, cleanup, err := writeSystemPrompt(system)
	if err != nil {
		return Response{}, err
	}
	defer cleanup()

	// IsolateSettings and DisableTools are also forced by runStreamJSON's batch
	// policy; set explicitly here so Complete and Stream read identically.
	// No Timeout: cancellation is the caller's context, like the API providers.
	// Stream-json rather than the json envelope: the envelope's result field
	// carries only the last assistant message of a long multi-message turn,
	// front-truncating the completion.
	r, err := runStreamJSON(Opts{
		Ctx:                  ctx,
		Prompt:               tail,
		SystemPromptFile:     sysFile,
		Model:                c.model,
		IsolateSettings:      true,
		DisableTools:         true,
		StrictMCPConfig:      true,
		DisableSlashCommands: true,
		Cwd:                  req.Cwd,
	})
	if err != nil {
		return Response{}, fmt.Errorf("claude cli: %w", err)
	}
	return cliResponse(r), nil
}

func (c *claudeCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("claude cli: request has no messages")
	}
	system, tail := split(req)
	sysFile, cleanup, err := writeSystemPrompt(system)
	if err != nil {
		return nil, err
	}

	// Stream uses BuildArgs (not runJSON), so the batch-policy flags are set
	// explicitly: programmatic streaming is isolated just like Complete.
	args := BuildArgs(Opts{
		Model:                  c.model,
		OutputFormat:           "stream-json",
		Verbose:                true,
		IncludePartialMessages: true,
		SystemPromptFile:       sysFile,
		IsolateSettings:        true,
		DisableTools:           true,
		StrictMCPConfig:        true,
		DisableSlashCommands:   true,
	})

	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "claude", args...)
	cmd.Env = ClaudeEnv()
	cmd.Dir = req.Cwd
	cmd.WaitDelay = cliWaitDelay
	cmd.Stdin = strings.NewReader(tail)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		cleanup()
		return nil, fmt.Errorf("claude cli: stdout pipe: %w", err)
	}
	if err := startClaudeGated(cmd); err != nil {
		cancel()
		cleanup()
		return nil, fmt.Errorf("claude cli: start: %w", err)
	}

	s := newChanStream(64, func() { cancel(); _ = cmd.Process.Kill() })
	go func() {
		defer cleanup()
		defer func() { _ = cmd.Wait() }()
		scanner := bufio.NewScanner(stdout)
		// The CLI's stream-json result event can carry a whole-session JSON
		// blob, far larger than the per-delta SSE events the API providers
		// emit, so this buffer is sized generously (256K initial / 4M max)
		// versus the 64K/1M used in anthropic.go and openai.go.
		scanner.Buffer(make([]byte, 0, 256*1024), 4*1024*1024)

		assembler := &streamAssembler{}
		final := Response{}
		resultText := ""
		for scanner.Scan() {
			var ev cliStreamEvent
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				continue
			}
			switch ev.Type {
			case "assistant":
				// Assistant events carry per-message accumulated text; the
				// assembler emits the suffix on a clean extension, a full
				// replacement on a same-message rewrite, and an appended
				// segment when a new message starts mid-turn.
				chunk, replace := assembler.apply(ev.messageID(), ev.text())
				if replace {
					s.replace(chunk)
				} else if chunk != "" {
					s.push(chunk)
				}
			case "result":
				resultText = ev.Result
				final = Response{
					FinishReason: normalizeFinishReason(ev.StopReason),
					Stats:        ev.stats(),
				}
			}
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("claude cli: read stream: %w", err))
			return
		}
		// The result event's text holds only the last assistant message of a
		// multi-message turn, so the assembled text takes precedence.
		final.Text = assembler.finalText(resultText)
		s.finish(final, nil)
	}()
	return s, nil
}

// writeSystemPrompt writes the system-prompt content to a temp file for
// --system-prompt-file and returns the path plus a cleanup func. The file path
// is irrelevant to caching (the cache is keyed on content), so a random temp
// path is fine.
func writeSystemPrompt(content string) (path string, cleanup func(), err error) {
	f, err := os.CreateTemp("", "agentrouter-llm-sys-*.txt")
	if err != nil {
		return "", func() {}, fmt.Errorf("claude cli: temp system prompt: %w", err)
	}
	name := f.Name()
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(name)
		return "", func() {}, fmt.Errorf("claude cli: write system prompt: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", func() {}, fmt.Errorf("claude cli: close system prompt: %w", err)
	}
	return name, func() { os.Remove(name) }, nil
}

// cliResponse maps a claude-CLI runResult to the neutral Response. Stats
// (including the modelUsage-summed token counts) come straight from runJSON,
// so the canonical summing rules are inherited.
func cliResponse(r runResult) Response {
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

// flatten renders a list of messages into a single text block. A lone message
// is content-only; multiple messages get minimal role labels.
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
// `claude --output-format stream-json`.
type cliStreamEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`

	Message *struct {
		ID      string `json:"id"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`

	Result        string                   `json:"result"`
	IsError       bool                     `json:"is_error"`
	StopReason    string                   `json:"stop_reason"`
	TotalCostUSD  float64                  `json:"total_cost_usd"`
	DurationMS    int                      `json:"duration_ms"`
	DurationAPIMS int                      `json:"duration_api_ms"`
	NumTurns      int                      `json:"num_turns"`
	Usage         *cliUsage                `json:"usage"`
	ModelUsage    map[string]cliModelUsage `json:"modelUsage"`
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

func (e cliStreamEvent) messageID() string {
	if e.Message == nil {
		return ""
	}
	return e.Message.ID
}

// streamAssembler folds assistant events into the complete text of one turn.
// A long generation spans several assistant messages, each re-emitted with
// accumulated text under its own message id; the result event's `result`
// field carries only the LAST of those messages, so the assembled assistant
// text — not the result event — is the authoritative response text.
type streamAssembler struct {
	completed strings.Builder // text of messages that have finished
	currentID string          // message id of the segment being accumulated
	current   string          // accumulated text of that segment
}

// apply folds one assistant event and returns the chunk to emit: the suffix
// on a clean extension of the current message, or — when the same message is
// re-emitted with rewritten text — the full replacement (replace=true). A new
// message id completes the current segment and starts the next; an id-less
// event that does not extend the current text also starts a new segment, so
// prior messages are never discarded on the strength of a missing id.
func (a *streamAssembler) apply(id, full string) (chunk string, replace bool) {
	sameMessage := id != "" && id == a.currentID
	extension := strings.HasPrefix(full, a.current)
	switch {
	case sameMessage && extension, id == "" && a.currentID == "" && extension:
		chunk = full[len(a.current):]
		a.current = full
		return chunk, false
	case sameMessage:
		a.current = full
		return a.completed.String() + full, true
	default:
		a.completed.WriteString(a.current)
		a.currentID, a.current = id, full
		return full, false
	}
}

// text returns the full assembled assistant text of the turn so far.
func (a *streamAssembler) text() string { return a.completed.String() + a.current }

// finalText selects the authoritative response text: the assembled assistant
// text whenever any was seen, else the result event's text (older CLIs may
// emit a result with no assistant events).
func (a *streamAssembler) finalText(result string) string {
	if text := strings.TrimSpace(a.text()); text != "" {
		return text
	}
	return strings.TrimSpace(result)
}

// stats builds Stats from a result event, summing modelUsage when present
// and otherwise using top-level usage.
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
