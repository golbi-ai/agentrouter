package llm

import (
	"context"
	"fmt"
	"os/exec"
)

// agyConfigEnv lists environment variables the agy CLI reads for API
// authentication that must not leak from the caller.
var agyConfigEnv = []string{
	"GEMINI_API_KEY",
	"GOOGLE_API_KEY",
	"GOOGLE_CLOUD_PROJECT",
	"GOOGLE_APPLICATION_CREDENTIALS",
}

// agyEnv returns a copy of os.Environ() with agy configuration variables
// stripped, so the subprocess uses its own authentication.
func agyEnv() []string {
	return stripEnv(agyConfigEnv)
}

// agyCLI implements Provider by shelling out to the agy CLI. It is the
// Antigravity agent-CLI adapter — a peer to the Claude CLI provider behind
// the C4 Runner seam. The agy CLI is new (replacing the deprecated Gemini
// CLI as of 2026-06-18) and has a narrower headless surface than the Claude
// CLI: --print takes a prompt argument and returns plain-text output, with
// no structured output format, no per-tool event stream, and no turn cap.
//
// Runner support is degraded single-turn: the agent prompt is delivered in
// one shot via --print, and the output becomes the FinalMessage. Tool-call
// observability (ToolCalls), cost/turn stats (CLIStats), and turn-cap
// enforcement (TurnsHit) are not available. A caller that needs to know what
// the agent changed must verify the working tree independently of the
// Runner (e.g. a post-hoc git-porcelain scope check).
//
// Provider usage (Complete / Stream) follows the same single-shot pattern:
// the full request text is passed as the --print argument.
//
// agy exposes no sampling-control flag; Request.Temperature is ignored and
// every call samples at the vendor default.
type agyCLI struct {
	model string
}

var (
	_ Provider = (*agyCLI)(nil)
	_ Runner   = (*agyCLI)(nil)
)

// NewAgyCLI returns an Antigravity CLI provider. model may be empty; the
// caller resolves any override and passes it in explicitly — this package
// reads no environment variables. When empty, --model is omitted and agy
// uses its own configured default.
//
// Note: unlike the other agent-CLI adapters (codex, cursor, kiro, opencode,
// pi), agy's Run() has no per-call model override — it always uses this
// constructor's model, so a caller resolving a per-run model must do so
// before construction.
func NewAgyCLI(model string) Provider {
	return &agyCLI{model: model}
}

func (a *agyCLI) buildArgs(prompt string) []string {
	args := []string{
		"--print", prompt,
		"--dangerously-skip-permissions",
	}
	if a.model != "" {
		args = append(args, "--model", a.model)
	}
	return args
}

func (a *agyCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("agy cli: request has no messages")
	}
	out, err := runSingleShot("agy cli", ctx, batchRetry(transientCLISignatures), func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "agy", a.buildArgs(flattenRequest(req))...)
		cmd.Env = agyEnv()
		cmd.Dir = req.Cwd
		return cmd
	})
	if err != nil {
		return Response{}, err
	}
	return Response{Text: out}, nil
}

func (a *agyCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("agy cli: request has no messages")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "agy", a.buildArgs(flattenRequest(req))...)
	cmd.Env = agyEnv()
	cmd.Dir = req.Cwd
	return startLineStream("agy cli", cmd, cancel)
}

// Run implements Runner by shelling out to agy --print.
//
// Limitations (documented per the adapter contract):
//   - Tool-call observability: agy --print does not emit structured tool
//     events; ToolCalls is always empty. Post-hoc git-porcelain scope check
//     still holds.
//   - Cost/turn tracking: agy --print returns plain text with no stats
//     envelope; Stats is always nil and TurnsHit is always false. The
//     MaxCostUSD guardrail (soft, post-hoc) cannot fire.
//   - MaxTurns: agy has no --max-turns flag; the turn cap is not enforced.
//   - Session ID: agy --print has no session concept; SessionID is empty.
//   - Settings isolation: agy has no --setting-sources equivalent; the
//     agyEnv function strips known auth env vars but user-level agy config
//     files are not isolated.
//   - System prompt: agy --print has no --append-system-prompt flag;
//     SystemPrompt is prepended to UserPrompt as plain text.
func (a *agyCLI) Run(opts AgentOpts) (*AgentResult, error) {
	args := a.buildArgs(combinePrompts(opts.SystemPrompt, opts.UserPrompt))
	if opts.Cwd != "" {
		args = append(args, "--add-dir", opts.Cwd)
	}

	// Agentic Run: single attempt, never replayed (runOnce) — replaying an
	// agent run that may already have mutated the workspace is unsafe.
	out, err := runSingleShot("agy agent", opts.Ctx, runOnce, func() *exec.Cmd {
		var cmd *exec.Cmd
		if opts.Ctx != nil {
			cmd = exec.CommandContext(opts.Ctx, "agy", args...)
		} else {
			cmd = exec.Command("agy", args...)
		}
		cmd.Env = agyEnv()
		if opts.Cwd != "" {
			cmd.Dir = opts.Cwd
		}
		return cmd
	})
	if err != nil {
		return nil, err
	}
	return &AgentResult{FinalMessage: out}, nil
}
