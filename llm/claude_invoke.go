// Claude CLI invocation internals, part of pkg/llm: every call to the claude
// binary goes through here so the binary name, default flags, model selection,
// and error handling are defined in one place.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
)

// defaultModel is the model used for every claude invocation that doesn't
// override it via Opts.Model / AgentOpts.Model, AGENTROUTER_MODEL, or
// DECIDE_MODEL. See resolveModel / ResolveModelWithDefault.
//
// opus[1m] keeps the 1M-token context window the review pipeline depends on
// (review-corpus-map-reduce) while billing the subscription window.
// sonnet[1m] is deliberately NOT the default: requests addressed to it bill
// extra-usage credits at any prompt size — never the subscription window —
// and fail with a 429 at zero credit balance (issue #111). Unexported: it is
// an implementation detail of the claude CLI adapter, not part of the
// package's public surface (see decide-model-env-var-override).
const defaultModel = "opus[1m]"

// EnvModelAgentRouter is the primary environment variable that overrides the
// resolved model for any claude invocation without an explicit per-call
// model. It takes precedence over EnvModel (DECIDE_MODEL). The generic,
// module-neutral name matches this package's pre-extraction identity as
// github.com/golbi-ai/agentrouter (#261 Phase 0) — a public module must not
// read a decide-branded env var as its primary override.
const EnvModelAgentRouter = "AGENTROUTER_MODEL"

// EnvModel is DECIDE_MODEL, decide's original model-override variable. It
// remains a fully supported fallback checked after EnvModelAgentRouter: when
// both are set, AGENTROUTER_MODEL wins. decide's own user-facing docs/help
// keep documenting DECIDE_MODEL. It is an operator escape hatch for when the
// default model is rate-limited, billed differently on the operator's plan,
// or degraded. The value is passed through to the claude CLI unvalidated;
// the CLI rejects unknown models.
const EnvModel = "DECIDE_MODEL"

// overrideNotice ensures the model-override stderr notice prints once per
// process, not once per LLM call (capture and review fan out many calls).
var overrideNotice sync.Once

// modelEnvOverride resolves the model-override environment variables with
// AGENTROUTER_MODEL taking precedence over the DECIDE_MODEL fallback,
// returning the value and which variable supplied it ("" and "" when
// neither is set). Shared by ResolveModelWithDefault and every agent-CLI
// adapter that resolves its own model fallback (agy, codex, cursor, kiro,
// opencode, pi) so all of them apply identical env-var precedence
// (decide-model-env-var-override). Only ResolveModelWithDefault prints the
// override notice — the adapters use the value silently, unchanged from
// their pre-existing behavior.
func modelEnvOverride() (value, source string) {
	if v := os.Getenv(EnvModelAgentRouter); v != "" {
		return v, EnvModelAgentRouter
	}
	if v := os.Getenv(EnvModel); v != "" {
		return v, EnvModel
	}
	return "", ""
}

// resolveModel returns the model for one claude invocation: the explicit
// per-call value when set, else the AGENTROUTER_MODEL/DECIDE_MODEL
// environment variables, else defaultModel. When an env var drives the
// choice, a one-line notice is printed to stderr (once per process) so
// overridden runs are never silent — review quality in particular depends
// on the default's 1M-token context window (see review-corpus-map-reduce).
func resolveModel(explicit string) string {
	return ResolveModelWithDefault(explicit, defaultModel)
}

// ResolveModelWithDefault is resolveModel with a caller-supplied fallback, for
// backends whose default model differs from the Claude CLI's. The pkg/llm HTTP
// API providers need a real model id (e.g. claude-opus-4-8), not the opus[1m]
// Claude Code alias defaultModel carries — they pass their own fallback while
// AGENTROUTER_MODEL/DECIDE_MODEL resolution (and its once-per-process notice)
// stays here, never duplicated elsewhere in pkg/llm (decide-model-env-var-override).
func ResolveModelWithDefault(explicit, fallback string) string {
	if explicit != "" {
		return explicit
	}
	if m, source := modelEnvOverride(); m != "" {
		overrideNotice.Do(func() {
			fmt.Fprintf(os.Stderr, "notice: using model %q from %s (default %s)\n", m, source, fallback)
		})
		return m
	}
	return fallback
}

// anthropicConfigEnv lists environment variables the claude CLI reads for API
// routing and authentication that must not leak from the caller (e.g. an AI
// agent using a custom ANTHROPIC_BASE_URL would route decide's LLM calls to
// the wrong destination).
//
// ANTHROPIC_MODEL is deliberately NOT in this set: every invocation passes an
// explicit --model flag (claude-cli-invocation-format), which the claude CLI
// honors over a parent-set ANTHROPIC_MODEL. This was verified empirically
// against the CLI (an explicit --model always wins over the env var), so the
// model variable cannot override decide's controlled selection and stripping
// it would only reverse claude-subprocess-env-isolation's deliberate carve-out.
var anthropicConfigEnv = []string{
	"ANTHROPIC_BASE_URL",
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
}

// ClaudeEnv returns a copy of os.Environ() with Anthropic API configuration
// variables stripped. Use it when spawning a claude CLI subprocess so the
// subprocess uses its own authentication and routing, not the caller's. Part
// of the raw claude escape hatch documented on the Opts type
// (claude-subprocess-env-isolation).
func ClaudeEnv() []string {
	env := os.Environ()
	return slices.DeleteFunc(env, func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		for _, strip := range anthropicConfigEnv {
			if key == strip {
				return true
			}
		}
		return false
	})
}

// Usage holds token-level metrics. Populated either from the top-level
// "usage" field or summed across "modelUsage" entries (which is more
// accurate for multi-turn and forked sessions).
//
// Exported (not just runResult/runJSON) because it is the type of
// CLIStats.Usage, and CLIStats is itself a public, still-exported type
// (claude-run-json-stats-api) — callers that reference CLIStats.Usage by
// name (e.g. struct literals in tests) need the type to be nameable.
type Usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (u Usage) TotalInputTokens() int {
	return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
}

// CLIStats holds session-level metrics from a --output-format json invocation.
// Fields are populated from the CLI's JSON envelope; zero values mean the
// CLI did not report that field.
type CLIStats struct {
	TotalCostUSD  float64 `json:"total_cost_usd"`
	DurationMS    int     `json:"duration_ms"`
	DurationAPIMS int     `json:"duration_api_ms"`
	NumTurns      int     `json:"num_turns"`
	Usage         Usage   `json:"usage"`
}

// modelUsageEntry mirrors the per-model breakdown in the CLI JSON.
type modelUsageEntry struct {
	InputTokens              int     `json:"inputTokens"`
	OutputTokens             int     `json:"outputTokens"`
	CacheReadInputTokens     int     `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int     `json:"cacheCreationInputTokens"`
	CostUSD                  float64 `json:"costUSD"`
}

// sumModelUsage sums token counts across all models in modelUsage,
// giving accurate totals that include Haiku preprocessing and all
// turns in forked sessions.
func sumModelUsage(models map[string]modelUsageEntry) Usage {
	var u Usage
	for _, m := range models {
		u.InputTokens += m.InputTokens
		u.OutputTokens += m.OutputTokens
		u.CacheReadInputTokens += m.CacheReadInputTokens
		u.CacheCreationInputTokens += m.CacheCreationInputTokens
	}
	return u
}

// runResult pairs the text output with optional session stats.
// Stats is non-nil only when the invocation used --output-format json.
// Unexported: it is the return type of runJSON, an internal batch-policy
// wrapper with no caller outside pkg/llm. Callers that need the public,
// documented shape use the raw Opts/Run/BuildArgs escape hatch instead
// (see the Opts doc comment).
type runResult struct {
	Text      string
	Stats     *CLIStats
	RawJSON   []byte
	SessionID string
}

// Opts configures a single Claude CLI invocation. Opts, Run, BuildArgs, and
// ClaudeEnv together are the package's low-level "raw claude" escape hatch:
// callers that need full control over the CLI invocation — building the
// exact argument list and process environment and managing the subprocess
// lifecycle themselves — use these directly instead of going through a
// Provider/Runner. internal/chat's interactive streaming chat is the
// reference caller (claude-invocation-module). This is a documented,
// committed part of the public surface, distinct from and lower-level than
// the Provider/Runner seam.
//
// Zero-value fields use defaults; callers set only what they need.
type Opts struct {
	// Ctx is the context for cancellation/timeout. Nil means no context.
	Ctx context.Context

	// Prompt is the text sent to Claude. Delivered via stdin by default.
	// If PromptViaArg is true, delivered via -p instead.
	Prompt string

	// PromptViaArg sends the prompt as a -p argument instead of stdin.
	// Required when using --resume or --fork-session (stdin is not read
	// by the CLI in session continuation mode).
	PromptViaArg bool

	// Print forces the --print flag. When false (default), --print is
	// auto-included for stdin-based non-streaming calls. Set to true
	// to force it on regardless of other flags.
	Print bool

	// OutputFormat controls --output-format. Valid values: "json", "stream-json".
	// Empty means no --output-format flag (plain text output with --print).
	OutputFormat string

	// SessionID resumes an existing Claude CLI session via --resume.
	SessionID string

	// ForkSession creates a throwaway fork of the session (--fork-session).
	// Only meaningful when SessionID is set.
	ForkSession bool

	// SystemPrompt is appended via --append-system-prompt. Used when
	// starting a new chat session.
	SystemPrompt string

	// Verbose adds --verbose to the invocation.
	Verbose bool

	// IncludePartialMessages adds --include-partial-messages for streaming.
	IncludePartialMessages bool

	// Model is the per-call model override. Empty means resolve via the
	// AGENTROUTER_MODEL env var, falling back to DECIDE_MODEL, falling back
	// to the package default (see ResolveModelWithDefault).
	Model string

	// Timeout is included in error messages when the context deadline is
	// exceeded. Not used to set the deadline itself — that's the caller's
	// responsibility via Ctx. Preserves the caller's original timeout
	// constant in error output (e.g. "claude timed out after 2m0s").
	Timeout string

	// IsolateSettings emits --setting-sources project,local, which tells the
	// claude CLI not to load ~/.claude/settings.json. Batch entry points
	// (Run and runJSON) force this to true so decide's programmatic LLM
	// calls are reproducible regardless of the operator's user-level Claude
	// Code configuration — most importantly, interactive-session hooks
	// (e.g. Stop hooks) that would otherwise inject feedback into the
	// subprocess and corrupt the LLM's response. BuildArgs callers
	// (streaming chat) leave this at zero so chat sessions continue to
	// honor user settings as users expect.
	IsolateSettings bool

	// DisableTools emits --tools "" to prevent the agent from using any
	// built-in tools. Used for batch agents that should only produce text
	// output (e.g. review batch agents).
	DisableTools bool

	// SystemPromptFile emits --system-prompt-file, which REPLACES the default
	// Claude Code system prompt with the file's contents (unlike SystemPrompt,
	// which appends via --append-system-prompt). Replacing strips the dynamic
	// preamble (cwd, git status, env, memory, CLAUDE.md) so the prompt prefix
	// is byte-stable across invocations — which lets fresh `claude -p` calls
	// reuse Anthropic's server-side prompt cache by content prefix. The file
	// form (vs --system-prompt) avoids OS command-line length limits for large
	// prefixes (e.g. a decision corpus). Used by pkg/llm's ClaudeCLI provider
	// for API parity and caching. Ignored when empty.
	SystemPromptFile string

	// StrictMCPConfig emits --strict-mcp-config, which (with no --mcp-config)
	// disables all MCP servers. Strips MCP tool context for reproducible,
	// API-parity invocations.
	StrictMCPConfig bool

	// DisableSlashCommands emits --disable-slash-commands, disabling skills.
	DisableSlashCommands bool

	// Cwd is the subprocess working directory; empty inherits the decide
	// process CWD. The claude CLI resolves the project- and local-tier
	// settings that IsolateSettings deliberately keeps enabled
	// (--setting-sources project,local) from its own CWD, so callers that
	// resolve a repository explicitly (the MCP per-call dir path) must pin
	// this to the target repo root.
	Cwd string
}

// Run executes a Claude CLI invocation and returns the trimmed text output.
// For --output-format json, it parses the {result, is_error} envelope.
// For plain text (--print), it returns stdout directly.
// Not suitable for streaming — use BuildArgs for stream-json mode.
//
// Run is the documented entry point of the raw claude escape hatch (see the
// Opts doc comment) — the low-level counterpart to constructing a Provider.
// It currently has no caller outside pkg/llm's own claudeCLI provider, but
// stays exported as the intended surface for callers that need blocking,
// non-streaming claude invocation without going through Provider.
//
// Batch invocation policy: Run forces IsolateSettings = true so user-level
// claude settings (including interactive-session hooks) are not loaded
// into the subprocess. See Opts.IsolateSettings.
func Run(opts Opts) (string, error) {
	result, err := runRawWithRetry(applyBatchPolicy(opts))
	if err != nil {
		return "", err
	}
	return result.Text, nil
}

// runJSON executes a Claude CLI invocation with --output-format json and
// returns both the text result and session stats. It forces OutputFormat
// to "json" and IsolateSettings = true regardless of what the caller set.
// Unexported: its only caller is claudeCLI.Complete in this package
// (claude-run-json-stats-api); external callers use the raw Run/BuildArgs
// escape hatch or a Provider instead.
func runJSON(opts Opts) (runResult, error) {
	opts.OutputFormat = "json"
	return runRawWithRetry(applyBatchPolicy(opts))
}

// applyBatchPolicy enforces invariants shared by all batch entry points
// (Run, runJSON): IsolateSettings is forced on so the subprocess does not
// inherit interactive-session hooks or other user-level config. Separated
// out so tests can verify the policy without invoking the claude CLI.
func applyBatchPolicy(opts Opts) Opts {
	opts.IsolateSettings = true
	opts.DisableTools = true
	return opts
}

func runRaw(opts Opts) (runResult, error) {
	args := buildArgs(opts)

	var cmd *exec.Cmd
	if opts.Ctx != nil {
		cmd = exec.CommandContext(opts.Ctx, "claude", args...)
	} else {
		cmd = exec.Command("claude", args...)
	}
	cmd.Env = ClaudeEnv()
	cmd.Dir = opts.Cwd
	cmd.WaitDelay = cliWaitDelay

	if opts.Prompt != "" && !opts.PromptViaArg {
		cmd.Stdin = strings.NewReader(opts.Prompt)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	// Start under the spawn gate (claude_resilience.go), then wait. The
	// combined error funnel keeps the pre-split semantics: a Start failure
	// and a non-zero exit surface through the same branches below.
	runErr := startClaudeGated(cmd)
	if runErr == nil {
		runErr = cmd.Wait()
	}
	if errors.Is(runErr, exec.ErrWaitDelay) {
		// claude exited successfully; only inherited pipe write ends (an
		// orphaned grandchild) stayed open past cliWaitDelay. Its output
		// is complete — success, so the error funnel below is untouched.
		runErr = nil
	}
	if runErr != nil {
		if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
			if opts.Timeout != "" {
				return runResult{}, fmt.Errorf("claude timed out after %s", opts.Timeout)
			}
			return runResult{}, fmt.Errorf("claude timed out")
		}
		return runResult{}, cliExitError(runErr, stdout.Bytes(), stderr.Bytes())
	}

	if opts.OutputFormat == "json" {
		r, err := parseJSONResult(stdout.Bytes())
		if err == nil {
			r.RawJSON = stdout.Bytes()
		}
		return r, err
	}

	return runResult{Text: strings.TrimSpace(stdout.String())}, nil
}

// errDetailMaxLen bounds the failure detail appended to a non-zero-exit
// error. Error tails need to identify the failure (a 429, "Prompt is too
// long"), not carry full payloads.
const errDetailMaxLen = 2000

// ErrNoOutput is wrapped into the error from a non-zero claude exit that
// produced neither stdout nor stderr. Without it the failure detail is empty
// and callers get a contentless "exit status N:" — a colon with nothing after
// it (issue #154, a sibling of #111's stdout-swallowing case). The message is
// deliberately caller-agnostic and honest about cause: an empty-output exit is
// usually a transient rate-limit or network blip, but it can also be a
// terminal credit/billing failure (issue #111), so it advises retry-then-check
// rather than asserting "transient" — an agent that assumed transient could
// loop forever against a permanent billing failure. Callers detect it with
// errors.Is(err, llm.ErrNoOutput) to attach context-specific guidance.
//
// ErrNoOutput is a committed, stable part of the package's public contract:
// its identity (for errors.Is) and its wrapping via Go multi-%w alongside the
// original exit error are guaranteed not to change across releases, even
// though the message text may be refined (claude-cli-error-surfacing).
var ErrNoOutput = errors.New("claude exited with no output; usually a transient rate-limit or network blip, but it can also be a credit/billing failure — retry, and check your Claude credits if it persists")

// cliExitError builds the error for a non-zero claude exit. When stdout and
// stderr both carry detail it appends that detail (cliErrorDetail). When both
// are empty the detail is contentless, so it wraps ErrNoOutput instead of
// surfacing a bare "exit status N:". Both the original exit error and
// ErrNoOutput are wrapped (Go multi-%w) so errors.Is matches either.
func cliExitError(runErr error, stdout, stderr []byte) error {
	detail := cliErrorDetail(stdout, stderr)
	if detail == "" {
		return fmt.Errorf("%w: %w", runErr, ErrNoOutput)
	}
	return fmt.Errorf("%w: %s", runErr, detail)
}

// cliErrorDetail assembles the human-readable failure detail for a non-zero
// claude CLI exit. The CLI reports API errors in STDOUT — as the JSON
// envelope's result field (is_error true) under --output-format json, or as
// plain text otherwise — with stderr often empty, so wrapping stderr alone
// produces the contentless "exit status 1:" that made credit exhaustion look
// like infrastructure failure (issue #111). Preference order: the parsed
// envelope's result text, else raw trimmed stdout; stderr is appended
// whenever non-empty. The result is length-bounded by errDetailMaxLen.
func cliErrorDetail(stdout, stderr []byte) string {
	detail := ""
	var resp struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(stdout, &resp); err == nil && strings.TrimSpace(resp.Result) != "" {
		detail = strings.TrimSpace(resp.Result)
	} else {
		detail = strings.TrimSpace(string(stdout))
	}
	if s := strings.TrimSpace(string(stderr)); s != "" {
		if detail != "" {
			detail += " | stderr: " + s
		} else {
			detail = s
		}
	}
	if len(detail) > errDetailMaxLen {
		detail = detail[:errDetailMaxLen] + "…"
	}
	return detail
}

// BuildArgs returns the CLI argument list for the given options without
// executing anything. Useful for callers that need to manage the process
// lifecycle themselves (e.g., streaming with StdoutPipe). Part of the raw
// claude escape hatch documented on the Opts type; internal/chat's
// interactive streaming chat is the reference caller.
func BuildArgs(opts Opts) []string {
	return buildArgs(opts)
}

func buildArgs(opts Opts) []string {
	var args []string

	// Input method
	if opts.PromptViaArg && opts.Prompt != "" {
		args = append(args, "-p", opts.Prompt)
	}

	// --print: forced on by caller, or auto-included for stdin-based non-streaming calls
	if opts.Print || (opts.OutputFormat != "stream-json" && !opts.PromptViaArg) {
		args = append(args, "--print")
	}

	// Output format
	if opts.OutputFormat != "" {
		args = append(args, "--output-format", opts.OutputFormat)
	}

	// Model
	args = append(args, "--model", resolveModel(opts.Model))

	// Session management
	if opts.SessionID != "" {
		args = append(args, "--resume", opts.SessionID)
	}
	if opts.ForkSession {
		args = append(args, "--fork-session")
	}

	// System prompt: SystemPromptFile (--system-prompt-file) replaces the
	// default; SystemPrompt (--append-system-prompt) appends to it.
	if opts.SystemPromptFile != "" {
		args = append(args, "--system-prompt-file", opts.SystemPromptFile)
	}
	if opts.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", opts.SystemPrompt)
	}

	// Streaming flags
	if opts.Verbose {
		args = append(args, "--verbose")
	}
	if opts.IncludePartialMessages {
		args = append(args, "--include-partial-messages")
	}

	// Subprocess isolation: skip user-level settings so batch LLM calls are
	// not subject to the operator's interactive Claude Code configuration.
	if opts.IsolateSettings {
		args = append(args, "--setting-sources", "project,local")
	}

	if opts.DisableTools {
		args = append(args, "--tools", "")
	}

	if opts.StrictMCPConfig {
		args = append(args, "--strict-mcp-config")
	}

	if opts.DisableSlashCommands {
		args = append(args, "--disable-slash-commands")
	}

	return args
}

// parseJSONResponse extracts the result text from Claude's json output format.
// Kept for backward compatibility with tests that call it directly.
func parseJSONResponse(data []byte) (string, error) {
	r, err := parseJSONResult(data)
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

// parseJSONResult extracts the result text and session stats from Claude's
// --output-format json envelope. Fields beyond result/is_error are
// best-effort: older CLI versions may omit them.
func parseJSONResult(data []byte) (runResult, error) {
	var resp struct {
		Result        string                     `json:"result"`
		IsError       bool                       `json:"is_error"`
		SessionID     string                     `json:"session_id"`
		TotalCostUSD  float64                    `json:"total_cost_usd"`
		DurationMS    int                        `json:"duration_ms"`
		DurationAPIMS int                        `json:"duration_api_ms"`
		NumTurns      int                        `json:"num_turns"`
		Usage         Usage                      `json:"usage"`
		ModelUsage    map[string]modelUsageEntry `json:"modelUsage"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return runResult{}, fmt.Errorf("parsing claude json output: %w", err)
	}
	if resp.IsError {
		return runResult{}, fmt.Errorf("claude returned error: %s", resp.Result)
	}
	usage := resp.Usage
	if len(resp.ModelUsage) > 0 {
		usage = sumModelUsage(resp.ModelUsage)
	}
	return runResult{
		Text:      strings.TrimSpace(resp.Result),
		SessionID: resp.SessionID,
		Stats: &CLIStats{
			TotalCostUSD:  resp.TotalCostUSD,
			DurationMS:    resp.DurationMS,
			DurationAPIMS: resp.DurationAPIMS,
			NumTurns:      resp.NumTurns,
			Usage:         usage,
		},
	}, nil
}
