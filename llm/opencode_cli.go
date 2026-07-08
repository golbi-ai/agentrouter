package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// opencodeConfigEnv lists environment variables the opencode CLI reads for
// authentication, routing, and configuration that must not leak from the
// caller. opencode auto-detects provider API keys from the ambient
// environment (its models.dev provider registry), so the common provider key
// variables are stripped as a set; the BYO-key bridge then re-injects exactly
// one decide-owned key so routing is deterministic.
var opencodeConfigEnv = []string{
	"OPENCODE_API_KEY",
	"OPENCODE_AUTH_CONTENT",
	"OPENCODE_CONFIG",
	"OPENCODE_CONFIG_CONTENT",
	"OPENCODE_CONFIG_DIR",
	"OPENCODE_PERMISSION",
	"OPENROUTER_API_KEY",
	"ANTHROPIC_API_KEY",
	"OPENAI_API_KEY",
	"GOOGLE_GENERATIVE_AI_API_KEY",
	"GEMINI_API_KEY",
}

// opencode's --dangerously-skip-permissions does not cover the
// external_directory and doom_loop permissions (default "ask") in opencode
// 1.17.3, and an "ask" hangs a TTY-less run forever — so every spawn injects
// an explicit permission posture via OPENCODE_PERMISSION. Batch completions
// additionally deny the mutating/network tools: Complete/Stream answer from
// the prompt alone and must not edit files or run commands.
const (
	opencodeBatchPermission = `{"edit":"deny","bash":"deny","webfetch":"deny","websearch":"deny","external_directory":"allow","doom_loop":"allow"}`
	opencodeAgentPermission = `{"external_directory":"allow","doom_loop":"allow"}`
)

// opencodeCLI implements Provider and Runner by shelling out to the opencode
// CLI (`opencode run`). opencode is a multi-provider agent CLI: it brings its
// own auth store, or — via WithOpencodeBridgeKey — is driven by a decide-owned
// HTTP-provider key (the BYO-key bridge, provider-onboarding-autodetect-and-bridge).
//
// Runner support is structured: `--format json` emits NDJSON events carrying
// per-step token/cost stats, tool calls, and a session ID, so unlike the
// single-shot agy adapter, ToolCalls/Stats/SessionID are populated. MaxTurns
// remains unenforced (opencode has no turn-cap flag; TurnsHit is always
// false) — the wall-clock timeout and post-hoc scope check are the budget
// floor. AllowedTools is not mapped; the permission posture above is the
// tool gate. Settings isolation: user-level opencode config still merges
// (accepted limitation); repo-level config is honored deliberately since
// propagate runs in the user's repo. The `opencode run` CLI exposes no
// sampling-control flag; Request.Temperature is ignored and every call
// samples at the vendor default.
type opencodeCLI struct {
	model        string
	bridgeEnvVar string
	bridgeKey    string
}

var (
	_ Provider = (*opencodeCLI)(nil)
	_ Runner   = (*opencodeCLI)(nil)
)

// OpencodeOption tunes the opencode provider at construction.
type OpencodeOption func(*opencodeCLI)

// WithOpencodeBridgeKey routes a decide-owned API key into the opencode
// subprocess as envVar (e.g. OPENROUTER_API_KEY), implementing the BYO-key
// bridge: opencode driven by the user's HTTP-provider key to supply agentic
// capability. Callers must only set this on an explicit, persisted opt-in
// (byo-key-tos-clean-policy — never silent credential routing).
func WithOpencodeBridgeKey(envVar, key string) OpencodeOption {
	return func(o *opencodeCLI) {
		o.bridgeEnvVar = envVar
		o.bridgeKey = key
	}
}

// NewOpencodeCLI returns an opencode CLI provider. model may be empty; the
// caller resolves any override (e.g. DECIDE_MODEL) and passes it in
// explicitly — pkg/llm reads no environment variables. When empty, -m is
// omitted and opencode uses its own configured default. Models are
// provider-prefixed in opencode's namespace (e.g.
// "openrouter/deepseek/deepseek-v4-flash", "anthropic/claude-opus-4-8").
func NewOpencodeCLI(model string, opts ...OpencodeOption) Provider {
	o := &opencodeCLI{model: model}
	for _, opt := range opts {
		opt(o)
	}
	return o
}

// opencodeBinary resolves the opencode executable. On Windows the npm shim
// on PATH is opencode.cmd; Go's exec refuses .cmd arguments containing
// special characters (the BatBadBut mitigation), so when the shim's sibling
// real binary exists it is spawned directly.
func opencodeBinary() string {
	if runtime.GOOS != "windows" {
		return "opencode"
	}
	p, err := exec.LookPath("opencode")
	if err != nil {
		return "opencode"
	}
	if ext := strings.ToLower(filepath.Ext(p)); ext == ".cmd" || ext == ".bat" {
		exe := filepath.Join(filepath.Dir(p), "node_modules", "opencode-ai", "bin", "opencode.exe")
		if _, statErr := os.Stat(exe); statErr == nil {
			return exe
		}
	}
	return p
}

// resolveModel applies explicit-per-call-beats-constructor precedence: the
// caller's per-Run override (explicit) wins, else this provider's
// constructor model.
func (o *opencodeCLI) resolveModel(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return o.model
}

// buildArgs assembles the `opencode run` argument list. The prompt is never
// an argument — it is always delivered on stdin, keeping argv flag-only
// (Windows argv limits, .cmd argument restrictions).
func (o *opencodeCLI) buildArgs(format, model string) []string {
	args := []string{"run", "--dangerously-skip-permissions"}
	if format != "" {
		args = append(args, "--format", format)
	}
	if m := o.resolveModel(model); m != "" {
		args = append(args, "-m", m)
	}
	return args
}

// env builds the subprocess environment: ambient provider/config vars
// stripped, the permission posture injected, and the bridge key (when
// configured) as the only provider credential.
func (o *opencodeCLI) env(permission string) []string {
	env := stripEnv(opencodeConfigEnv)
	env = append(env, "OPENCODE_PERMISSION="+permission)
	if o.bridgeEnvVar != "" && o.bridgeKey != "" {
		env = append(env, o.bridgeEnvVar+"="+o.bridgeKey)
	}
	return env
}

// batchArgs builds the batch-path args, pinning the workspace with --dir when
// req.Cwd is set: opencode resolves its workspace via its own project
// detection rather than the process working directory (see Run), so cmd.Dir
// alone would not retarget it.
func (o *opencodeCLI) batchArgs(req Request) []string {
	args := o.buildArgs("", "")
	if req.Cwd != "" {
		args = append(args, "--dir", req.Cwd)
	}
	return args
}

func (o *opencodeCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("opencode cli: request has no messages")
	}
	out, err := runSingleShot("opencode cli", ctx, batchRetry(transientCLISignatures), func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, opencodeBinary(), o.batchArgs(req)...)
		cmd.Env = o.env(opencodeBatchPermission)
		cmd.Dir = req.Cwd
		cmd.Stdin = strings.NewReader(flattenRequest(req))
		return cmd
	})
	if err != nil {
		return Response{}, err
	}
	return Response{Text: out}, nil
}

func (o *opencodeCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("opencode cli: request has no messages")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, opencodeBinary(), o.batchArgs(req)...)
	cmd.Env = o.env(opencodeBatchPermission)
	cmd.Dir = req.Cwd
	cmd.Stdin = strings.NewReader(flattenRequest(req))
	return startLineStream("opencode cli", cmd, cancel)
}

// Run implements Runner via `opencode run --format json`, parsing the NDJSON
// event stream for the final message, tool calls, session ID, and summed
// per-step token/cost stats. See the adapter comment for the contract.
func (o *opencodeCLI) Run(opts AgentOpts) (*AgentResult, error) {
	args := o.buildArgs("json", opts.Model)
	if opts.Cwd != "" {
		// opencode resolves its workspace itself (project detection) and
		// ignores the process working directory — verified live: without
		// --dir it edited relative to the parent process cwd. --dir pins it.
		args = append(args, "--dir", opts.Cwd)
	}

	var cmd *exec.Cmd
	if opts.Ctx != nil {
		cmd = exec.CommandContext(opts.Ctx, opencodeBinary(), args...)
	} else {
		cmd = exec.Command(opencodeBinary(), args...)
	}
	cmd.Env = o.env(opencodeAgentPermission)
	cmd.WaitDelay = cliWaitDelay
	if opts.Cwd != "" {
		cmd.Dir = opts.Cwd
	}
	cmd.Stdin = strings.NewReader(combinePrompts(opts.SystemPrompt, opts.UserPrompt))

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("opencode agent: stdout pipe: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	start := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("opencode agent: start: %w", err)
	}

	result, parseErr := parseOpencodeStream(stdout, opts.ProgressWriter)
	waitErr := cmd.Wait()
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		// Successful exit with orphaned pipes; the parse outcome decides.
		waitErr = nil
	}

	if waitErr != nil {
		if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("opencode agent: timed out")
		}
		return nil, fmt.Errorf("opencode agent: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	if parseErr != nil {
		return nil, parseErr
	}
	if result.Stats != nil {
		result.Stats.DurationMS = int(time.Since(start).Milliseconds())
	}
	return result, nil
}

// opencodeEvent is one NDJSON line of `opencode run --format json` output.
// Schema verified live against opencode 1.17.3; unknown fields and event
// types are ignored so schema drift degrades instead of failing.
type opencodeEvent struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionID"`
	Part      opencodePart    `json:"part"`
	Error     json.RawMessage `json:"error"`
}

type opencodePart struct {
	Type      string            `json:"type"`
	MessageID string            `json:"messageID"`
	Text      string            `json:"text"`   // type "text"
	Tool      string            `json:"tool"`   // type "tool"
	State     opencodeToolState `json:"state"`  // type "tool"
	Reason    string            `json:"reason"` // type "step-finish"
	Cost      float64           `json:"cost"`   // type "step-finish"
	Tokens    *opencodeTokens   `json:"tokens"` // type "step-finish"
}

type opencodeToolState struct {
	Status string          `json:"status"`
	Input  json.RawMessage `json:"input"`
	Output string          `json:"output"`
}

type opencodeTokens struct {
	Input  int `json:"input"`
	Output int `json:"output"`
	Cache  struct {
		Write int `json:"write"`
		Read  int `json:"read"`
	} `json:"cache"`
}

// parseOpencodeStream incrementally consumes the NDJSON event stream.
//
// FinalMessage accumulates the text parts of the latest assistant message
// (a new messageID resets it, so the last message wins, like the claude
// parser). Tool events append ToolCalls. step-finish events sum into Stats
// (tokens, cost) and count as turns. An error event fails the run.
func parseOpencodeStream(r io.Reader, progress io.Writer) (*AgentResult, error) {
	res := &AgentResult{}
	stats := &CLIStats{}
	sawStep := false
	var finalMsg strings.Builder
	var lastMessageID string

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev opencodeEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue // non-event noise; skip, do not fail
		}
		if ev.SessionID != "" && res.SessionID == "" {
			res.SessionID = ev.SessionID
		}
		switch ev.Type {
		case "text":
			if ev.Part.MessageID != lastMessageID {
				lastMessageID = ev.Part.MessageID
				finalMsg.Reset()
			}
			finalMsg.WriteString(ev.Part.Text)
		case "tool_use":
			res.ToolCalls = append(res.ToolCalls, ToolCall{
				Name:      ev.Part.Tool,
				Input:     ev.Part.State.Input,
				Result:    truncate(ev.Part.State.Output, 4096),
				ResultErr: ev.Part.State.Status != "" && ev.Part.State.Status != "completed",
			})
			if progress != nil {
				fmt.Fprintf(progress, "  [tool] %s %s\n", ev.Part.Tool, briefToolArgs(ev.Part.Tool, ev.Part.State.Input))
			}
		case "step_finish":
			sawStep = true
			stats.NumTurns++
			stats.TotalCostUSD += ev.Part.Cost
			if t := ev.Part.Tokens; t != nil {
				stats.Usage.InputTokens += t.Input
				stats.Usage.OutputTokens += t.Output
				stats.Usage.CacheReadInputTokens += t.Cache.Read
				stats.Usage.CacheCreationInputTokens += t.Cache.Write
			}
		case "error":
			msg := strings.TrimSpace(string(ev.Error))
			if msg == "" || msg == "null" {
				msg = line
			}
			return nil, fmt.Errorf("opencode agent: error event: %s", truncate(msg, 500))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("opencode agent: reading stream: %w", err)
	}
	res.FinalMessage = strings.TrimSpace(finalMsg.String())
	// A clean exit that produced no final message is a successful-but-empty
	// completion — a failure at the provider seam (errCLIEmptyOutput). error
	// events are already caught above; this catches the empty-yet-clean case.
	if res.FinalMessage == "" {
		return nil, fmt.Errorf("opencode agent: %w", errCLIEmptyOutput)
	}
	if sawStep {
		res.Stats = stats
	}
	return res, nil
}
