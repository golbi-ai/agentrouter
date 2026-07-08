package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// AgentOpts configures one agentic claude invocation. The agent runs in
// --print mode with --output-format stream-json so the caller can observe
// tool calls as they happen and reconstruct cost/turn data from the
// terminal result event.
type AgentOpts struct {
	// Ctx is the context for cancellation/timeout. Nil means no context.
	Ctx context.Context

	// Cwd is the working directory the subprocess runs in. Empty means
	// inherit the caller's cwd. A caller doing repo-wide agentic edits
	// typically sets this to the repo root so the agent's Read/Edit/Glob
	// operate against the right tree.
	Cwd string

	// SystemPrompt is appended to the default system prompt via
	// --append-system-prompt. The default Claude Code system prompt
	// stays in effect — this layer adds task-specific instructions.
	SystemPrompt string

	// UserPrompt is the initial user turn, delivered on stdin.
	UserPrompt string

	// AllowedTools is the explicit tool allowlist. Each entry is either
	// a bare tool name ("Read", "Edit") or a constrained Bash specifier
	// ("Bash(go test:*)"). Joined with spaces and passed to
	// --allowedTools. An empty slice means rely on the CLI default,
	// which is permissive — a caller doing unattended agentic runs
	// should set a tight list.
	AllowedTools []string

	// MaxTurns caps the agentic loop via --max-turns. Reaching the cap
	// terminates the subprocess cleanly with the partial result
	// preserved. The caller decides what to do with partial work.
	MaxTurns int

	// Model is the per-call model override. Empty means fall back to
	// whatever model the Runner was constructed with (e.g. claudeCLI's
	// c.model), and ultimately to the package default when that is also
	// empty. This package reads no environment variables for this — a
	// caller-side override is resolved by the caller and passed in
	// explicitly.
	Model string

	// SkipPermissions emits --permission-mode dontAsk when true.
	// Required for non-interactive agent runs that use
	// Edit/Write/Bash — without it the CLI hangs waiting for
	// permission prompts that can't be answered.
	//
	// This package uses dontAsk (skip permission prompts but keep the
	// rest of the safety machinery) rather than the legacy
	// --dangerously-skip-permissions / --permission-mode
	// bypassPermissions because those are refused when running as
	// root or under sudo, which breaks unattended agent runs inside
	// containers and CI environments. dontAsk has the practical effect
	// most non-interactive callers need — tool use without prompts —
	// without the root gate.
	//
	// A caller running fully unattended typically sets this true and
	// enforces its own safety story on top (e.g. a post-hoc check on
	// what the agent actually touched).
	SkipPermissions bool

	// ProgressWriter, if non-nil, receives one human-readable line
	// per observed tool call. Lets the caller stream live progress
	// to stderr during long runs that would otherwise be silent
	// (a large agentic task can take many minutes between the start
	// event and the result event). Tests leave this nil so the
	// parser is side-effect free.
	ProgressWriter io.Writer
}

// ToolCall is one tool invocation observed in the agent's stream.
// Captured for audit and potential post-hoc analysis. Result is the
// observed tool result text (truncated for large outputs); ResultErr
// reports whether the tool itself reported an error result.
//
// Exported because it is the element type of AgentResult.ToolCalls, and
// AgentResult is itself a public, still-exported type — callers that
// reference AgentResult.ToolCalls by name (e.g. struct literals in
// tests) need the type to be nameable.
type ToolCall struct {
	Name      string
	Input     json.RawMessage
	Result    string
	ResultErr bool
}

// AgentResult is the outcome of one agentic invocation.
type AgentResult struct {
	// SessionID is the claude session this run belonged to. Captured
	// for audit traceability; not reused across runs — each call to Run
	// gets a fresh claude session.
	SessionID string

	// FinalMessage is the last assistant text emitted before the result
	// event. Useful as a one-line summary of what the run did.
	FinalMessage string

	// ToolCalls is the ordered sequence of tool calls + observed
	// results. Useful for debugging an off-target run.
	ToolCalls []ToolCall

	// Stats is the per-run usage envelope from the result event.
	Stats *CLIStats

	// TurnsHit is true when the subprocess terminated because it hit
	// --max-turns. The caller decides whether partial edits should
	// still commit.
	TurnsHit bool
}

// Runner is the abstraction for invoking an agentic claude run. Production
// impl is claudeAgentRunner; tests inject FakeRunner, the supported public
// test double. The interface keeps unit tests honest about the claude
// subprocess boundary: unit tests use FakeRunner, and real subprocess
// invocation is exercised separately by gated integration tests
// (test-claude-integration-exception).
type Runner interface {
	Run(opts AgentOpts) (*AgentResult, error)
}

// claudeAgentRunner is the production Runner backed by the claude CLI.
// Stateless; safe to share across concurrent runs. Unexported: external
// callers reach it only through the Runner interface (e.g. via a Provider
// that implements Runner, obtained through a constructor such as
// NewClaudeCLI) — there is no supported way to name the concrete type from
// outside this package, consistent with every other provider's unexported
// concrete type (pkg-llm-provider-architecture).
type claudeAgentRunner struct{}

// Run shells out to claude in agentic mode and parses the
// stream-json output into an AgentResult. The subprocess always
// uses --setting-sources project,local so user-level Claude Code
// configuration cannot inject hooks or behavior into the run.
func (claudeAgentRunner) Run(opts AgentOpts) (*AgentResult, error) {
	args := buildAgentArgs(opts)

	var cmd *exec.Cmd
	if opts.Ctx != nil {
		cmd = exec.CommandContext(opts.Ctx, "claude", args...)
	} else {
		cmd = exec.Command("claude", args...)
	}
	cmd.Env = ClaudeEnv()
	cmd.WaitDelay = cliWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	if opts.UserPrompt != "" {
		cmd.Stdin = strings.NewReader(opts.UserPrompt)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("stdout pipe: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if err := startClaudeGated(cmd); err != nil {
		return nil, fmt.Errorf("start claude: %w", err)
	}

	result, parseErr := parseAgentStream(stdout, opts.ProgressWriter)
	waitErr := cmd.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		// Successful exit with orphaned pipes; the parse outcome decides.
		waitErr = nil
	}

	if parseErr != nil {
		return nil, fmt.Errorf("parsing stream: %w (stderr: %s)", parseErr, strings.TrimSpace(stderr.String()))
	}
	if waitErr != nil {
		if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("claude agent timed out")
		}
		return nil, fmt.Errorf("claude agent: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	return result, nil
}

// buildAgentArgs assembles the CLI argument list for an agent run.
// Separated so tests can verify flag composition without a subprocess.
func buildAgentArgs(opts AgentOpts) []string {
	args := []string{"--print", "--output-format", "stream-json", "--verbose"}

	args = append(args, "--model", resolveModel(opts.Model))

	if opts.MaxTurns > 0 {
		args = append(args, "--max-turns", strconv.Itoa(opts.MaxTurns))
	}
	if len(opts.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(opts.AllowedTools, " "))
	}
	if opts.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", opts.SystemPrompt)
	}
	if opts.SkipPermissions {
		args = append(args, "--permission-mode", "dontAsk")
	}
	// Match the batch-isolation policy: never inherit user-level Claude
	// Code config. See claude-batch-settings-isolation; agentic mode
	// extends the same rule.
	args = append(args, "--setting-sources", "project,local")
	return args
}

// parseAgentStream reads NDJSON events from claude's stream-json
// output and assembles them into an AgentResult. The terminal
// `result` event carries cost/turn/duration stats and signals the
// end of the stream; events after it (if any) are ignored.
//
// Tool calls are matched to their results by tool_use_id so the
// ToolCall.Result field reflects what the tool actually returned —
// useful for understanding why the agent took the path it did.
//
// progress, when non-nil, receives one short line per observed
// tool call (and per failing tool result). This is the live-trace
// hook for callers that want to see what the agent is doing during
// a long run.
func parseAgentStream(r io.Reader, progress io.Writer) (*AgentResult, error) {
	result := &AgentResult{}
	pendingByID := map[string]*ToolCall{}
	toolCallNum := 0

	scanner := bufio.NewScanner(r)
	// stream-json lines can be large (full tool results). Bump the
	// scanner buffer well past the default 64 KB.
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var env streamEvent
		if err := json.Unmarshal(line, &env); err != nil {
			// Unrecognized line: skip rather than abort. Future CLI
			// versions may add event types we don't model yet.
			continue
		}

		switch env.Type {
		case "system":
			if env.Subtype == "init" && env.SessionID != "" {
				result.SessionID = env.SessionID
			}

		case "assistant":
			// Iterate the content blocks looking for text (kept as
			// FinalMessage; later text overwrites earlier) and
			// tool_use blocks (recorded as pending ToolCalls).
			for _, block := range env.Message.Content {
				switch block.Type {
				case "text":
					if t := strings.TrimSpace(block.Text); t != "" {
						result.FinalMessage = t
					}
				case "tool_use":
					tc := &ToolCall{
						Name:  block.Name,
						Input: block.Input,
					}
					result.ToolCalls = append(result.ToolCalls, ToolCall{})
					// Store pointer to the just-appended slot so we
					// can update it when the matching tool_result
					// arrives.
					idx := len(result.ToolCalls) - 1
					result.ToolCalls[idx] = *tc
					pendingByID[block.ID] = &result.ToolCalls[idx]
					toolCallNum++
					if progress != nil {
						fmt.Fprintf(progress, "    [%d] %s(%s)\n",
							toolCallNum, block.Name, briefToolArgs(block.Name, block.Input))
					}
				}
			}

		case "user":
			for _, block := range env.Message.Content {
				if block.Type != "tool_result" {
					continue
				}
				tc, ok := pendingByID[block.ToolUseID]
				if !ok {
					continue
				}
				tc.Result = truncate(block.contentString(), 4096)
				tc.ResultErr = block.IsError
				if progress != nil && block.IsError {
					fmt.Fprintf(progress, "        ⚠ tool error: %s\n",
						truncate(strings.TrimSpace(tc.Result), 200))
				}
			}

		case "result":
			result.Stats = &CLIStats{
				TotalCostUSD:  env.TotalCostUSD,
				DurationMS:    env.DurationMS,
				DurationAPIMS: env.DurationAPIMS,
				NumTurns:      env.NumTurns,
				Usage:         env.Usage,
			}
			if env.SessionID != "" && result.SessionID == "" {
				result.SessionID = env.SessionID
			}
			// Heuristic for "hit the turn cap": the CLI's result
			// envelope reports subtype like "error_max_turns" or
			// the is_error flag. We treat any non-success subtype
			// as a non-clean termination and surface it via TurnsHit
			// only when the subtype indicates that specifically.
			if strings.Contains(env.Subtype, "max_turns") {
				result.TurnsHit = true
			}
			// result is the terminal event; stop processing further
			// lines even if more arrive (some CLI versions emit a
			// trailing newline or stray heartbeat).
			return result, nil
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scanner: %w", err)
	}
	if result.Stats == nil {
		return nil, fmt.Errorf("stream ended without a result event")
	}
	return result, nil
}

// streamEvent is the union envelope for stream-json events. Only the
// fields this package consumes are modeled; unknown fields are dropped
// by encoding/json without complaint.
type streamEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`

	// system.init / result
	SessionID string `json:"session_id"`

	// assistant / user
	Message streamMessage `json:"message"`

	// result
	TotalCostUSD  float64 `json:"total_cost_usd"`
	DurationMS    int     `json:"duration_ms"`
	DurationAPIMS int     `json:"duration_api_ms"`
	NumTurns      int     `json:"num_turns"`
	Usage         Usage   `json:"usage"`
	IsError       bool    `json:"is_error"`
}

type streamMessage struct {
	Content []streamBlock `json:"content"`
}

type streamBlock struct {
	Type string `json:"type"`

	// text
	Text string `json:"text"`

	// tool_use
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`

	// tool_result
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// contentString flattens a tool_result content field, which the CLI
// may emit as either a plain string or an array of content blocks.
// We collapse the array form to a single string for ToolCall.Result.
func (b streamBlock) contentString() string {
	if len(b.Content) == 0 {
		return ""
	}
	// Try string first.
	var s string
	if err := json.Unmarshal(b.Content, &s); err == nil {
		return s
	}
	// Fall back to array of {type:"text", text:"..."} blocks.
	var arr []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(b.Content, &arr); err == nil {
		var sb strings.Builder
		for _, a := range arr {
			if a.Type == "text" {
				sb.WriteString(a.Text)
			}
		}
		return sb.String()
	}
	return string(b.Content)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…[truncated]"
}

// briefToolArgs extracts the most-useful field from a tool_use
// input for stderr trace output. Falls back to a truncated JSON
// preview for unknown tools.
func briefToolArgs(name string, input json.RawMessage) string {
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil {
		return truncate(string(input), 80)
	}
	pick := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := m[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	switch name {
	case "Read", "Edit", "MultiEdit", "Write", "NotebookEdit":
		return pick("file_path", "path", "notebook_path")
	case "Bash":
		return truncate(pick("command"), 120)
	case "Glob":
		return pick("pattern")
	case "Grep":
		p := pick("pattern")
		if path := pick("path"); path != "" {
			return p + " in " + path
		}
		return p
	case "TodoWrite":
		return ""
	}
	// Unknown tool — emit a compact preview of the input.
	if b, err := json.Marshal(m); err == nil {
		return truncate(string(b), 100)
	}
	return ""
}
