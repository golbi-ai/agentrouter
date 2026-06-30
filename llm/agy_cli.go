package llm

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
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
	env := os.Environ()
	return slices.DeleteFunc(env, func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		for _, strip := range agyConfigEnv {
			if key == strip {
				return true
			}
		}
		return false
	})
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
// enforcement (TurnsHit) are not available. The post-hoc git-porcelain
// scope check still holds — propagate verifies working-tree changes
// independently of the Runner.
//
// Provider usage (Complete / Stream) follows the same single-shot pattern:
// the full request text is passed as the --print argument.
type agyCLI struct {
	model string
}

var (
	_ Provider = (*agyCLI)(nil)
	_ Runner   = (*agyCLI)(nil)
)

// NewAgyCLI returns an Antigravity CLI provider. model may be empty to defer
// to the DECIDE_MODEL env var; if both are empty, --model is omitted and agy
// uses its own configured default.
func NewAgyCLI(model string) Provider {
	return &agyCLI{model: model}
}

func (a *agyCLI) resolveModel() string {
	if a.model != "" {
		return a.model
	}
	return os.Getenv(EnvModel)
}

// agyPrompt merges a Request into a single prompt string for --print.
func agyPrompt(req Request) string {
	var b strings.Builder
	if req.System != "" {
		b.WriteString(req.System)
		b.WriteString("\n\n")
	}
	for i, m := range req.Messages {
		if i > 0 {
			b.WriteString("\n\n")
		}
		switch m.Role {
		case RoleAssistant:
			b.WriteString("Assistant: ")
		case RoleUser:
			b.WriteString("User: ")
		}
		b.WriteString(m.Content)
	}
	return b.String()
}

func (a *agyCLI) buildArgs(prompt string) []string {
	args := []string{
		"--print", prompt,
		"--dangerously-skip-permissions",
	}
	if m := a.resolveModel(); m != "" {
		args = append(args, "--model", m)
	}
	return args
}

func (a *agyCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("agy cli: request has no messages")
	}
	prompt := agyPrompt(req)
	args := a.buildArgs(prompt)

	cmd := exec.CommandContext(ctx, "agy", args...)
	cmd.Env = agyEnv()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return Response{}, fmt.Errorf("agy cli: timed out")
		}
		return Response{}, fmt.Errorf("agy cli: %w (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}

	return Response{Text: strings.TrimSpace(stdout.String())}, nil
}

func (a *agyCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("agy cli: request has no messages")
	}
	prompt := agyPrompt(req)
	args := a.buildArgs(prompt)

	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "agy", args...)
	cmd.Env = agyEnv()

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("agy cli: stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("agy cli: start: %w", err)
	}

	s := newChanStream(64, func() { cancel(); _ = cmd.Process.Kill() })
	go func() {
		defer func() { _ = cmd.Wait() }()
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			s.push(scanner.Text() + "\n")
		}
		if err := scanner.Err(); err != nil {
			s.finish(Response{}, fmt.Errorf("agy cli: read stream: %w", err))
			return
		}
		s.finish(Response{}, nil)
	}()
	return s, nil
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
	var b strings.Builder
	if opts.SystemPrompt != "" {
		b.WriteString(opts.SystemPrompt)
		b.WriteString("\n\n")
	}
	b.WriteString(opts.UserPrompt)
	prompt := b.String()

	args := []string{
		"--print", prompt,
		"--dangerously-skip-permissions",
	}
	if m := a.resolveModel(); m != "" {
		args = append(args, "--model", m)
	}
	if opts.Cwd != "" {
		args = append(args, "--add-dir", opts.Cwd)
	}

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

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("agy cli: stdout pipe: %w", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("agy cli: start: %w", err)
	}

	out, readErr := io.ReadAll(stdout)
	waitErr := cmd.Wait()

	if readErr != nil {
		return nil, fmt.Errorf("agy cli: read stdout: %w", readErr)
	}
	if waitErr != nil {
		if opts.Ctx != nil && opts.Ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("agy agent timed out")
		}
		return nil, fmt.Errorf("agy agent: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr.String()))
	}

	return &AgentResult{
		FinalMessage: strings.TrimSpace(string(out)),
	}, nil
}
