package llm

import (
	"strings"
	"testing"
)

func TestBuildAgentArgs(t *testing.T) {
	args := buildAgentArgs(AgentOpts{
		Model:           "opus",
		MaxTurns:        50,
		AllowedTools:    []string{"Read", "Edit", "Bash(go test:*)"},
		SystemPrompt:    "you are a tester",
		SkipPermissions: true,
	})
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--print",
		"--output-format stream-json",
		"--verbose",
		"--model opus",
		"--max-turns 50",
		"--allowedTools Read Edit Bash(go test:*)",
		"--append-system-prompt you are a tester",
		"--permission-mode dontAsk",
		"--setting-sources project,local",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("buildAgentArgs missing %q in: %s", want, joined)
		}
	}
}

// TestBuildAgentArgs_DefaultModel pins that an empty AgentOpts.Model falls
// back to the package default. pkg/llm reads no environment variables for
// this — a caller-side override (e.g. decide's DECIDE_MODEL) is resolved by
// the caller and passed in via AgentOpts.Model or the Runner's constructor
// model (see claudeCLI.Run).
func TestBuildAgentArgs_DefaultModel(t *testing.T) {
	args := buildAgentArgs(AgentOpts{})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--model "+defaultModel) {
		t.Errorf("default model not applied; got: %s", joined)
	}
}

// TestClaudeCLIResolveAgentModel pins claudeCLI.resolveAgentModel's
// explicit-beats-constructor precedence: opts.Model wins when set, else the
// provider's own constructor model fills in — the same precedence the other
// agent-CLI adapters (agy, codex, cursor, kiro, opencode, pi) already apply.
// Without this fallback, a caller (decide's command layer) that resolves
// DECIDE_MODEL only at NewClaudeCLI construction time would see it silently
// dropped for agentic runs, since claudeAgentRunner itself carries no model
// state of its own.
func TestClaudeCLIResolveAgentModel(t *testing.T) {
	c := &claudeCLI{model: "constructor-model"}
	if got := c.resolveAgentModel(AgentOpts{}); got != "constructor-model" {
		t.Errorf("resolveAgentModel(empty opts) = %q, want constructor model %q", got, "constructor-model")
	}
	if got := c.resolveAgentModel(AgentOpts{Model: "explicit-model"}); got != "explicit-model" {
		t.Errorf("resolveAgentModel(explicit) = %q, want explicit model to win, got %q", got, "explicit-model")
	}

	empty := &claudeCLI{}
	if got := empty.resolveAgentModel(AgentOpts{}); got != "" {
		t.Errorf("resolveAgentModel(empty opts, empty constructor) = %q, want \"\" (buildAgentArgs applies the package default)", got)
	}
}

func TestParseAgentStream_HappyPath(t *testing.T) {
	stream := strings.NewReader(strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"sess-123","model":"sonnet"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the file."}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call-1","name":"Read","input":{"file_path":"/x/a.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"file contents here","is_error":false}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"call-2","name":"Edit","input":{"file_path":"/x/a.go","old_string":"foo","new_string":"bar"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-2","content":"applied"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"result","subtype":"success","session_id":"sess-123","total_cost_usd":0.12,"duration_ms":4500,"duration_api_ms":4000,"num_turns":7,"usage":{"input_tokens":100,"output_tokens":50,"cache_creation_input_tokens":0,"cache_read_input_tokens":2000}}`,
	}, "\n"))

	r, err := parseAgentStream(stream, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if r.SessionID != "sess-123" {
		t.Errorf("SessionID = %q, want sess-123", r.SessionID)
	}
	if r.FinalMessage != "Done." {
		t.Errorf("FinalMessage = %q, want Done.", r.FinalMessage)
	}
	if len(r.ToolCalls) != 2 {
		t.Fatalf("ToolCalls len = %d, want 2", len(r.ToolCalls))
	}
	if r.ToolCalls[0].Name != "Read" {
		t.Errorf("ToolCalls[0].Name = %q, want Read", r.ToolCalls[0].Name)
	}
	if r.ToolCalls[0].Result != "file contents here" {
		t.Errorf("ToolCalls[0].Result = %q", r.ToolCalls[0].Result)
	}
	if r.ToolCalls[1].Name != "Edit" {
		t.Errorf("ToolCalls[1].Name = %q, want Edit", r.ToolCalls[1].Name)
	}
	if r.Stats == nil {
		t.Fatal("Stats nil")
	}
	if r.Stats.NumTurns != 7 {
		t.Errorf("NumTurns = %d, want 7", r.Stats.NumTurns)
	}
	if r.Stats.TotalCostUSD != 0.12 {
		t.Errorf("Cost = %v, want 0.12", r.Stats.TotalCostUSD)
	}
	if r.TurnsHit {
		t.Error("TurnsHit = true, want false on success result")
	}
}

func TestParseAgentStream_TurnsHit(t *testing.T) {
	stream := strings.NewReader(strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"sess-1"}`,
		`{"type":"result","subtype":"error_max_turns","session_id":"sess-1","total_cost_usd":0.5,"duration_ms":1000,"num_turns":80,"is_error":true,"usage":{}}`,
	}, "\n"))
	r, err := parseAgentStream(stream, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !r.TurnsHit {
		t.Error("TurnsHit = false, want true on error_max_turns")
	}
}

func TestParseAgentStream_NoResultEvent(t *testing.T) {
	stream := strings.NewReader(`{"type":"system","subtype":"init","session_id":"x"}` + "\n")
	_, err := parseAgentStream(stream, nil)
	if err == nil {
		t.Error("want error when no result event, got nil")
	}
}

func TestParseAgentStream_ToolResultArrayContent(t *testing.T) {
	stream := strings.NewReader(strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"Bash","input":{"command":"go test"}}]}}`,
		// tool_result content as an array of text blocks (CLI sometimes does this).
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":[{"type":"text","text":"PASS\n"},{"type":"text","text":"ok"}]}]}}`,
		`{"type":"result","subtype":"success","session_id":"s","total_cost_usd":0.01,"num_turns":2,"usage":{}}`,
	}, "\n"))
	r, err := parseAgentStream(stream, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := r.ToolCalls[0].Result; got != "PASS\nok" {
		t.Errorf("Result = %q, want %q", got, "PASS\nok")
	}
}

func TestParseAgentStream_LongResultTruncated(t *testing.T) {
	big := strings.Repeat("x", 10000)
	stream := strings.NewReader(strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c","name":"Bash","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c","content":"` + big + `"}]}}`,
		`{"type":"result","subtype":"success","session_id":"s","total_cost_usd":0,"num_turns":1,"usage":{}}`,
	}, "\n"))
	r, err := parseAgentStream(stream, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := r.ToolCalls[0].Result
	if len(got) > 5000 {
		t.Errorf("expected truncation; got len=%d", len(got))
	}
	if !strings.HasSuffix(got, "[truncated]") {
		t.Errorf("expected truncation marker; got suffix: %q", got[len(got)-30:])
	}
}
