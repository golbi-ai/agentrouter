//go:build integration

package llm_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golbi-ai/agentrouter/llm"
)

// TestIntegrationKiro exercises the kiro adapter end-to-end against the real
// kiro-cli: the batch Complete path (read-only --trust-tools= posture) and
// the agentic Run path including a real file write in a temp dir.
// Preconditions: kiro-cli on PATH and logged in (whoami succeeds). Kiro
// bills by credits; deepseek-3.2 keeps the two live calls cheap.
func TestIntegrationKiro(t *testing.T) {
	if _, err := exec.LookPath("kiro-cli"); err != nil {
		t.Skip("kiro-cli binary not in PATH")
	}
	if err := exec.Command("kiro-cli", "whoami", "-f", "json").Run(); err != nil {
		t.Skip("kiro-cli not logged in (whoami failed)")
	}

	p := llm.NewKiroCLI("deepseek-3.2")
	assertCompletes(t, p)

	r, ok := p.(llm.Runner)
	if !ok {
		t.Fatal("kiro provider does not implement llm.Runner")
	}
	dir := t.TempDir()
	res, err := r.Run(llm.AgentOpts{
		Ctx:             testCtx(t),
		Cwd:             dir,
		SystemPrompt:    "You are a precise coding agent. Do exactly what is asked, nothing more.",
		UserPrompt:      "Create a file named marker.txt in the current directory containing exactly the word: flamingo. Then reply with only: done",
		SkipPermissions: true,
	})
	skipIfRateLimited(t, err)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	b, readErr := os.ReadFile(filepath.Join(dir, "marker.txt"))
	if readErr != nil {
		t.Fatalf("agent did not create marker.txt in Cwd (FinalMessage=%q): %v", res.FinalMessage, readErr)
	}
	if !strings.Contains(strings.ToLower(string(b)), "flamingo") {
		t.Errorf("marker.txt = %q, want flamingo", string(b))
	}
	if res.FinalMessage == "" {
		t.Error("Run returned an empty FinalMessage")
	}
	if strings.Contains(res.FinalMessage, "\x1b") {
		t.Errorf("FinalMessage still carries ANSI escapes: %q", res.FinalMessage)
	}
	// Pin the degraded single-shot contract: kiro's headless output is plain
	// text, so there is nothing structured to report.
	if res.Stats != nil || len(res.ToolCalls) != 0 || res.SessionID != "" || res.TurnsHit {
		t.Errorf("degraded contract violated: stats=%+v tools=%d session=%q turnsHit=%v",
			res.Stats, len(res.ToolCalls), res.SessionID, res.TurnsHit)
	}
	t.Logf("Run ok: final=%q", res.FinalMessage)
}
