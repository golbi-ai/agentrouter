package llm

import (
	"strings"
	"testing"
)

func TestNewKiroCLI(t *testing.T) {
	if NewKiroCLI("") == nil {
		t.Fatal("NewKiroCLI() returned nil")
	}
	if NewKiroCLI("deepseek-3.2") == nil {
		t.Fatal("NewKiroCLI(model) returned nil")
	}
}

func TestKiroBuildArgs(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	k := &kiroCLI{model: "deepseek-3.2"}
	joined := strings.Join(k.buildArgs(kiroBatchTrust, ""), " ")
	for _, want := range []string{
		"chat",
		"--no-interactive",
		"--trust-tools=",
		"--model deepseek-3.2",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("kiro buildArgs missing %q in: %s", want, joined)
		}
	}

	// The prompt must never appear in argv (stdin-only delivery).
	if strings.Contains(joined, "pong") {
		t.Errorf("prompt leaked into argv: %s", joined)
	}

	// The agent posture trusts all tools and drops the batch deny-all.
	joinedAgent := strings.Join(k.buildArgs(kiroAgentTrust, ""), " ")
	if !strings.Contains(joinedAgent, "--trust-all-tools") {
		t.Errorf("agent posture missing --trust-all-tools: %s", joinedAgent)
	}
	if strings.Contains(joinedAgent, "--trust-tools=") {
		t.Errorf("agent posture must not carry the batch deny-all: %s", joinedAgent)
	}

	// No --model when nothing resolves; kiro's own default applies.
	k2 := &kiroCLI{}
	joined2 := strings.Join(k2.buildArgs(kiroBatchTrust, ""), " ")
	if strings.Contains(joined2, "--model") {
		t.Errorf("--model unexpectedly present when no model set: %s", joined2)
	}

	// Explicit (AgentOpts) model beats the constructor model.
	joined3 := strings.Join(k.buildArgs(kiroAgentTrust, "claude-haiku-4.5"), " ")
	if !strings.Contains(joined3, "--model claude-haiku-4.5") {
		t.Errorf("explicit model not honored: %s", joined3)
	}
}

func TestKiroBuildArgs_EnvModelOverride(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "minimax-m2.5")
	k := &kiroCLI{}
	joined := strings.Join(k.buildArgs(kiroBatchTrust, ""), " ")
	if !strings.Contains(joined, "--model minimax-m2.5") {
		t.Errorf("env-var model not applied: %s", joined)
	}

	k.model = "explicit-model"
	joined = strings.Join(k.buildArgs(kiroBatchTrust, ""), " ")
	if !strings.Contains(joined, "--model explicit-model") {
		t.Errorf("constructor model should beat env var: %s", joined)
	}
}

// TestKiroBuildArgs_AgentRouterModelOverride pins that AGENTROUTER_MODEL
// wins over DECIDE_MODEL when both are set (#261 Phase 0 env-var
// neutralization).
func TestKiroBuildArgs_AgentRouterModelOverride(t *testing.T) {
	t.Setenv(EnvModel, "minimax-m2.5")
	t.Setenv(EnvModelAgentRouter, "claude-haiku-4.5")
	k := &kiroCLI{}
	joined := strings.Join(k.buildArgs(kiroBatchTrust, ""), " ")
	if !strings.Contains(joined, "--model claude-haiku-4.5") {
		t.Errorf("AGENTROUTER_MODEL not applied: %s", joined)
	}
	if strings.Contains(joined, "minimax-m2.5") {
		t.Errorf("DECIDE_MODEL should not win when AGENTROUTER_MODEL is set: %s", joined)
	}
}

func TestKiroEnv_StripsKnownVars(t *testing.T) {
	t.Setenv("KIRO_API_KEY", "secret")
	t.Setenv("AMAZON_Q_SIGV4", "1")
	t.Setenv("KIRO_HOME", "elsewhere")
	t.Setenv("DECIDE_PROVIDER", "kiro")
	env := kiroEnv()
	for _, kv := range env {
		for _, stripped := range []string{"KIRO_API_KEY=", "AMAZON_Q_SIGV4=", "KIRO_HOME="} {
			if strings.HasPrefix(kv, stripped) {
				t.Errorf("kiroEnv leaked %q", kv)
			}
		}
	}
	if !contains(env, "DECIDE_PROVIDER=kiro") {
		t.Error("kiroEnv stripped unrelated var DECIDE_PROVIDER")
	}
}

// Real kiro-cli 2.11.0 stdout captured live (deepseek-3.2, piped): a
// text-only completion. The "> " response marker is ANSI-colored even when
// piped; the credits footer went to stderr, not stdout.
const kiroPongStdout = "\x1b[38;5;141m> \x1b[0mpong"

// The same shape captured under NO_COLOR=1: the escapes remain, only the
// color parameters empty out — why cleanKiroOutput strips ANSI itself
// instead of trusting an env var.
const kiroNoColorStdout = "\x1b[m> \x1b[0mmarmot"

// Real kiro-cli 2.11.0 stdout of an agentic file-write run
// (--trust-all-tools, deepseek-3.2): tool narration with a diff preview,
// cursor/erase sequences, a leaked model token ("<｜DSML｜function_calls"),
// and the final "> done" segment. Paths shortened from the live capture;
// every escape sequence is byte-exact.
const kiroAgentTranscript = "\x1b[38;5;141m> \x1b[0m\x1b[0m\x1b[0m\n" +
	"\x1b[0m\x1b[0m\n" +
	"<｜DSML｜function_calls\x1b[0m\x1b[0m\n" +
	"I'll create the following file: \x1b[38;5;141mC:\\scratch\\agent-cwd-test\\marker.txt\x1b[0m\x1b[38;5;244m (using tool: write)\x1b[0m\n" +
	"\n" +
	"\x1b[49m\x1b[38;5;10m+    1\x1b[0m:\x1b[38;5;10m\x1b[49m flamingo\n" +
	"\x1b[0m\x1b[K\n" +
	"Creating: \x1b[38;5;141mC:\\scratch\\agent-cwd-test\\marker.txt\x1b[0m\n" +
	"\x1b[38;5;244m - Completed in 0.5s\x1b[0m\n" +
	"\n" +
	"\x1b[38;5;141m> \x1b[0mdone"

func TestCleanKiroOutput_TextOnly(t *testing.T) {
	if got := cleanKiroOutput(kiroPongStdout); got != "pong" {
		t.Errorf("cleanKiroOutput = %q, want pong", got)
	}
	if got := cleanKiroOutput(kiroNoColorStdout); got != "marmot" {
		t.Errorf("cleanKiroOutput (NO_COLOR shape) = %q, want marmot", got)
	}
}

func TestCleanKiroOutput_AgentTranscript(t *testing.T) {
	got := cleanKiroOutput(kiroAgentTranscript)
	if strings.Contains(got, "\x1b") {
		t.Errorf("ANSI escapes survived cleaning: %q", got)
	}
	if strings.HasPrefix(got, ">") {
		t.Errorf("leading response marker not stripped: %q", got)
	}
	// The degraded FinalMessage keeps the whole narration transcript.
	for _, want := range []string{"(using tool: write)", "flamingo"} {
		if !strings.Contains(got, want) {
			t.Errorf("cleaned transcript missing %q: %q", want, got)
		}
	}
	if !strings.HasSuffix(got, "done") {
		t.Errorf("cleaned transcript should end with the final segment: %q", got)
	}
}

// TestCleanKiroOutput_FooterStripped pins the footer tolerance: the usage
// footer text (observed on stderr in 2.11.0, pinned verbatim) is dropped if
// a future version moves it to stdout — but only as the last line.
func TestCleanKiroOutput_FooterStripped(t *testing.T) {
	in := kiroPongStdout + "\n\n\x1b[38;5;8m\n ▸ Credits: 0.07 • Time: 6s\n\x1b[0m"
	if got := cleanKiroOutput(in); got != "pong" {
		t.Errorf("trailing footer not stripped: %q", got)
	}

	// Footer-like text mid-reply is never truncated.
	mid := "Credits: 3 and Time: 4 are fields\nreal answer"
	if got := cleanKiroOutput(mid); got != mid {
		t.Errorf("mid-text footer mention mangled: %q", got)
	}

	// No footer, no change.
	if got := cleanKiroOutput("plain reply"); got != "plain reply" {
		t.Errorf("plain reply mangled: %q", got)
	}
}
