package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// cursorConfigEnv lists environment variables the cursor-agent CLI reads for
// authentication, routing, and configuration that must not leak from the
// caller. The subscription login token itself lives under %APPDATA%/Cursor
// (auth.json); APPDATA is not stripped — an accepted limitation, like the
// user-level config merge in the opencode adapter.
var cursorConfigEnv = []string{
	"CURSOR_API_KEY",
	"CURSOR_AUTH_TOKEN",
	"CURSOR_API_BASE_URL",
	"CURSOR_API_ENDPOINT",
	"CURSOR_CONFIG_DIR",
	"CURSOR_DATA_DIR",
}

// cursorEnv returns a copy of os.Environ() with cursor configuration
// variables stripped, so the subprocess authenticates only via its own
// stored subscription login.
func cursorEnv() []string {
	return stripEnv(cursorConfigEnv)
}

// cursorCLI implements Provider and Runner by shelling out to the Cursor CLI
// (`cursor-agent`). cursor-agent is a subscription agent CLI: it brings its
// own auth store (the Cursor login), with no BYO-key bridge.
//
// Windows spawn: the prompt is always delivered on stdin (`-p` print mode
// infers piped input), so argv stays flag-only and the cursor-agent.cmd shim
// is spawned directly — verified live that Go's exec runs the shim without
// tripping the BatBadBut argument validation. No sibling real binary exists
// (the shim resolves versions/<ver>/node.exe index.js itself), so unlike
// opencodeBinary there is nothing to bypass to.
//
// Runner support is structured: `--output-format stream-json` emits NDJSON
// events carrying tool calls, a session ID, and a terminal result envelope
// with durations and token usage — but no cost and no turn count, so
// TotalCostUSD/NumTurns stay 0 and the cost/turn budgets cannot fire; the
// wall-clock timeout and post-hoc scope check are the budget floor. MaxTurns
// is unenforced (cursor has no turn-cap flag; TurnsHit is always false).
// AllowedTools is not mapped — the mode flags are the tool gate: batch
// completions run `--mode ask` (read-only Q&A; no edits, no commands) while
// agent runs use `--force` so edits apply. Every headless spawn passes
// `--trust`: the workspace-trust gate applies even to read-only ask mode and
// exits 1 without it (verified live). The workspace defaults to the process
// working directory (verified via a live file-write probe), so cmd.Dir binds
// it — no --workspace flag needed. There is no --append-system-prompt
// analogue; SystemPrompt is prepended to UserPrompt as plain text.
//
// cursor-agent exposes no sampling-control flag; Request.Temperature is
// ignored and every call samples at the vendor default.
type cursorCLI struct {
	model string
}

var (
	_ Provider = (*cursorCLI)(nil)
	_ Runner   = (*cursorCLI)(nil)
)

// NewCursorCLI returns a Cursor CLI provider. model may be empty; the caller
// resolves any override (e.g. DECIDE_MODEL) and passes it in explicitly —
// pkg/llm reads no environment variables. When empty, --model is omitted and
// cursor-agent uses the account's configured default model.
func NewCursorCLI(model string) Provider {
	return &cursorCLI{model: model}
}

// resolveModel applies explicit-per-call-beats-constructor precedence: the
// caller's per-Run override (explicit) wins, else this provider's
// constructor model.
func (c *cursorCLI) resolveModel(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return c.model
}

// buildArgs assembles the cursor-agent argument list. The prompt is never an
// argument — it is always delivered on stdin, keeping argv flag-only
// (Windows .cmd argument restrictions). agentic selects between the mutating
// agent posture (--force: edits apply) and the read-only batch posture
// (--mode ask: Q&A only, no edits or commands). --trust is unconditional:
// headless runs exit 1 at the workspace-trust gate without it.
func (c *cursorCLI) buildArgs(format string, agentic bool, model string) []string {
	args := []string{"-p", "--trust", "--output-format", format}
	if agentic {
		args = append(args, "--force")
	} else {
		args = append(args, "--mode", "ask")
	}
	if m := c.resolveModel(model); m != "" {
		args = append(args, "--model", m)
	}
	return args
}

func (c *cursorCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("cursor cli: request has no messages")
	}
	out, err := runSingleShot("cursor cli", ctx, batchRetry(transientCLISignatures), func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "cursor-agent", c.buildArgs("text", false, "")...)
		cmd.Env = cursorEnv()
		cmd.Dir = req.Cwd
		cmd.Stdin = strings.NewReader(flattenRequest(req))
		return cmd
	})
	if err != nil {
		return Response{}, err
	}
	return Response{Text: out}, nil
}

func (c *cursorCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("cursor cli: request has no messages")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "cursor-agent", c.buildArgs("text", false, "")...)
	cmd.Env = cursorEnv()
	cmd.Dir = req.Cwd
	cmd.Stdin = strings.NewReader(flattenRequest(req))
	return startLineStream("cursor cli", cmd, cancel)
}

// Run implements Runner via `cursor-agent -p --force --trust --output-format
// stream-json`, parsing the NDJSON event stream for the final message, tool
// calls, session ID, and the terminal result envelope's duration/usage
// stats. See the adapter comment for the contract.
func (c *cursorCLI) Run(opts AgentOpts) (*AgentResult, error) {
	args := c.buildArgs("stream-json", true, opts.Model)

	var cmd *exec.Cmd
	if opts.Ctx != nil {
		cmd = exec.CommandContext(opts.Ctx, "cursor-agent", args...)
	} else {
		cmd = exec.Command("cursor-agent", args...)
	}
	cmd.Env = cursorEnv()
	cmd.WaitDelay = cliWaitDelay
	if opts.Cwd != "" {
		// cursor-agent's workspace defaults to the process working
		// directory (verified live: a file-write probe landed relative to
		// cmd.Dir), so setting Dir is sufficient to pin the workspace.
		cmd.Dir = opts.Cwd
	}
	cmd.Stdin = strings.NewReader(combinePrompts(opts.SystemPrompt, opts.UserPrompt))

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("cursor agent: stdout pipe: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cursor agent: start: %w", err)
	}

	result, parseErr := parseCursorStream(stdout, opts.ProgressWriter)
	waitErr := cmd.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		// Successful exit with orphaned pipes; the parse outcome decides.
		waitErr = nil
	}

	if waitErr != nil {
		if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("cursor agent: timed out")
		}
		return nil, fmt.Errorf("cursor agent: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	if parseErr != nil {
		return nil, parseErr
	}
	return result, nil
}

// cursorEvent is one NDJSON line of `cursor-agent --output-format
// stream-json` output. Schema verified live against cursor-agent
// 2026.07.01-41b2de7; unknown fields and event types are ignored so schema
// drift degrades instead of failing.
type cursorEvent struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	Message   cursorMessage   `json:"message"`   // type "assistant"
	ToolCall  json.RawMessage `json:"tool_call"` // type "tool_call"

	// type "result" (terminal)
	IsError       bool        `json:"is_error"`
	DurationMS    int         `json:"duration_ms"`
	DurationAPIMS int         `json:"duration_api_ms"`
	Result        string      `json:"result"`
	Usage         cursorUsage `json:"usage"`
}

type cursorMessage struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// cursorUsage is the result event's token envelope. cursor reports token
// counts (camelCase keys) but no cost and no turn count.
type cursorUsage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CacheReadTokens  int `json:"cacheReadTokens"`
	CacheWriteTokens int `json:"cacheWriteTokens"`
}

// cursorToolCall unwraps a tool_call event's payload. The payload nests
// args/result under a single per-tool wrapper key like "editToolCall"
// (alongside bookkeeping keys such as toolCallId); the tool name is that key
// trimmed of the "ToolCall" suffix.
func cursorToolCall(raw json.RawMessage) (name string, args, result json.RawMessage, ok bool) {
	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return "", nil, nil, false
	}
	for k, v := range wrapper {
		if !strings.HasSuffix(k, "ToolCall") {
			continue
		}
		var tc struct {
			Args   json.RawMessage `json:"args"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(v, &tc); err != nil {
			return "", nil, nil, false
		}
		return strings.TrimSuffix(k, "ToolCall"), tc.Args, tc.Result, true
	}
	return "", nil, nil, false
}

// cursorResultErr reports whether a tool result payload carries an error:
// completed tool calls wrap their outcome under a "success" or "error" key.
func cursorResultErr(result json.RawMessage) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(result, &m); err != nil {
		return false
	}
	_, hasErr := m["error"]
	return hasErr
}

// parseCursorStream incrementally consumes the NDJSON event stream.
//
// Assistant text blocks accumulate as the fallback final message; the
// terminal result event's own result text wins when present. tool_call
// events append a ToolCall on their "completed" subtype (the "started"
// subtype carries no result yet). The terminal result event supplies
// SessionID, durations, and token usage; is_error fails the run. A stream
// that ends without a result event is an error (like the claude parser).
func parseCursorStream(r io.Reader, progress io.Writer) (*AgentResult, error) {
	res := &AgentResult{}
	var text strings.Builder

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev cursorEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // non-event noise; skip, do not fail
		}
		if ev.SessionID != "" && res.SessionID == "" {
			res.SessionID = ev.SessionID
		}
		switch ev.Type {
		case "assistant":
			for _, block := range ev.Message.Content {
				if block.Type == "text" {
					text.WriteString(block.Text)
				}
			}
		case "tool_call":
			if ev.Subtype != "completed" {
				continue
			}
			name, args, result, ok := cursorToolCall(ev.ToolCall)
			if !ok {
				continue
			}
			res.ToolCalls = append(res.ToolCalls, ToolCall{
				Name:      name,
				Input:     args,
				Result:    truncate(string(result), 4096),
				ResultErr: cursorResultErr(result),
			})
			if progress != nil {
				fmt.Fprintf(progress, "  [tool] %s %s\n", name, briefToolArgs(name, args))
			}
		case "result":
			if ev.IsError {
				msg := strings.TrimSpace(ev.Result)
				if msg == "" {
					msg = line
				}
				return nil, fmt.Errorf("cursor agent: error result: %s", truncate(msg, 500))
			}
			res.FinalMessage = strings.TrimSpace(ev.Result)
			if res.FinalMessage == "" {
				res.FinalMessage = strings.TrimSpace(text.String())
			}
			// Neither the result envelope nor the accumulated assistant text
			// carried a final message: a successful-but-empty completion — a
			// failure at the provider seam (errCLIEmptyOutput), never empty
			// map-reduce input. is_error is already handled above.
			if res.FinalMessage == "" {
				return nil, fmt.Errorf("cursor agent: %w", errCLIEmptyOutput)
			}
			res.Stats = &CLIStats{
				DurationMS:    ev.DurationMS,
				DurationAPIMS: ev.DurationAPIMS,
				Usage: Usage{
					InputTokens:              ev.Usage.InputTokens,
					OutputTokens:             ev.Usage.OutputTokens,
					CacheReadInputTokens:     ev.Usage.CacheReadTokens,
					CacheCreationInputTokens: ev.Usage.CacheWriteTokens,
				},
			}
			// result is the terminal event; stop processing further lines.
			return res, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("cursor agent: reading stream: %w", err)
	}
	return nil, fmt.Errorf("cursor agent: stream ended without a result event")
}
