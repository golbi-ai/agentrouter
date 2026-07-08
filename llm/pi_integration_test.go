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

// TestIntegrationPi exercises the pi adapter end-to-end against the user's
// own pi auth store (~/.pi/agent/auth.json — pi is BYO-key, no bridge),
// covering the batch Complete path and the agentic Run path including a real
// file edit. Preconditions: pi on PATH and a non-empty auth.json.
// Deepseek v4 flash via OpenRouter is the default model (cheap, not free);
// override with DECIDE_PI_MODEL.
func TestIntegrationPi(t *testing.T) {
	if _, err := exec.LookPath("pi"); err != nil {
		t.Skip("pi binary not in PATH")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "auth.json")); err != nil || len(strings.TrimSpace(string(b))) <= len("{}") {
		t.Skip("~/.pi/agent/auth.json missing or empty (pi authenticates from its own key store)")
	}
	model := os.Getenv("DECIDE_PI_MODEL")
	if model == "" {
		model = "openrouter/deepseek/deepseek-v4-flash"
	}
	p := llm.NewPiCLI(model)
	assertCompletes(t, p)

	r, ok := p.(llm.Runner)
	if !ok {
		t.Fatal("pi provider does not implement llm.Runner")
	}
	dir := t.TempDir()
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
		t.Error("Run returned no Stats (pi reports per-message tokens/cost)")
	} else if res.Stats.NumTurns == 0 || res.Stats.TotalCostUSD == 0 {
		t.Errorf("Stats look empty: %+v", res.Stats)
	}
	if len(res.ToolCalls) == 0 {
		t.Error("Run reported no ToolCalls despite a file write")
	}
	t.Logf("Run ok: final=%q tools=%d stats=%+v", res.FinalMessage, len(res.ToolCalls), res.Stats)
}
