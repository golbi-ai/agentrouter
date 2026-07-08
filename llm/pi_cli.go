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
	"time"
)

// piConfigEnv lists environment variables the pi CLI reads for
// authentication, routing, and configuration that must not leak from the
// caller. pi resolves provider API keys from the ambient environment before
// its own key store, so the common provider key variables are stripped as a
// set; pi then authenticates deterministically from its own auth store
// (~/.pi/agent/auth.json).
var piConfigEnv = []string{
	"PI_CODING_AGENT_DIR",
	"PI_CODING_AGENT_SESSION_DIR",
	"OPENROUTER_API_KEY",
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_OAUTH_TOKEN",
	"OPENAI_API_KEY",
	"GEMINI_API_KEY",
	"GOOGLE_GENERATIVE_AI_API_KEY",
}

// piEnv returns a copy of os.Environ() with pi configuration variables
// stripped, so the subprocess uses its own authentication.
func piEnv() []string {
	return stripEnv(piConfigEnv)
}

// piCLI implements Provider and Runner by shelling out to the pi CLI
// (@earendil-works/pi-coding-agent). pi is a BYO-key multi-provider agent
// CLI: it brings its own key store (~/.pi/agent/auth.json) with no
// consumer-subscription login.
//
// pi is full-trust by design — it has no permission system and no sandbox
// (its docs intentionally exclude permission popups from the core). The
// hygiene flag set closes the extension/config surface instead: --offline
// (no update-check/telemetry network calls), --no-session (ephemeral, no
// session file), --no-extensions, --no-skills, --no-prompt-templates,
// --no-context-files (no AGENTS.md/CLAUDE.md injection), --no-approve
// (ignore project-local files). Batch completions additionally pass
// --no-tools: Complete/Stream answer from the prompt alone and must not
// edit files or run commands.
//
// Runner support is structured: `--mode json` emits a JSONL event stream
// carrying per-message token/cost usage, tool-execution events, and a
// session ID, so ToolCalls/Stats/SessionID are populated (schema verified
// live against pi 0.80.3). MaxTurns remains unenforced (pi has no turn-cap
// flag; TurnsHit is always false) — the wall-clock timeout and post-hoc
// scope check are the budget floor. AllowedTools is not mapped (pi's
// --tools allowlist could carry it later). SystemPrompt is prepended to
// UserPrompt on stdin rather than passed via pi's --system-prompt flag so
// arbitrary prompt text never enters argv (Windows argv limits, .cmd
// argument restrictions). pi binds its workspace to the process working
// directory (verified live with a file-write probe), so Run sets only
// cmd.Dir — no directory flag exists or is needed. Note for Windows: pi's
// bash tool requires a bash on PATH (e.g. Git Bash); without one, agent
// runs that shell out will report tool errors.
//
// pi exposes no sampling-control flag; Request.Temperature is ignored and
// every call samples at the vendor default.
type piCLI struct {
	model string
}

var (
	_ Provider = (*piCLI)(nil)
	_ Runner   = (*piCLI)(nil)
)

// NewPiCLI returns a pi CLI provider. model may be empty; the caller resolves
// any override (e.g. DECIDE_MODEL) and passes it in explicitly — pkg/llm
// reads no environment variables. When empty, --model is omitted and pi uses
// its own configured default. Models are provider-prefixed in pi's namespace
// (e.g. "openrouter/deepseek/deepseek-v4-flash").
func NewPiCLI(model string) Provider {
	return &piCLI{model: model}
}

// resolveModel applies explicit-per-call-beats-constructor precedence: the
// caller's per-Run override (explicit) wins, else this provider's
// constructor model.
func (p *piCLI) resolveModel(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return p.model
}

// buildArgs assembles the pi argument list. The prompt is never an
// argument — it is always delivered on stdin (pi forces print mode when
// stdin is not a TTY), keeping argv flag-only (Windows argv limits, .cmd
// argument restrictions; the npm pi.cmd shim spawns fine from Go with
// flag-only argv, verified live). mode "" is the batch posture: -p plus
// --no-tools. mode "json" is the agent posture: --mode json emits the
// JSONL event stream with tools enabled.
func (p *piCLI) buildArgs(mode, model string) []string {
	args := []string{
		"--offline",
		"--no-session",
		"--no-extensions",
		"--no-skills",
		"--no-prompt-templates",
		"--no-context-files",
		"--no-approve",
	}
	if mode == "json" {
		args = append(args, "--mode", "json")
	} else {
		args = append(args, "-p", "--no-tools")
	}
	if m := p.resolveModel(model); m != "" {
		args = append(args, "--model", m)
	}
	return args
}

func (p *piCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("pi cli: request has no messages")
	}
	out, err := runSingleShot("pi cli", ctx, batchRetry(transientCLISignatures), func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "pi", p.buildArgs("", "")...)
		cmd.Env = piEnv()
		cmd.Dir = req.Cwd
		cmd.Stdin = strings.NewReader(flattenRequest(req))
		return cmd
	})
	if err != nil {
		return Response{}, err
	}
	return Response{Text: out}, nil
}

func (p *piCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("pi cli: request has no messages")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "pi", p.buildArgs("", "")...)
	cmd.Env = piEnv()
	cmd.Dir = req.Cwd
	cmd.Stdin = strings.NewReader(flattenRequest(req))
	return startLineStream("pi cli", cmd, cancel)
}

// Run implements Runner via `pi --mode json`, parsing the JSONL event
// stream for the final message, tool calls, session ID, and summed
// per-message token/cost stats. See the adapter comment for the contract.
//
// pi's json-mode exit code stays 0 on model errors (verified live) — the
// event stream is the truth: a final assistant message with stopReason
// "error" or "aborted" fails the run.
func (p *piCLI) Run(opts AgentOpts) (*AgentResult, error) {
	args := p.buildArgs("json", opts.Model)

	var cmd *exec.Cmd
	if opts.Ctx != nil {
		cmd = exec.CommandContext(opts.Ctx, "pi", args...)
	} else {
		cmd = exec.Command("pi", args...)
	}
	cmd.Env = piEnv()
	cmd.WaitDelay = cliWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	cmd.Stdin = strings.NewReader(combinePrompts(opts.SystemPrompt, opts.UserPrompt))

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("pi agent: stdout pipe: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("pi agent: start: %w", err)
	}

	result, parseErr := parsePiStream(stdout, opts.ProgressWriter)
	waitErr := cmd.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		// Successful exit with orphaned pipes; the parse outcome decides.
		waitErr = nil
	}

	if waitErr != nil {
		if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("pi agent: timed out")
		}
		return nil, fmt.Errorf("pi agent: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	if parseErr != nil {
		return nil, parseErr
	}
	if result.Stats != nil {
		result.Stats.DurationMS = int(time.Since(start).Milliseconds())
	}
	return result, nil
}

// piEvent is one JSONL line of `pi --mode json` output. Schema verified
// live against pi 0.80.3; unknown fields and event types are ignored so
// schema drift degrades instead of failing.
type piEvent struct {
	Type string `json:"type"`

	// session
	ID string `json:"id"`

	// message_end / turn_end
	Message piMessage `json:"message"`

	// message_update
	AssistantMessageEvent piAssistantEvent `json:"assistantMessageEvent"`

	// tool_execution_start / tool_execution_end
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	Args       json.RawMessage `json:"args"`
	Result     json.RawMessage `json:"result"`
	IsError    bool            `json:"isError"`
}

type piMessage struct {
	Role         string      `json:"role"`
	Content      []piContent `json:"content"`
	Usage        piUsage     `json:"usage"`
	StopReason   string      `json:"stopReason"`
	ErrorMessage string      `json:"errorMessage"`
}

// text joins the message's text content blocks (thinking and toolCall
// blocks are not part of the visible reply).
func (m piMessage) text() string {
	var sb strings.Builder
	for _, c := range m.Content {
		if c.Type == "text" {
			sb.WriteString(c.Text)
		}
	}
	return strings.TrimSpace(sb.String())
}

type piContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type piUsage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
	Cost       struct {
		Total float64 `json:"total"`
	} `json:"cost"`
}

type piAssistantEvent struct {
	Type  string    `json:"type"`
	Error piMessage `json:"error"` // type "error": the failed assistant message
}

// parsePiStream incrementally consumes the JSONL event stream.
//
// The session header yields SessionID. Assistant message_end events sum
// usage/cost into Stats and carry the reply text (the last assistant
// message with non-empty text wins, like the claude parser); message_end
// events for other roles (user, toolResult) are skipped. turn_end events
// count as turns. tool_execution_start/_end pairs, matched by toolCallId,
// become ToolCalls. The terminal error state is evaluated at end of
// stream from the last assistant message's stopReason so that pi's
// auto-retry (a failed message followed by a successful one) does not
// fail the run.
func parsePiStream(r io.Reader, progress io.Writer) (*AgentResult, error) {
	res := &AgentResult{}
	stats := &CLIStats{}
	sawAssistant := false
	pendingByID := map[string]int{} // toolCallId -> index in res.ToolCalls
	var lastStop, lastErrMsg string

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev piEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // non-event noise; skip, do not fail
		}
		switch ev.Type {
		case "session":
			if res.SessionID == "" {
				res.SessionID = ev.ID
			}
		case "message_end":
			if ev.Message.Role != "assistant" {
				continue
			}
			sawAssistant = true
			stats.TotalCostUSD += ev.Message.Usage.Cost.Total
			stats.Usage.InputTokens += ev.Message.Usage.Input
			stats.Usage.OutputTokens += ev.Message.Usage.Output
			stats.Usage.CacheReadInputTokens += ev.Message.Usage.CacheRead
			stats.Usage.CacheCreationInputTokens += ev.Message.Usage.CacheWrite
			lastStop, lastErrMsg = ev.Message.StopReason, ev.Message.ErrorMessage
			if t := ev.Message.text(); t != "" {
				res.FinalMessage = t
			}
		case "message_update":
			// The terminal error assistantMessageEvent carries the failed
			// assistant message. Record its stop state without summing
			// usage (the following message_end sums it once); a later
			// successful message supersedes it.
			if ev.AssistantMessageEvent.Type == "error" {
				lastStop = ev.AssistantMessageEvent.Error.StopReason
				lastErrMsg = ev.AssistantMessageEvent.Error.ErrorMessage
				if lastStop == "" {
					lastStop = "error"
				}
			}
		case "turn_end":
			stats.NumTurns++
		case "tool_execution_start":
			res.ToolCalls = append(res.ToolCalls, ToolCall{
				Name:  ev.ToolName,
				Input: ev.Args,
			})
			pendingByID[ev.ToolCallID] = len(res.ToolCalls) - 1
			if progress != nil {
				fmt.Fprintf(progress, "  [tool] %s %s\n", ev.ToolName, briefToolArgs(ev.ToolName, ev.Args))
			}
		case "tool_execution_end":
			idx, ok := pendingByID[ev.ToolCallID]
			if !ok {
				continue
			}
			res.ToolCalls[idx].Result = truncate(piResultString(ev.Result), 4096)
			res.ToolCalls[idx].ResultErr = ev.IsError
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("pi agent: reading stream: %w", err)
	}
	if lastStop == "error" || lastStop == "aborted" {
		msg := lastErrMsg
		if msg == "" {
			msg = lastStop
		}
		return nil, fmt.Errorf("pi agent: model error: %s", truncate(msg, 500))
	}
	res.FinalMessage = strings.TrimSpace(res.FinalMessage)
	// A clean stop (not the error/aborted case above) that still produced no
	// final message is a successful-but-empty completion — a failure at the
	// provider seam (errCLIEmptyOutput), never empty map-reduce input.
	if res.FinalMessage == "" {
		return nil, fmt.Errorf("pi agent: %w", errCLIEmptyOutput)
	}
	if sawAssistant {
		res.Stats = stats
	}
	return res, nil
}

// piResultString flattens a tool_execution_end result, which pi emits as a
// content-block envelope ({"content":[{"type":"text","text":...}]}); plain
// strings and unknown shapes fall back to their raw JSON.
func piResultString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var env struct {
		Content []piContent `json:"content"`
	}
	if err := json.Unmarshal(raw, &env); err == nil && len(env.Content) > 0 {
		var sb strings.Builder
		for _, c := range env.Content {
			if c.Type == "text" {
				sb.WriteString(c.Text)
			}
		}
		return sb.String()
	}
	return string(raw)
}
