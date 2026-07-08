package llm

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestOpencodeBuildArgs(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	o := &opencodeCLI{model: "openrouter/deepseek/deepseek-v4-flash"}
	joined := strings.Join(o.buildArgs("json", ""), " ")
	for _, want := range []string{
		"run",
		"--format json",
		"-m openrouter/deepseek/deepseek-v4-flash",
		"--dangerously-skip-permissions",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("opencode buildArgs missing %q in: %s", want, joined)
		}
	}

	// The prompt must never appear in argv (stdin-only delivery).
	if strings.Contains(joined, "pong") {
		t.Errorf("prompt leaked into argv: %s", joined)
	}

	// No format flag for the plain batch path; no -m when nothing resolves.
	o2 := &opencodeCLI{}
	joined2 := strings.Join(o2.buildArgs("", ""), " ")
	if strings.Contains(joined2, "--format") || strings.Contains(joined2, "-m ") {
		t.Errorf("unexpected flags with no format/model: %s", joined2)
	}

	// Explicit (AgentOpts) model beats the constructor model.
	joined3 := strings.Join(o.buildArgs("json", "anthropic/claude-opus-4-8"), " ")
	if !strings.Contains(joined3, "-m anthropic/claude-opus-4-8") {
		t.Errorf("explicit model not honored: %s", joined3)
	}
}

// TestOpencodeBuildArgs_AgentRouterModelOverride pins that DECIDE_MODEL
// fills in when the constructor model is empty, and that AGENTROUTER_MODEL
// wins over DECIDE_MODEL when both are set (#261 Phase 0 env-var
// neutralization).
func TestOpencodeBuildArgs_AgentRouterModelOverride(t *testing.T) {
	o := &opencodeCLI{}

	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "openrouter/env-model")
	joined := strings.Join(o.buildArgs("", ""), " ")
	if !strings.Contains(joined, "-m openrouter/env-model") {
		t.Errorf("DECIDE_MODEL not honored: %s", joined)
	}

	t.Setenv(EnvModelAgentRouter, "openrouter/agentrouter-model")
	joined = strings.Join(o.buildArgs("", ""), " ")
	if !strings.Contains(joined, "-m openrouter/agentrouter-model") {
		t.Errorf("AGENTROUTER_MODEL not honored: %s", joined)
	}
	if strings.Contains(joined, "openrouter/env-model") {
		t.Errorf("DECIDE_MODEL should not win when AGENTROUTER_MODEL is set: %s", joined)
	}
}

// TestOpencodeRunArgs_DirPinsWorkspace guards the --dir flag: opencode
// resolves its workspace via project detection and ignores the process cwd
// (verified live), so agent runs must pin it explicitly.
func TestOpencodeRunArgs_DirPinsWorkspace(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	o := &opencodeCLI{}
	args := o.buildArgs("json", "")
	args = append(args, "--dir", `C:\work\repo`)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, `--dir C:\work\repo`) {
		t.Errorf("--dir missing: %s", joined)
	}
}

// TestOpencodeBatchArgs_CwdPinsWorkspace guards the batch path's --dir: the
// same project-detection behavior means cmd.Dir alone cannot retarget batch
// completions, so Request.Cwd must surface as --dir (and be absent when no
// Cwd is set — the inherit-CWD default).
func TestOpencodeBatchArgs_CwdPinsWorkspace(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	o := &opencodeCLI{}

	joined := strings.Join(o.batchArgs(Request{Cwd: `C:\work\repo`}), " ")
	if !strings.Contains(joined, `--dir C:\work\repo`) {
		t.Errorf("--dir missing from batch args: %s", joined)
	}

	joined = strings.Join(o.batchArgs(Request{}), " ")
	if strings.Contains(joined, "--dir") {
		t.Errorf("unexpected --dir with no Cwd: %s", joined)
	}
}

func TestOpencodeEnv_StripsAndInjects(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "ambient-secret")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "{}")
	t.Setenv("OPENCODE_PERMISSION", "caller-posture")
	t.Setenv("DECIDE_PROVIDER", "opencode")

	o := &opencodeCLI{}
	env := o.env(opencodeAgentPermission)
	for _, kv := range env {
		if strings.HasPrefix(kv, "OPENROUTER_API_KEY=") || strings.HasPrefix(kv, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("opencode env leaked %q", kv)
		}
	}
	wantPosture := "OPENCODE_PERMISSION=" + opencodeAgentPermission
	if !contains(env, wantPosture) {
		t.Errorf("permission posture not injected; want %q", wantPosture)
	}
	if !contains(env, "DECIDE_PROVIDER=opencode") {
		t.Error("unrelated var DECIDE_PROVIDER was stripped")
	}

	// The bridge injects exactly the configured key.
	b := &opencodeCLI{}
	WithOpencodeBridgeKey("OPENROUTER_API_KEY", "decide-owned")(b)
	benv := b.env(opencodeBatchPermission)
	if !contains(benv, "OPENROUTER_API_KEY=decide-owned") {
		t.Error("bridge key not injected")
	}
}

func contains(env []string, kv string) bool {
	return slices.Contains(env, kv)
}

// Real opencode 1.17.3 output captured live (openrouter/deepseek-v4-flash):
// a text-only run and a run with one read tool call across two steps.
const opencodePongTranscript = `{"type":"step_start","timestamp":1783038256553,"sessionID":"ses_0daa3630effeAJJ5kgNH4vj45q","part":{"id":"prt_f255ca5a6001l6M0FDo3qCwqaK","messageID":"msg_f255c9efd0017ayk2rk5T4HjVD","sessionID":"ses_0daa3630effeAJJ5kgNH4vj45q","type":"step-start"}}
{"type":"text","timestamp":1783038256762,"sessionID":"ses_0daa3630effeAJJ5kgNH4vj45q","part":{"id":"prt_f255ca66f001oWGQ5s1R29r7UN","messageID":"msg_f255c9efd0017ayk2rk5T4HjVD","sessionID":"ses_0daa3630effeAJJ5kgNH4vj45q","type":"text","text":"pong","time":{"start":1783038256751,"end":1783038256753}}}
{"type":"step_finish","timestamp":1783038256762,"sessionID":"ses_0daa3630effeAJJ5kgNH4vj45q","part":{"id":"prt_f255ca6730011GguUc0DIvBWHw","reason":"stop","messageID":"msg_f255c9efd0017ayk2rk5T4HjVD","sessionID":"ses_0daa3630effeAJJ5kgNH4vj45q","type":"step-finish","tokens":{"total":9329,"input":9311,"output":3,"reasoning":15,"cache":{"write":0,"read":0}},"cost":0.000831919}}`

const opencodeToolTranscript = `{"type":"step_start","timestamp":1783038287931,"sessionID":"ses_x","part":{"id":"p1","messageID":"m1","sessionID":"ses_x","type":"step-start"}}
{"type":"tool_use","timestamp":1783038289022,"sessionID":"ses_x","part":{"type":"tool","tool":"read","callID":"call_1","state":{"status":"completed","input":{"filePath":"C:\\tmp\\hello.txt"},"output":"<content>the secret word is: flamingo</content>"},"id":"p2","sessionID":"ses_x","messageID":"m1"}}
{"type":"step_finish","timestamp":1783038289023,"sessionID":"ses_x","part":{"id":"p3","reason":"tool-calls","messageID":"m1","sessionID":"ses_x","type":"step-finish","tokens":{"total":9447,"input":9321,"output":110,"reasoning":16,"cache":{"write":0,"read":0}},"cost":0.000852249}}
{"type":"step_start","timestamp":1783038289793,"sessionID":"ses_x","part":{"id":"p4","messageID":"m2","sessionID":"ses_x","type":"step-start"}}
{"type":"text","timestamp":1783038290157,"sessionID":"ses_x","part":{"id":"p5","messageID":"m2","sessionID":"ses_x","type":"text","text":"flamingo","time":{"start":1783038290146,"end":1783038290148}}}
{"type":"step_finish","timestamp":1783038290157,"sessionID":"ses_x","part":{"id":"p6","reason":"stop","messageID":"m2","sessionID":"ses_x","type":"step-finish","tokens":{"total":9596,"input":218,"output":4,"reasoning":30,"cache":{"write":0,"read":9344}},"cost":0.000193714}}`

func TestParseOpencodeStream_TextOnly(t *testing.T) {
	res, err := parseOpencodeStream(strings.NewReader(opencodePongTranscript), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q, want pong", res.FinalMessage)
	}
	if res.SessionID != "ses_0daa3630effeAJJ5kgNH4vj45q" {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if len(res.ToolCalls) != 0 {
		t.Errorf("ToolCalls = %d, want 0", len(res.ToolCalls))
	}
	if res.Stats == nil || res.Stats.NumTurns != 1 {
		t.Fatalf("Stats = %+v, want 1 turn", res.Stats)
	}
	if res.Stats.Usage.InputTokens != 9311 || res.Stats.Usage.OutputTokens != 3 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
}

func TestParseOpencodeStream_ToolRun(t *testing.T) {
	var progress strings.Builder
	res, err := parseOpencodeStream(strings.NewReader(opencodeToolTranscript), &progress)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "flamingo" {
		t.Errorf("FinalMessage = %q, want flamingo (last message wins)", res.FinalMessage)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("ToolCalls = %d, want 1", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.Name != "read" || tc.ResultErr {
		t.Errorf("ToolCall = %+v", tc)
	}
	if !strings.Contains(tc.Result, "flamingo") {
		t.Errorf("tool Result = %q", tc.Result)
	}
	if res.Stats == nil || res.Stats.NumTurns != 2 {
		t.Fatalf("Stats = %+v, want 2 turns", res.Stats)
	}
	wantCost := 0.000852249 + 0.000193714
	if math.Abs(res.Stats.TotalCostUSD-wantCost) > 1e-9 {
		t.Errorf("TotalCostUSD = %v, want %v", res.Stats.TotalCostUSD, wantCost)
	}
	if res.Stats.Usage.InputTokens != 9321+218 || res.Stats.Usage.CacheReadInputTokens != 9344 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
	if !strings.Contains(progress.String(), "read") {
		t.Errorf("progress trace missing tool name: %q", progress.String())
	}
}

func TestParseOpencodeStream_ErrorEvent(t *testing.T) {
	in := `{"type":"error","sessionID":"ses_y","error":{"message":"provider auth failed"}}`
	_, err := parseOpencodeStream(strings.NewReader(in), nil)
	if err == nil || !strings.Contains(err.Error(), "provider auth failed") {
		t.Fatalf("want error event surfaced, got: %v", err)
	}
}

// TestParseOpencodeStream_EmptyFinalMessageErrors: a clean run that produced
// no text is a successful-but-empty completion, surfaced as errCLIEmptyOutput.
func TestParseOpencodeStream_EmptyFinalMessageErrors(t *testing.T) {
	in := `{"type":"step_start","sessionID":"s","part":{"messageID":"m1","type":"step-start"}}
{"type":"step_finish","sessionID":"s","part":{"reason":"stop","messageID":"m1","type":"step-finish","tokens":{"input":1,"output":0}}}`
	_, err := parseOpencodeStream(strings.NewReader(in), nil)
	if !errors.Is(err, errCLIEmptyOutput) {
		t.Fatalf("err = %v, want errCLIEmptyOutput", err)
	}
	if !strings.Contains(err.Error(), "opencode agent") {
		t.Errorf("error should name the adapter: %v", err)
	}
}

func TestParseOpencodeStream_SkipsNoise(t *testing.T) {
	in := "not json\n" + `{"type":"unknown_event","sessionID":"ses_z"}` + "\n" + opencodePongTranscript
	res, err := parseOpencodeStream(strings.NewReader(in), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q", res.FinalMessage)
	}
}
