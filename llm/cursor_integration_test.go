//go:build integration

package llm_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golbi-ai/agentrouter/llm"
)

// TestIntegrationCursor exercises the cursor adapter end-to-end against the
// local cursor-agent subscription login, covering the read-only batch
// Complete path and the agentic Run path including a real file edit.
// Preconditions: cursor-agent on PATH and an authenticated login (checked
// read-only via `cursor-agent status --format json`). The account's default
// model is used; override with DECIDE_MODEL.
func TestIntegrationCursor(t *testing.T) {
	if _, err := exec.LookPath("cursor-agent"); err != nil {
		t.Skip("cursor-agent binary not in PATH")
	}
	out, err := exec.Command("cursor-agent", "status", "--format", "json").Output()
	if err != nil {
		t.Skipf("cursor-agent status failed: %v", err)
	}
	var status struct {
		IsAuthenticated bool `json:"isAuthenticated"`
	}
	if err := json.Unmarshal(out, &status); err != nil || !status.IsAuthenticated {
		t.Skip("cursor-agent is not authenticated")
	}

	p := llm.NewCursorCLI("")
	assertCompletes(t, p)

	r, ok := p.(llm.Runner)
	if !ok {
		t.Fatal("cursor provider does not implement llm.Runner")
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
		t.Error("Run returned no Stats (cursor reports durations + token usage)")
	} else {
		if res.Stats.DurationMS == 0 {
			t.Errorf("Stats.DurationMS = 0, want the result event's duration: %+v", res.Stats)
		}
		if res.Stats.Usage.OutputTokens == 0 {
			t.Errorf("Stats.Usage looks empty: %+v", res.Stats.Usage)
		}
	}
	if len(res.ToolCalls) == 0 {
		t.Error("Run reported no ToolCalls despite a file write")
	}
	t.Logf("Run ok: final=%q tools=%d stats=%+v", res.FinalMessage, len(res.ToolCalls), res.Stats)
}
