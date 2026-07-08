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

// TestIntegrationCodex exercises the codex adapter end-to-end against the
// user's own codex login, covering the batch Complete path and the agentic
// Run path including a real file edit. Preconditions: codex on PATH and a
// logged-in codex (`codex login status` exits 0). The agent run git-inits
// its temp dir because agent runs keep codex's trusted-directory check
// (propagate always runs at a git root).
func TestIntegrationCodex(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex binary not in PATH")
	}
	if err := exec.Command("codex", "login", "status").Run(); err != nil {
		t.Skip("codex not logged in (codex login status failed)")
	}

	p := llm.NewCodexCLI("")
	assertCompletes(t, p)

	r, ok := p.(llm.Runner)
	if !ok {
		t.Fatal("codex provider does not implement llm.Runner")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v (%s)", dir, err, out)
	}
	res, err := r.Run(llm.AgentOpts{
		Ctx:             testCtx(t),
		Cwd:             dir,
		SystemPrompt:    "You are a precise coding agent. Do exactly what is asked, nothing more.",
		UserPrompt:      "Create a file named marker.txt in the current directory containing exactly the word: flamingo. Then reply with only: done",
		SkipPermissions: true,
		ProgressWriter:  os.Stderr,
	})
	skipIfRateLimited(t, err)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	b, readErr := os.ReadFile(filepath.Join(dir, "marker.txt"))
	if readErr != nil {
		t.Fatalf("agent did not create marker.txt (FinalMessage=%q): %v", res.FinalMessage, readErr)
	}
	if !strings.Contains(strings.ToLower(string(b)), "flamingo") {
		t.Errorf("marker.txt = %q, want flamingo", string(b))
	}
	if res.SessionID == "" {
		t.Error("Run returned no SessionID")
	}
	if res.Stats == nil {
		t.Error("Run returned no Stats (codex reports per-turn token usage)")
	} else if res.Stats.NumTurns == 0 || res.Stats.Usage.InputTokens == 0 {
		t.Errorf("Stats look empty: %+v", res.Stats)
	}
	if len(res.ToolCalls) == 0 {
		t.Error("Run reported no ToolCalls despite a file write")
	}
	t.Logf("Run ok: final=%q tools=%d stats=%+v", res.FinalMessage, len(res.ToolCalls), res.Stats)
}
