package llm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestCodexBuildArgs(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	c := &codexCLI{model: "gpt-5.5-codex"}
	batch := c.batchArgs()
	joined := strings.Join(batch, " ")
	for _, want := range []string{
		"exec",
		"-s read-only",
		"--color never",
		"--skip-git-repo-check",
		"-m gpt-5.5-codex",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("codex batchArgs missing %q in: %s", want, joined)
		}
	}
	if strings.Contains(joined, "--json") {
		t.Errorf("batch path must not request JSONL output: %s", joined)
	}
	if batch[len(batch)-1] != "-" {
		t.Errorf("stdin marker %q must be the last argument: %s", "-", joined)
	}

	// The prompt must never appear in argv (stdin-only delivery).
	if strings.Contains(joined, "pong") {
		t.Errorf("prompt leaked into argv: %s", joined)
	}

	// No -m when nothing resolves; codex's own default applies.
	c2 := &codexCLI{}
	joined2 := strings.Join(c2.batchArgs(), " ")
	if strings.Contains(joined2, "-m ") {
		t.Errorf("unexpected -m with no model: %s", joined2)
	}

	// Explicit (AgentOpts) model beats the constructor model.
	joined3 := strings.Join(c.agentArgs("gpt-6-codex", ""), " ")
	if !strings.Contains(joined3, "-m gpt-6-codex") {
		t.Errorf("explicit model not honored: %s", joined3)
	}

	// DECIDE_MODEL fills in when constructor and explicit are empty.
	t.Setenv(EnvModel, "env-model")
	joined4 := strings.Join(c2.batchArgs(), " ")
	if !strings.Contains(joined4, "-m env-model") {
		t.Errorf("DECIDE_MODEL not honored: %s", joined4)
	}

	// AGENTROUTER_MODEL wins over DECIDE_MODEL when both are set (#261
	// Phase 0 env-var neutralization).
	t.Setenv(EnvModelAgentRouter, "agentrouter-model")
	joined5 := strings.Join(c2.batchArgs(), " ")
	if !strings.Contains(joined5, "-m agentrouter-model") {
		t.Errorf("AGENTROUTER_MODEL not honored: %s", joined5)
	}
	if strings.Contains(joined5, "env-model") {
		t.Errorf("DECIDE_MODEL should not win when AGENTROUTER_MODEL is set: %s", joined5)
	}
}

// TestCodexAgentArgs_CdPinsWorkspace guards the --cd flag: codex resolves
// its workspace from --cd, not the process working directory (verified
// live), so agent runs must pin it explicitly. Agent runs also keep codex's
// trusted-directory posture: no --skip-git-repo-check (propagate always
// runs at a git root).
func TestCodexAgentArgs_CdPinsWorkspace(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	c := &codexCLI{}
	args := c.agentArgs("", `C:\work\repo`)
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--json",
		"-s workspace-write",
		`--cd C:\work\repo`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("codex agentArgs missing %q in: %s", want, joined)
		}
	}
	if strings.Contains(joined, "--skip-git-repo-check") {
		t.Errorf("agent runs must keep the trusted-directory check: %s", joined)
	}
	if args[len(args)-1] != "-" {
		t.Errorf("stdin marker %q must be the last argument: %s", "-", joined)
	}
}

func TestCodexEnv_Strips(t *testing.T) {
	for _, v := range codexConfigEnv {
		t.Setenv(v, "ambient-secret")
	}
	t.Setenv("DECIDE_PROVIDER", "codex")

	env := codexEnv()
	for _, kv := range env {
		key, _, _ := strings.Cut(kv, "=")
		if slices.Contains(codexConfigEnv, key) {
			t.Errorf("codex env leaked %q", kv)
		}
	}
	if !contains(env, "DECIDE_PROVIDER=codex") {
		t.Error("unrelated var DECIDE_PROVIDER was stripped")
	}
}

// Real codex-cli 0.142.5 output captured live (ChatGPT subscription login,
// default model): a text-only run, an agent run with a failed file_change
// item plus a command_execution fallback, and a failed run (bogus model).
const codexPongTranscript = `{"type":"thread.started","thread_id":"019f256d-4e11-77c3-ab9f-221a2dce5e0d"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"pong"}}
{"type":"turn.completed","usage":{"input_tokens":11439,"cached_input_tokens":9600,"output_tokens":5,"reasoning_output_tokens":0}}`

const codexAgentTranscript = `{"type":"thread.started","thread_id":"019f256c-83c4-7e53-90d0-430330c21249"}
{"type":"turn.started"}
{"type":"item.started","item":{"id":"item_0","type":"file_change","changes":[{"path":"C:\\scratch\\probe-cd-b\\marker.txt","kind":"add"}],"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_0","type":"file_change","changes":[{"path":"C:\\scratch\\probe-cd-b\\marker.txt","kind":"add"}],"status":"failed"}}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"\"C:\\\\Program Files\\\\PowerShell\\\\7\\\\pwsh.exe\" -Command \"Set-Content -LiteralPath .\\\\marker.txt -Value 'flamingo' -NoNewline\"","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"\"C:\\\\Program Files\\\\PowerShell\\\\7\\\\pwsh.exe\" -Command \"Set-Content -LiteralPath .\\\\marker.txt -Value 'flamingo' -NoNewline\"","aggregated_output":"","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"done"}}
{"type":"turn.completed","usage":{"input_tokens":36031,"cached_input_tokens":18560,"output_tokens":147,"reasoning_output_tokens":0}}`

const codexTurnFailedLine = `{"type":"turn.failed","error":{"message":"{\"type\":\"error\",\"status\":400,\"error\":{\"type\":\"invalid_request_error\",\"message\":\"The 'totally-bogus-model-xyz' model is not supported when using Codex with a ChatGPT account.\"}}"}}`

const codexErrorEventLine = `{"type":"error","message":"{\"type\":\"error\",\"status\":400,\"error\":{\"type\":\"invalid_request_error\",\"message\":\"The 'totally-bogus-model-xyz' model is not supported when using Codex with a ChatGPT account.\"}}"}`

// codexErrorItemLine is a non-fatal error *item* observed live: codex logged
// a model-metadata warning as an item and kept running. (Interpreted string:
// the real message contains backticks.)
const codexErrorItemLine = "{\"type\":\"item.completed\",\"item\":{\"id\":\"item_0\",\"type\":\"error\",\"message\":\"Model metadata for `totally-bogus-model-xyz` not found. Defaulting to fallback metadata; this can degrade performance and cause issues.\"}}"

func TestParseCodexStream_TextOnly(t *testing.T) {
	res, err := parseCodexStream(strings.NewReader(codexPongTranscript), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q, want pong", res.FinalMessage)
	}
	if res.SessionID != "019f256d-4e11-77c3-ab9f-221a2dce5e0d" {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if len(res.ToolCalls) != 0 {
		t.Errorf("ToolCalls = %d, want 0", len(res.ToolCalls))
	}
	if res.Stats == nil || res.Stats.NumTurns != 1 {
		t.Fatalf("Stats = %+v, want 1 turn", res.Stats)
	}
	if res.Stats.Usage.InputTokens != 11439 || res.Stats.Usage.CacheReadInputTokens != 9600 || res.Stats.Usage.OutputTokens != 5 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
	if res.Stats.TotalCostUSD != 0 {
		t.Errorf("TotalCostUSD = %v, want 0 (codex reports no cost)", res.Stats.TotalCostUSD)
	}
}

func TestParseCodexStream_AgentRun(t *testing.T) {
	var progress strings.Builder
	res, err := parseCodexStream(strings.NewReader(codexAgentTranscript), &progress)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "done" {
		t.Errorf("FinalMessage = %q, want done", res.FinalMessage)
	}
	if res.SessionID != "019f256c-83c4-7e53-90d0-430330c21249" {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	// Only item.completed is recorded — item.started must not double-count.
	if len(res.ToolCalls) != 2 {
		t.Fatalf("ToolCalls = %d, want 2 (file_change + command_execution)", len(res.ToolCalls))
	}
	fc := res.ToolCalls[0]
	if fc.Name != "file_change" || !fc.ResultErr {
		t.Errorf("ToolCall[0] = %+v, want failed file_change", fc)
	}
	if !strings.Contains(fc.Result, "add ") || !strings.Contains(fc.Result, "marker.txt") {
		t.Errorf("file_change Result = %q", fc.Result)
	}
	if !strings.Contains(string(fc.Input), "file_change") {
		t.Errorf("ToolCall Input should be the raw item JSON: %s", fc.Input)
	}
	ce := res.ToolCalls[1]
	if ce.Name != "command_execution" || ce.ResultErr {
		t.Errorf("ToolCall[1] = %+v, want completed command_execution", ce)
	}
	if res.Stats == nil || res.Stats.NumTurns != 1 {
		t.Fatalf("Stats = %+v, want 1 turn", res.Stats)
	}
	if res.Stats.Usage.InputTokens != 36031 || res.Stats.Usage.CacheReadInputTokens != 18560 || res.Stats.Usage.OutputTokens != 147 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
	if !strings.Contains(progress.String(), "command_execution") {
		t.Errorf("progress trace missing tool name: %q", progress.String())
	}
}

func TestParseCodexStream_TurnFailed(t *testing.T) {
	in := codexTurnFailedLine
	_, err := parseCodexStream(strings.NewReader(in), nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("want turn.failed surfaced, got: %v", err)
	}
}

func TestParseCodexStream_ErrorEvent(t *testing.T) {
	in := codexErrorEventLine
	_, err := parseCodexStream(strings.NewReader(in), nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("want error event surfaced, got: %v", err)
	}
}

// TestParseCodexStream_ErrorItemIsNotFatal pins the observed non-fatal error
// item: codex logs it and continues, so the parser must not fail the run.
func TestParseCodexStream_ErrorItemIsNotFatal(t *testing.T) {
	in := codexErrorItemLine + "\n" + codexPongTranscript
	res, err := parseCodexStream(strings.NewReader(in), nil)
	if err != nil {
		t.Fatalf("error item must not fail the run: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q", res.FinalMessage)
	}
}

// TestParseCodexStream_EmptyFinalMessageErrors: a clean turn that produced no
// agent_message is a successful-but-empty completion, surfaced as
// errCLIEmptyOutput naming the adapter rather than passing "" downstream.
func TestParseCodexStream_EmptyFinalMessageErrors(t *testing.T) {
	in := `{"type":"thread.started","thread_id":"t1"}
{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":0}}`
	_, err := parseCodexStream(strings.NewReader(in), nil)
	if !errors.Is(err, errCLIEmptyOutput) {
		t.Fatalf("err = %v, want errCLIEmptyOutput", err)
	}
	if !strings.Contains(err.Error(), "codex agent") {
		t.Errorf("error should name the adapter: %v", err)
	}
}

// TestCodexRunError pins the parse-vs-wait error precedence. The empty-output
// sentinel must not mask a non-zero exit's stderr: when the stream was clean
// but empty AND the process failed, the wait error (with stderr) wins, so an
// auth/config failure surfaces its real cause instead of "produced empty
// output". Every other parse error still beats the wait error.
func TestCodexRunError(t *testing.T) {
	empty := fmt.Errorf("codex agent: %w", errCLIEmptyOutput)
	turnFailed := errors.New("codex agent: turn failed: bad model")
	waitErr := errors.New("exit status 1")

	// Empty sentinel + non-zero exit: the wait error and its stderr must win.
	got := codexRunError(empty, waitErr, "Error: not logged in")
	if got == nil || errors.Is(got, errCLIEmptyOutput) {
		t.Fatalf("empty+crash surfaced the sentinel, masking stderr: %v", got)
	}
	if !strings.Contains(got.Error(), "exit status 1") || !strings.Contains(got.Error(), "not logged in") {
		t.Errorf("wait error should carry exit status and stderr: %v", got)
	}

	// Empty sentinel, clean exit: the sentinel is the right answer.
	if got := codexRunError(empty, nil, ""); !errors.Is(got, errCLIEmptyOutput) {
		t.Errorf("clean-but-empty should surface the sentinel, got %v", got)
	}

	// A real parse error (turn.failed) still beats the wait error, even on a
	// non-zero exit — turn.failed carries the informative message.
	if got := codexRunError(turnFailed, waitErr, ""); got != turnFailed {
		t.Errorf("turn.failed should beat the wait error, got %v", got)
	}

	// Clean parse, clean exit: no error.
	if got := codexRunError(nil, nil, ""); got != nil {
		t.Errorf("clean run should return nil, got %v", got)
	}

	// Clean parse, non-zero exit: the wait error surfaces.
	if got := codexRunError(nil, waitErr, "boom"); got == nil || !strings.Contains(got.Error(), "boom") {
		t.Errorf("wait error should surface on clean parse + crash, got %v", got)
	}
}

func TestParseCodexStream_SkipsNoise(t *testing.T) {
	in := "not json\n" + `{"type":"unknown_event","thread_id":""}` + "\n" + codexPongTranscript
	res, err := parseCodexStream(strings.NewReader(in), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q", res.FinalMessage)
	}
}
