package llm

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// kiroConfigEnv lists environment variables the kiro CLI reads for
// authentication, routing, and configuration that must not leak from the
// caller. Stripped as a set (claude-subprocess-env-isolation). Note the
// accepted limitation: kiro's subscription OAuth tokens live in a sqlite
// store next to the binary (data.sqlite3), so env stripping cannot detach
// auth — the subprocess always runs as the user's kiro login. The strip
// set guards routing/config overrides, not the credential itself.
var kiroConfigEnv = []string{
	"KIRO_API_KEY",
	"AMAZON_Q_SIGV4",
	"KIRO_APERTURE_URL",
	"KIRO_AUTH_PORTAL_URL",
	"KIRO_HOME",
	"KIRO_DATA_DIR",
	"KIRO_SESSION_ID",
}

// kiroEnv returns a copy of os.Environ() with kiro configuration variables
// stripped, so the subprocess uses its own stored authentication and routing.
func kiroEnv() []string {
	return stripEnv(kiroConfigEnv)
}

// kiro's tool gate is the --trust-* flag family. An empty --trust-tools=
// trusts NO tools (the documented "trust no tools" syntax — verified live on
// kiro-cli 2.11.0: it works and exits 0, though it prints a spurious stderr
// WARNING about a custom-tool prefix), making batch completions read-only:
// Complete/Stream answer from the prompt alone and must not edit files or
// run commands. Agent runs use --trust-all-tools; the backend-agnostic
// post-hoc git scope check is the load-bearing boundary (same posture as
// the agy adapter's --dangerously-skip-permissions).
const (
	kiroBatchTrust = "--trust-tools="
	kiroAgentTrust = "--trust-all-tools"
)

// kiroCLI implements Provider and Runner by shelling out to the AWS Kiro CLI
// (`kiro-cli chat --no-interactive`). kiro is a subscription-backed agent CLI
// (AWS Builder ID / IAM Identity Center / social login) whose headless output
// is plain text in 2.11.0 — no JSON chat format, no per-tool event stream, no
// turn cap — so like the agy adapter this is a degraded single-shot Runner,
// not a structured one like opencode.
//
// Output shape (verified live on 2.11.0, piped stdout): the response is
// ANSI-decorated even when piped — a colored "> " response marker precedes
// each assistant text segment, and SGR/cursor sequences wrap tool narration.
// NO_COLOR=1 does NOT remove the escapes (they merely degrade to parameterless
// SGR), so cleanKiroOutput strips ANSI itself rather than relying on env
// vars. The "Credits: … Time: …" usage footer was observed on stderr, not
// stdout; a tolerant last-line strip is kept as version-drift protection.
//
// kiro-cli exposes no sampling-control flag; Request.Temperature is ignored
// and every call samples at the vendor default.
type kiroCLI struct {
	model string
}

var (
	_ Provider = (*kiroCLI)(nil)
	_ Runner   = (*kiroCLI)(nil)
)

// NewKiroCLI returns a Kiro CLI provider. model may be empty; the caller
// resolves any override (e.g. DECIDE_MODEL) and passes it in explicitly —
// pkg/llm reads no environment variables. When empty, --model is omitted and
// kiro uses its own configured default. Model ids are kiro's own catalog
// names (e.g. "deepseek-3.2", "claude-haiku-4.5" — see `kiro-cli chat
// --list-models`).
func NewKiroCLI(model string) Provider {
	return &kiroCLI{model: model}
}

// resolveModel applies explicit-per-call-beats-constructor precedence: the
// caller's per-Run override (explicit) wins, else this provider's
// constructor model.
func (k *kiroCLI) resolveModel(explicit string) string {
	if explicit != "" {
		return explicit
	}
	return k.model
}

// buildArgs assembles the `kiro-cli chat` argument list. The prompt is never
// an argument — it is always delivered on stdin (verified live: a piped
// prompt with no positional INPUT arg gets a normal reply), keeping argv
// flag-only and clear of the ~32KB Windows argv limit. trust is one of the
// kiroBatchTrust/kiroAgentTrust postures.
func (k *kiroCLI) buildArgs(trust, model string) []string {
	args := []string{"chat", "--no-interactive", trust}
	if m := k.resolveModel(model); m != "" {
		args = append(args, "--model", m)
	}
	return args
}

func (k *kiroCLI) Complete(ctx context.Context, req Request) (Response, error) {
	if len(req.Messages) == 0 {
		return Response{}, fmt.Errorf("kiro cli: request has no messages")
	}
	// The empty-success check runs post-cleanKiroOutput: kiro's all-ANSI
	// output is raw-non-empty but cleans to empty, so the clean transform must
	// be inside the retry loop for the guard to see the real content.
	out, err := runSingleShot("kiro cli", ctx, batchRetry(transientCLISignatures).withClean(cleanKiroOutput), func() *exec.Cmd {
		cmd := exec.CommandContext(ctx, "kiro-cli", k.buildArgs(kiroBatchTrust, "")...)
		cmd.Env = kiroEnv()
		cmd.Dir = req.Cwd
		cmd.Stdin = strings.NewReader(flattenRequest(req))
		return cmd
	})
	if err != nil {
		return Response{}, err
	}
	return Response{Text: out}, nil
}

// Stream is pseudo-streaming: kiro has no incremental output format, so the
// stdout lines are yielded as chunks. Chunks may carry the raw ANSI
// decoration (startLineStream has no transform seam); Complete is the
// primary batch path and returns cleaned text.
func (k *kiroCLI) Stream(ctx context.Context, req Request) (Stream, error) {
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("kiro cli: request has no messages")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(streamCtx, "kiro-cli", k.buildArgs(kiroBatchTrust, "")...)
	cmd.Env = kiroEnv()
	cmd.Dir = req.Cwd
	cmd.Stdin = strings.NewReader(flattenRequest(req))
	return startLineStream("kiro cli", cmd, cancel)
}

// Run implements Runner by shelling out to kiro-cli chat --no-interactive
// --trust-all-tools.
//
// Limitations (documented per the adapter contract):
//   - Tool-call observability: kiro's headless output is plain-text
//     narration, not structured events; ToolCalls is always empty. Post-hoc
//     git-porcelain scope check still holds.
//   - Cost/turn tracking: the credits footer goes to stderr and is not a
//     machine envelope; Stats is always nil and TurnsHit is always false.
//     The MaxCostUSD guardrail (soft, post-hoc) cannot fire.
//   - MaxTurns: kiro has no turn-cap flag; the turn cap is not enforced.
//   - Session ID: kiro persists sessions (JSONL under ~/.kiro/sessions/)
//     but --no-interactive prints no session id; SessionID is empty.
//     Parsing the session transcript is a future structured upgrade.
//   - AllowedTools: not mapped; the trust-flag posture is the tool gate.
//   - Settings isolation: kiro has no --setting-sources equivalent; kiroEnv
//     strips known routing/config env vars as a set, but user-level kiro
//     config (and the sqlite auth store next to the binary) is not isolated.
//   - System prompt: kiro has no --append-system-prompt analogue;
//     SystemPrompt is prepended to UserPrompt as plain text.
//
// Cwd: kiro scopes its workspace to the process working directory — verified
// live with a file-write probe: the agent created its file exactly in
// cmd.Dir. No directory flag needed (unlike opencode's --dir).
func (k *kiroCLI) Run(opts AgentOpts) (*AgentResult, error) {
	args := k.buildArgs(kiroAgentTrust, opts.Model)

	// Agentic Run: single attempt, never replayed (runOnce). The empty check
	// runs post-cleanKiroOutput, same as the batch path.
	out, err := runSingleShot("kiro agent", opts.Ctx, runOnce.withClean(cleanKiroOutput), func() *exec.Cmd {
		var cmd *exec.Cmd
		if opts.Ctx != nil {
			cmd = exec.CommandContext(opts.Ctx, "kiro-cli", args...)
		} else {
			cmd = exec.Command("kiro-cli", args...)
		}
		cmd.Env = kiroEnv()
		if opts.Cwd != "" {
			cmd.Dir = opts.Cwd
		}
		cmd.Stdin = strings.NewReader(combinePrompts(opts.SystemPrompt, opts.UserPrompt))
		return cmd
	})
	if err != nil {
		return nil, err
	}
	return &AgentResult{FinalMessage: out}, nil
}

// kiroANSIRe matches ANSI CSI escape sequences (colors, cursor visibility,
// erase, column moves — every sequence observed in live 2.11.0 output is
// CSI-shaped).
var kiroANSIRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// kiroFooterRe tolerantly matches the usage footer line ("▸ Credits: 0.07 •
// Time: 6s"). Applied to the last line only, so a reply that merely mentions
// credits mid-text is never truncated.
var kiroFooterRe = regexp.MustCompile(`Credits:.*Time:`)

// cleanKiroOutput turns raw kiro stdout into the response text: ANSI
// sequences stripped, a trailing credits footer dropped when present (drift
// tolerance — observed on stderr in 2.11.0), and the leading "> " response
// marker removed. Agent-run narration (tool lines, later "> " markers) is
// kept verbatim: this is the degraded FinalMessage, the whole transcript.
func cleanKiroOutput(raw string) string {
	s := strings.TrimSpace(kiroANSIRe.ReplaceAllString(raw, ""))
	rest, last := "", s
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		rest, last = s[:i], s[i+1:]
	}
	if kiroFooterRe.MatchString(last) {
		s = strings.TrimSpace(rest)
	}
	return strings.TrimSpace(strings.TrimPrefix(s, "> "))
}
