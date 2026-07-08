package llm

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestCursorBuildArgs(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	c := &cursorCLI{model: "composer-2.5-fast"}

	// Batch posture: read-only ask mode, no --force.
	batch := strings.Join(c.buildArgs("text", false, ""), " ")
	for _, want := range []string{
		"-p",
		"--trust",
		"--output-format text",
		"--mode ask",
		"--model composer-2.5-fast",
	} {
		if !strings.Contains(batch, want) {
			t.Errorf("cursor batch buildArgs missing %q in: %s", want, batch)
		}
	}
	if strings.Contains(batch, "--force") {
		t.Errorf("batch args must not carry --force (read-only posture): %s", batch)
	}

	// Agent posture: --force so edits apply, no read-only mode.
	agentArgs := c.buildArgs("stream-json", true, "")
	agent := strings.Join(agentArgs, " ")
	for _, want := range []string{"--force", "--output-format stream-json", "--trust"} {
		if !strings.Contains(agent, want) {
			t.Errorf("cursor agent buildArgs missing %q in: %s", want, agent)
		}
	}
	if slices.Contains(agentArgs, "--mode") {
		t.Errorf("agent args must not carry --mode (mutating posture): %s", agent)
	}

	// The prompt must never appear in argv (stdin-only delivery).
	if strings.Contains(batch, "pong") || strings.Contains(agent, "pong") {
		t.Errorf("prompt leaked into argv: %s / %s", batch, agent)
	}

	// No --model when nothing resolves.
	c2 := &cursorCLI{}
	if joined := strings.Join(c2.buildArgs("text", false, ""), " "); strings.Contains(joined, "--model") {
		t.Errorf("unexpected --model with no model set: %s", joined)
	}

	// Explicit (AgentOpts) model beats the constructor model.
	if joined := strings.Join(c.buildArgs("stream-json", true, "gpt-5.2"), " "); !strings.Contains(joined, "--model gpt-5.2") {
		t.Errorf("explicit model not honored: %s", joined)
	}
}

func TestCursorBuildArgs_EnvModelOverride(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "claude-opus-4-8-high")
	c := &cursorCLI{}
	if joined := strings.Join(c.buildArgs("text", false, ""), " "); !strings.Contains(joined, "--model claude-opus-4-8-high") {
		t.Errorf("env-var model not applied: %s", joined)
	}

	c.model = "explicit-model"
	if joined := strings.Join(c.buildArgs("text", false, ""), " "); !strings.Contains(joined, "--model explicit-model") {
		t.Errorf("constructor model should beat env var: %s", joined)
	}
}

// TestCursorBuildArgs_AgentRouterModelOverride pins that AGENTROUTER_MODEL
// wins over DECIDE_MODEL when both are set (#261 Phase 0 env-var
// neutralization).
func TestCursorBuildArgs_AgentRouterModelOverride(t *testing.T) {
	t.Setenv(EnvModel, "claude-opus-4-8-high")
	t.Setenv(EnvModelAgentRouter, "claude-sonnet-4-8")
	c := &cursorCLI{}
	joined := strings.Join(c.buildArgs("text", false, ""), " ")
	if !strings.Contains(joined, "--model claude-sonnet-4-8") {
		t.Errorf("AGENTROUTER_MODEL not applied: %s", joined)
	}
	if strings.Contains(joined, "claude-opus-4-8-high") {
		t.Errorf("DECIDE_MODEL should not win when AGENTROUTER_MODEL is set: %s", joined)
	}
}

func TestCursorEnv_StripsKnownVars(t *testing.T) {
	for _, v := range cursorConfigEnv {
		t.Setenv(v, "must-not-leak")
	}
	t.Setenv("DECIDE_PROVIDER", "cursor")

	env := cursorEnv()
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		for _, stripped := range cursorConfigEnv {
			if key == stripped {
				t.Errorf("cursorEnv leaked %q", kv)
			}
		}
	}
	if !contains(env, "DECIDE_PROVIDER=cursor") {
		t.Error("cursorEnv stripped unrelated var DECIDE_PROVIDER")
	}
}

// Real cursor-agent 2026.07.01-41b2de7 stream-json output captured live
// (Composer 2.5 Fast, subscription login): a text-only run and a run with
// one edit tool call that wrote a marker file.
const cursorPongTranscript = `{"type":"system","subtype":"init","apiKeySource":"login","cwd":"C:\\scratch\\probe","session_id":"4bebf962-2b37-4518-889a-9bed2c5f1617","model":"Composer 2.5 Fast","permissionMode":"default"}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Reply with only the single word: pong"}]},"session_id":"4bebf962-2b37-4518-889a-9bed2c5f1617"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"pong"}]},"session_id":"4bebf962-2b37-4518-889a-9bed2c5f1617"}
{"type":"result","subtype":"success","duration_ms":1395,"duration_api_ms":1395,"is_error":false,"result":"pong","session_id":"4bebf962-2b37-4518-889a-9bed2c5f1617","request_id":"9bfd6ab5-03df-4ff6-bd19-2471586b65c5","usage":{"inputTokens":12926,"outputTokens":46,"cacheReadTokens":0,"cacheWriteTokens":0}}`

const cursorAgentTranscript = `{"type":"system","subtype":"init","apiKeySource":"login","cwd":"C:\\scratch\\probe_agent","session_id":"73ac354c-10e9-4b72-b5c9-32a7a8616131","model":"Composer 2.5 Fast","permissionMode":"default"}
{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Create a file named marker.txt in the current directory containing exactly the word: flamingo. Then reply with only: done"}]},"session_id":"73ac354c-10e9-4b72-b5c9-32a7a8616131"}
{"type":"tool_call","subtype":"started","call_id":"tool_19711826-33fe-4496-bbe4-ffb9bbd75b0","tool_call":{"editToolCall":{"args":{"path":"C:\\scratch\\probe_agent\\marker.txt","streamContent":"flamingo"}},"hookAdditionalContexts":[],"toolCallId":"tool_19711826-33fe-4496-bbe4-ffb9bbd75b0","startedAtMs":"1783039389955"},"model_call_id":"a3065d41-90e4-4c80-a0da-dd951402ff2a-0-w4jg","session_id":"73ac354c-10e9-4b72-b5c9-32a7a8616131","timestamp_ms":1783039389958}
{"type":"tool_call","subtype":"completed","call_id":"tool_19711826-33fe-4496-bbe4-ffb9bbd75b0","tool_call":{"editToolCall":{"args":{"path":"C:\\scratch\\probe_agent\\marker.txt","streamContent":"flamingo"},"result":{"success":{"path":"C:\\scratch\\probe_agent\\marker.txt","linesAdded":1,"linesRemoved":1,"diffString":"--- /dev/null\n+++ b/C:\\scratch\\probe_agent\\marker.txt\n@@ -1 +1 @@\n-\n+flamingo","afterFullFileContent":"flamingo","message":"Wrote contents to C:\\scratch\\probe_agent\\marker.txt"}}},"hookAdditionalContexts":[],"toolCallId":"tool_19711826-33fe-4496-bbe4-ffb9bbd75b0","startedAtMs":"1783039389955","completedAtMs":"1783039390026"},"model_call_id":"a3065d41-90e4-4c80-a0da-dd951402ff2a-0-w4jg","session_id":"73ac354c-10e9-4b72-b5c9-32a7a8616131","timestamp_ms":1783039390033}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"done"}]},"session_id":"73ac354c-10e9-4b72-b5c9-32a7a8616131"}
{"type":"result","subtype":"success","duration_ms":5260,"duration_api_ms":5260,"is_error":false,"result":"done","session_id":"73ac354c-10e9-4b72-b5c9-32a7a8616131","request_id":"a3065d41-90e4-4c80-a0da-dd951402ff2a","usage":{"inputTokens":11814,"outputTokens":150,"cacheReadTokens":13888,"cacheWriteTokens":0}}`

func TestParseCursorStream_TextOnly(t *testing.T) {
	res, err := parseCursorStream(strings.NewReader(cursorPongTranscript), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q, want pong", res.FinalMessage)
	}
	if res.SessionID != "4bebf962-2b37-4518-889a-9bed2c5f1617" {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if len(res.ToolCalls) != 0 {
		t.Errorf("ToolCalls = %d, want 0", len(res.ToolCalls))
	}
	if res.Stats == nil {
		t.Fatal("Stats = nil, want durations + usage from the result event")
	}
	if res.Stats.DurationMS != 1395 || res.Stats.DurationAPIMS != 1395 {
		t.Errorf("durations = %d/%d, want 1395/1395", res.Stats.DurationMS, res.Stats.DurationAPIMS)
	}
	if res.Stats.Usage.InputTokens != 12926 || res.Stats.Usage.OutputTokens != 46 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
	// cursor reports no cost and no turn count: budgets on those cannot fire.
	if res.Stats.TotalCostUSD != 0 || res.Stats.NumTurns != 0 {
		t.Errorf("cost/turns should be unreported (0), got %+v", res.Stats)
	}
	if res.TurnsHit {
		t.Error("TurnsHit must always be false (no turn-cap flag)")
	}
}

func TestParseCursorStream_ToolRun(t *testing.T) {
	var progress strings.Builder
	res, err := parseCursorStream(strings.NewReader(cursorAgentTranscript), &progress)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "done" {
		t.Errorf("FinalMessage = %q, want done", res.FinalMessage)
	}
	// Only the "completed" subtype appends: one ToolCall despite two events.
	if len(res.ToolCalls) != 1 {
		t.Fatalf("ToolCalls = %d, want 1", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.Name != "edit" {
		t.Errorf("ToolCall name = %q, want edit (editToolCall minus suffix)", tc.Name)
	}
	if tc.ResultErr {
		t.Error("ResultErr = true for a success result")
	}
	if !strings.Contains(string(tc.Input), "marker.txt") {
		t.Errorf("tool Input = %q", tc.Input)
	}
	if !strings.Contains(tc.Result, "flamingo") || !strings.Contains(tc.Result, "success") {
		t.Errorf("tool Result = %q", tc.Result)
	}
	if res.Stats == nil || res.Stats.Usage.InputTokens != 11814 || res.Stats.Usage.CacheReadInputTokens != 13888 {
		t.Errorf("Stats = %+v", res.Stats)
	}
	if !strings.Contains(progress.String(), "edit") {
		t.Errorf("progress trace missing tool name: %q", progress.String())
	}
}

// TestParseCursorStream_ErrorResult pins the is_error contract of the
// terminal result event (schema-faithful; a live CLI-level failure emits
// plain text on stderr with no JSON events at all — that path is covered by
// TestParseCursorStream_MissingResult plus Run's stderr surfacing).
func TestParseCursorStream_ErrorResult(t *testing.T) {
	in := `{"type":"result","subtype":"error","duration_ms":10,"duration_api_ms":10,"is_error":true,"result":"model quota exhausted","session_id":"s"}`
	_, err := parseCursorStream(strings.NewReader(in), nil)
	if err == nil || !strings.Contains(err.Error(), "model quota exhausted") {
		t.Fatalf("want error result surfaced, got: %v", err)
	}
}

// TestParseCursorStream_MissingResult pins the live failure shape: a failed
// run (e.g. unknown model) writes nothing to stdout, so EOF without a
// terminal result event is an error.
func TestParseCursorStream_MissingResult(t *testing.T) {
	_, err := parseCursorStream(strings.NewReader(""), nil)
	if err == nil || !strings.Contains(err.Error(), "without a result event") {
		t.Fatalf("want missing-result error, got: %v", err)
	}
}

// TestParseCursorStream_EmptyFinalMessageErrors: a non-error terminal result
// whose result envelope and accumulated assistant text are both empty is a
// successful-but-empty completion, surfaced as errCLIEmptyOutput naming the
// adapter rather than returning "" (the case cursor's fallback still leaked).
func TestParseCursorStream_EmptyFinalMessageErrors(t *testing.T) {
	in := `{"type":"result","subtype":"success","is_error":false,"result":"","duration_ms":10,"session_id":"s"}`
	_, err := parseCursorStream(strings.NewReader(in), nil)
	if !errors.Is(err, errCLIEmptyOutput) {
		t.Fatalf("err = %v, want errCLIEmptyOutput", err)
	}
	if !strings.Contains(err.Error(), "cursor agent") {
		t.Errorf("error should name the adapter: %v", err)
	}
}

func TestParseCursorStream_SkipsNoise(t *testing.T) {
	in := "not json\n" + `{"type":"unknown_event","session_id":"s"}` + "\n" + cursorPongTranscript
	res, err := parseCursorStream(strings.NewReader(in), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q", res.FinalMessage)
	}
}
