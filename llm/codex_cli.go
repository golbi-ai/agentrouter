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

// codexConfigEnv lists environment variables the codex CLI reads for
// authentication, routing, and configuration that must not leak from the
// caller. Stripping CODEX_HOME defeats a parent agent redirecting codex's
// auth/config store into a hijacked directory; codex then falls back to the
// real ~/.codex, so the user's own login is the only credential in play.
var codexConfigEnv = []string{
	"CODEX_API_KEY",
	"CODEX_ACCESS_TOKEN",
	"CODEX_HOME",
	"CODEX_SQLITE_HOME",
	"OPENAI_API_KEY",
	"OPENAI_BASE_URL",
}

// codex sandbox modes: batch completions run read-only so Complete/Stream
// answer from the prompt alone and must not edit files or run commands;
// agent runs get workspace-write, scoped to --cd. The sandbox is the tool
// gate — codex has no per-tool allowlist flag.
const (
	codexBatchSandbox = "read-only"
	codexAgentSandbox = "workspace-write"
)

// codexCLI implements Provider and Runner by shelling out to the OpenAI
// Codex CLI (`codex exec`). codex brings its own auth store (~/.codex):
// a ChatGPT subscription login or an API key the user configured there.
//
// Runner support is structured: `--json` emits JSONL events carrying the
// thread ID, per-item tool events, and per-turn token usage, so
// ToolCalls/Stats/SessionID are populated. codex reports no USD cost, so
// TotalCostUSD stays 0 (verified: cached_input_tokens is a subset of
// input_tokens, not additive — the CLI's human "tokens used" readout equals
// input - cached + output). MaxTurns remains unenforced (codex has no
// turn-cap flag; TurnsHit is always false) — the wall-clock timeout and
// post-hoc scope check are the budget floor. AllowedTools is not mapped;
// the sandbox mode above is the tool gate. Settings isolation: user-level
// ~/.codex/config.toml still applies (accepted limitation, the agy posture;
// --ignore-user-config exists but is deliberately not used so the user's
// own config and trust posture stay intact).
//
// Batch runs pass --skip-git-repo-check (read-only, may run anywhere);
// agent runs do not, keeping codex's trusted-directory posture — a non-git
// cwd aborts with "Not inside a trusted directory" before any model call
// (verified live), and propagate always runs at a git root.
//
// codex exposes no sampling-temperature flag (its `-c key=value` config
// overrides tune reasoning effort, not classic sampling); Request.Temperature
// is ignored and every call samples at the vendor default.
type codexCLI struct {
	model string
}

var (
	_ Provider = (*codexCLI)(nil)
	_ Runner   = (*codexCLI)(nil)
)

// NewCodexCLI returns a codex CLI provider. model may be empty; the caller
// resolves any override (e.g. DECIDE_MODEL) and passes it in explicitly —
// pkg/llm reads no environment variables. When empty, -m is omitted and
// codex uses its own configured default (gpt-5.5 on codex-cli 0.142.5).
func NewCodexCLI(model string) Provider {
	return &codexCLI{model: model}
}

// resolveModel applies explicit-per-call-beats-constructor precedence: the
// caller's per-Run/Complete override (explicit) wins, else this provider's
// constructor model.
func (c *codexCLI) resolveModel(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return c.model
}

// buildArgs assembles the shared `codex exec` argument prefix. The prompt is
// never an argument — the trailing "-" (appended by batchArgs/agentArgs)
// makes codex read it from stdin, keeping argv flag-only.
func (c *codexCLI) buildArgs(jsonOut bool, sandbox, model string) []string {
	args := []string{"exec", "-s", sandbox, "--color", "never"}
	if jsonOut {
		args = append(args, "--json")
	}
	if m := c.resolveModel(model); m != "" {
		args = append(args, "-m", m)
	}
	return args
}

// batchArgs is the Complete/Stream argument list: read-only sandbox, plain
// text output (stdout carries only the final message; progress goes to
// stderr — verified live), runnable outside a git repo.
func (c *codexCLI) batchArgs() []string {
	return append(c.buildArgs(false, codexBatchSandbox, ""), "--skip-git-repo-check", "-")
}

// agentArgs is the Run argument list: JSONL events, workspace-write sandbox.
// codex resolves its workspace from --cd, not the process working directory
// (verified live: with --cd set, the file write landed in the --cd directory,
// not the process cwd) — cmd.Dir is still set as a harmless second anchor.
func (c *codexCLI) agentArgs(model, cwd string) []string {
	args := c.buildArgs(true, codexAgentSandbox, model)
	if cwd != "" {
		args = append(args, "--cd", cwd)
	}
	return append(args, "-")
}

// codexEnv returns a copy of os.Environ() with codex configuration variables
// stripped, so the subprocess uses its own authentication.
func codexEnv() []string {
	return stripEnv(codexConfigEnv)
}

func (c *codexCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("codex cli: request has no messages")
	}
	out, err := runSingleShot("codex cli", ctx, batchRetry(transientCLISignatures), func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "codex", c.batchArgs()...)
		cmd.Env = codexEnv()
		cmd.Dir = req.Cwd
		cmd.Stdin = strings.NewReader(flattenRequest(req))
		return cmd
	})
	if err != nil {
		return Response{}, err
	}
	return Response{Text: out}, nil
}

func (c *codexCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("codex cli: request has no messages")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "codex", c.batchArgs()...)
	cmd.Env = codexEnv()
	cmd.Dir = req.Cwd
	cmd.Stdin = strings.NewReader(flattenRequest(req))
	return startLineStream("codex cli", cmd, cancel)
}

// Run implements Runner via `codex exec --json`, parsing the JSONL event
// stream for the final message, tool items, thread ID, and summed per-turn
// token usage. See the adapter comment for the contract.
func (c *codexCLI) Run(opts AgentOpts) (*AgentResult, error) {
	args := c.agentArgs(opts.Model, opts.Cwd)

	var cmd *exec.Cmd
	if opts.Ctx != nil {
		cmd = exec.CommandContext(opts.Ctx, "codex", args...)
	} else {
		cmd = exec.Command("codex", args...)
	}
	cmd.Env = codexEnv()
	cmd.WaitDelay = cliWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	cmd.Stdin = strings.NewReader(combinePrompts(opts.SystemPrompt, opts.UserPrompt))

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex agent: stdout pipe: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("codex agent: start: %w", err)
	}

	result, parseErr := parseCodexStream(stdout, opts.ProgressWriter)
	waitErr := cmd.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		// Successful exit with orphaned pipes; the parse outcome decides.
		waitErr = nil
	}

	if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("codex agent: timed out")
	}
	if err := codexRunError(parseErr, waitErr, stderr.String()); err != nil {
		return nil, err
	}
	if result.Stats != nil {
		result.Stats.DurationMS = int(time.Since(start).Milliseconds())
	}
	return result, nil
}

// codexRunError picks the error to surface from a codex agent run given the
// stream parse result and the process wait result.
//
// A turn.failed / error event exits non-zero with an empty stderr (verified
// live), so a structured parse error is normally reported ahead of the generic
// wait error — the parsed message is the informative one. The exception is the
// empty-output sentinel on a non-zero exit: a clean-but-empty stream carrying
// no final message is better explained by the process's own stderr (e.g. an
// auth/config failure that emitted only thread.started before exiting 1) than
// by the generic "produced empty output". Preferring the wait error there keeps
// the exit status and stderr from being masked — the safe-ordering property
// empty-output-as-provider-error documents for the wait-first adapters, which
// codex would otherwise violate by checking the parse error first.
func codexRunError(parseErr, waitErr error, stderr string) error {
	if parseErr != nil && !(errors.Is(parseErr, errCLIEmptyOutput) && waitErr != nil) {
		return parseErr
	}
	if waitErr != nil {
		return fmt.Errorf("codex agent: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr))
	}
	return parseErr
}

// codexEvent is one JSONL line of `codex exec --json` output. Schema
// verified live against codex-cli 0.142.5; unknown fields and event types
// are ignored so schema drift degrades instead of failing.
type codexEvent struct {
	Type     string          `json:"type"`
	ThreadID string          `json:"thread_id"` // thread.started
	Item     json.RawMessage `json:"item"`      // item.completed
	Usage    *codexUsage     `json:"usage"`     // turn.completed
	Error    *codexError     `json:"error"`     // turn.failed
	Message  string          `json:"message"`   // top-level error
}

type codexUsage struct {
	InputTokens       int `json:"input_tokens"`
	CachedInputTokens int `json:"cached_input_tokens"`
	OutputTokens      int `json:"output_tokens"`
}

type codexError struct {
	Message string `json:"message"`
}

// codexItem is the item payload of an item.completed event. The union of
// the fields decide consumes across item types; the raw JSON is preserved
// as the ToolCall input.
type codexItem struct {
	Type             string `json:"type"`
	Text             string `json:"text"`              // agent_message
	Command          string `json:"command"`           // command_execution
	AggregatedOutput string `json:"aggregated_output"` // command_execution
	Status           string `json:"status"`            // command_execution, file_change, ...
	Changes          []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	} `json:"changes"` // file_change
}

// codexToolItems maps the item types recorded as ToolCalls. agent_message
// becomes FinalMessage; reasoning/todo_list and unknown types are skipped.
// An item of type "error" is deliberately NOT fatal: codex emits non-fatal
// error items (e.g. a model-metadata warning) and continues — fatal failures
// arrive as turn.failed or a top-level error event.
var codexToolItems = map[string]bool{
	"command_execution": true,
	"file_change":       true,
	"mcp_tool_call":     true,
	"web_search":        true,
}

// parseCodexStream incrementally consumes the JSONL event stream.
//
// item.completed agent_message events set FinalMessage (last wins).
// item.completed tool items append ToolCalls (Input = the raw item JSON,
// Result = the aggregated output or file-change summary, ResultErr =
// status "failed"). turn.completed events sum usage into Stats and count
// as turns. turn.failed or a top-level error event fails the run.
func parseCodexStream(r io.Reader, progress io.Writer) (*AgentResult, error) {
	res := &AgentResult{}
	stats := &CLIStats{}
	sawTurn := false

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev codexEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // non-event noise; skip, do not fail
		}
		switch ev.Type {
		case "thread.started":
			if ev.ThreadID != "" && res.SessionID == "" {
				res.SessionID = ev.ThreadID
			}
		case "item.completed":
			var item codexItem
			if err := json.Unmarshal(ev.Item, &item); err != nil {
				continue
			}
			switch {
			case item.Type == "agent_message":
				if t := strings.TrimSpace(item.Text); t != "" {
					res.FinalMessage = t
				}
			case codexToolItems[item.Type]:
				res.ToolCalls = append(res.ToolCalls, ToolCall{
					Name:      item.Type,
					Input:     ev.Item,
					Result:    truncate(codexItemResult(item), 4096),
					ResultErr: item.Status == "failed",
				})
				if progress != nil {
					fmt.Fprintf(progress, "  [tool] %s %s\n", item.Type, truncate(codexItemBrief(item), 120))
				}
			}
		case "turn.completed":
			sawTurn = true
			stats.NumTurns++
			if u := ev.Usage; u != nil {
				stats.Usage.InputTokens += u.InputTokens
				stats.Usage.CacheReadInputTokens += u.CachedInputTokens
				stats.Usage.OutputTokens += u.OutputTokens
			}
		case "turn.failed":
			msg := line
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
			}
			return nil, fmt.Errorf("codex agent: turn failed: %s", truncate(msg, 500))
		case "error":
			msg := ev.Message
			if msg == "" {
				msg = line
			}
			return nil, fmt.Errorf("codex agent: error event: %s", truncate(msg, 500))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("codex agent: reading stream: %w", err)
	}
	// A clean exit that produced no final message is a successful-but-empty
	// completion — a failure at the provider seam, never empty map-reduce
	// input (errCLIEmptyOutput). turn.failed / error events are already caught
	// above, so this catches only the empty-yet-otherwise-clean case.
	res.FinalMessage = strings.TrimSpace(res.FinalMessage)
	if res.FinalMessage == "" {
		return nil, fmt.Errorf("codex agent: %w", errCLIEmptyOutput)
	}
	if sawTurn {
		res.Stats = stats
	}
	return res, nil
}

// codexItemResult extracts the observable outcome of a tool item for
// ToolCall.Result: the command's aggregated output, or a "kind path"
// summary per file change.
func codexItemResult(item codexItem) string {
	if item.AggregatedOutput != "" {
		return item.AggregatedOutput
	}
	var b strings.Builder
	for i, ch := range item.Changes {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(ch.Kind + " " + ch.Path)
	}
	return b.String()
}

// codexItemBrief is the one-line progress-trace summary of a tool item.
func codexItemBrief(item codexItem) string {
	if item.Command != "" {
		return item.Command
	}
	return codexItemResult(item)
}
