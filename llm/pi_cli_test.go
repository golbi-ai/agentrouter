package llm

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestPiBuildArgs(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	p := &piCLI{model: "openrouter/deepseek/deepseek-v4-flash"}
	joined := strings.Join(p.buildArgs("", ""), " ")
	for _, want := range []string{
		"-p",
		"--no-tools",
		"--offline",
		"--no-session",
		"--no-extensions",
		"--no-skills",
		"--no-prompt-templates",
		"--no-context-files",
		"--no-approve",
		"--model openrouter/deepseek/deepseek-v4-flash",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("pi buildArgs missing %q in: %s", want, joined)
		}
	}

	// The prompt must never appear in argv (stdin-only delivery).
	if strings.Contains(joined, "pong") {
		t.Errorf("prompt leaked into argv: %s", joined)
	}

	// The agent posture swaps -p/--no-tools for --mode json (tools enabled).
	argsJSON := p.buildArgs("json", "")
	joinedJSON := strings.Join(argsJSON, " ")
	if !strings.Contains(joinedJSON, "--mode json") {
		t.Errorf("agent buildArgs missing --mode json: %s", joinedJSON)
	}
	if slices.Contains(argsJSON, "-p") || slices.Contains(argsJSON, "--no-tools") {
		t.Errorf("agent buildArgs must not carry the batch posture: %s", joinedJSON)
	}

	// Explicit (AgentOpts) model beats the constructor model.
	joined3 := strings.Join(p.buildArgs("json", "openrouter/deepseek/deepseek-v4-pro"), " ")
	if !strings.Contains(joined3, "--model openrouter/deepseek/deepseek-v4-pro") {
		t.Errorf("explicit model not honored: %s", joined3)
	}

	// DECIDE_MODEL fills in when the constructor model is empty.
	t.Setenv(EnvModel, "openrouter/env-model")
	p2 := &piCLI{}
	if joinedEnv := strings.Join(p2.buildArgs("", ""), " "); !strings.Contains(joinedEnv, "--model openrouter/env-model") {
		t.Errorf("DECIDE_MODEL not honored: %s", joinedEnv)
	}

	// AGENTROUTER_MODEL wins over DECIDE_MODEL when both are set (#261
	// Phase 0 env-var neutralization).
	t.Setenv(EnvModelAgentRouter, "openrouter/agentrouter-model")
	joinedAgentRouter := strings.Join(p2.buildArgs("", ""), " ")
	if !strings.Contains(joinedAgentRouter, "--model openrouter/agentrouter-model") {
		t.Errorf("AGENTROUTER_MODEL not honored: %s", joinedAgentRouter)
	}
	if strings.Contains(joinedAgentRouter, "openrouter/env-model") {
		t.Errorf("DECIDE_MODEL should not win when AGENTROUTER_MODEL is set: %s", joinedAgentRouter)
	}
	t.Setenv(EnvModelAgentRouter, "")

	// No --model when nothing resolves (pi's own default applies).
	t.Setenv(EnvModel, "")
	if joinedNone := strings.Join(p2.buildArgs("", ""), " "); strings.Contains(joinedNone, "--model") {
		t.Errorf("unexpected --model with nothing resolved: %s", joinedNone)
	}
}

func TestPiEnv_Strips(t *testing.T) {
	t.Setenv("OPENROUTER_API_KEY", "ambient-secret")
	t.Setenv("PI_CODING_AGENT_DIR", `C:\elsewhere\.pi`)
	t.Setenv("ANTHROPIC_OAUTH_TOKEN", "ambient-token")
	t.Setenv("DECIDE_PROVIDER", "pi")

	env := piEnv()
	for _, kv := range env {
		for _, stripped := range piConfigEnv {
			if strings.HasPrefix(kv, stripped+"=") {
				t.Errorf("pi env leaked %q", kv)
			}
		}
	}
	if !contains(env, "DECIDE_PROVIDER=pi") {
		t.Error("unrelated var DECIDE_PROVIDER was stripped")
	}
}

// Real pi 0.80.3 output captured live (openrouter/deepseek/deepseek-v4-flash):
// a text-only run, a run with one bash tool call across two turns, and a
// model-error run (bogus model id; pi exits 0 — the events carry the error).
// The verbose per-delta message_update lines are elided except one, kept to
// pin that non-error updates are ignored; agent_end is kept to pin that its
// repeated messages are not double-counted.
const piPongTranscript = `{"type":"session","version":3,"id":"019f256c-bd40-75ab-9179-f74d156bf2fa","timestamp":"2026-07-03T00:41:51.168Z","cwd":"C:\\Users\\cfbra\\AppData\\Local\\Temp\\claude\\C--Users-cfbra-Projects-golbi-ai-decide\\8a137664-e9e0-412a-a8d7-4dcba48f25eb\\scratchpad\\pi-probes"}
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Reply with only the single word: pong"}],"timestamp":1783039311184}}
{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"ong","partial":{"role":"assistant","content":[{"type":"thinking","thinking":"The user asked me to reply with only the single word \"pong\".","thinkingSignature":"reasoning"},{"type":"text","text":"pong"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},"stopReason":"stop","timestamp":1783039311270,"responseId":"gen-1783039311-V8T7u0IMWqVGdM3wDymy","responseModel":"deepseek/deepseek-v4-flash-20260423"}},"message":{"role":"assistant","content":[{"type":"thinking","thinking":"The user asked me to reply with only the single word \"pong\".","thinkingSignature":"reasoning"},{"type":"text","text":"pong"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},"stopReason":"stop","timestamp":1783039311270,"responseId":"gen-1783039311-V8T7u0IMWqVGdM3wDymy","responseModel":"deepseek/deepseek-v4-flash-20260423"}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"The user asked me to reply with only the single word \"pong\".","thinkingSignature":"reasoning"},{"type":"text","text":"pong"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":1587,"output":18,"cacheRead":0,"cacheWrite":0,"reasoning":15,"totalTokens":1605,"cost":{"input":0.00015552600000000001,"output":0.000003528,"cacheRead":0,"cacheWrite":0,"total":0.00015905400000000003}},"stopReason":"stop","timestamp":1783039311270,"responseId":"gen-1783039311-V8T7u0IMWqVGdM3wDymy","responseModel":"deepseek/deepseek-v4-flash-20260423"}}
{"type":"turn_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"The user asked me to reply with only the single word \"pong\".","thinkingSignature":"reasoning"},{"type":"text","text":"pong"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":1587,"output":18,"cacheRead":0,"cacheWrite":0,"reasoning":15,"totalTokens":1605,"cost":{"input":0.00015552600000000001,"output":0.000003528,"cacheRead":0,"cacheWrite":0,"total":0.00015905400000000003}},"stopReason":"stop","timestamp":1783039311270,"responseId":"gen-1783039311-V8T7u0IMWqVGdM3wDymy","responseModel":"deepseek/deepseek-v4-flash-20260423"},"toolResults":[]}
{"type":"agent_end","messages":[{"role":"user","content":[{"type":"text","text":"Reply with only the single word: pong"}],"timestamp":1783039311184},{"role":"assistant","content":[{"type":"thinking","thinking":"The user asked me to reply with only the single word \"pong\".","thinkingSignature":"reasoning"},{"type":"text","text":"pong"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":1587,"output":18,"cacheRead":0,"cacheWrite":0,"reasoning":15,"totalTokens":1605,"cost":{"input":0.00015552600000000001,"output":0.000003528,"cacheRead":0,"cacheWrite":0,"total":0.00015905400000000003}},"stopReason":"stop","timestamp":1783039311270,"responseId":"gen-1783039311-V8T7u0IMWqVGdM3wDymy","responseModel":"deepseek/deepseek-v4-flash-20260423"}],"willRetry":false}`

const piToolTranscript = `{"type":"session","version":3,"id":"019f256d-4189-7c5c-a25e-09ba5f3f169a","timestamp":"2026-07-03T00:42:25.033Z","cwd":"C:\\Users\\cfbra\\AppData\\Local\\Temp\\claude\\C--Users-cfbra-Projects-golbi-ai-decide\\8a137664-e9e0-412a-a8d7-4dcba48f25eb\\scratchpad\\pi-probes\\workdir"}
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Create a file named marker.txt in the current directory containing exactly the word: flamingo. Then reply with only: done"}],"timestamp":1783039345048}}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"The user wants me to create a file named marker.txt with the word \"flamingo\" in the current directory.","thinkingSignature":"reasoning"},{"type":"toolCall","id":"call_00_T108QBl1vubc9tHukUbs9550","name":"bash","arguments":{"command":"echo \"flamingo\" > marker.txt"}}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":1604,"output":75,"cacheRead":0,"cacheWrite":0,"reasoning":24,"totalTokens":1679,"cost":{"input":0.000157192,"output":0.0000147,"cacheRead":0,"cacheWrite":0,"total":0.00017189200000000001}},"stopReason":"toolUse","timestamp":1783039345129,"responseId":"gen-1783039345-rzB3K6QwViGnOeq0Qd1t","responseModel":"deepseek/deepseek-v4-flash-20260423"}}
{"type":"tool_execution_start","toolCallId":"call_00_T108QBl1vubc9tHukUbs9550","toolName":"bash","args":{"command":"echo \"flamingo\" > marker.txt"}}
{"type":"tool_execution_update","toolCallId":"call_00_T108QBl1vubc9tHukUbs9550","toolName":"bash","args":{"command":"echo \"flamingo\" > marker.txt"},"partialResult":{"content":[]}}
{"type":"tool_execution_end","toolCallId":"call_00_T108QBl1vubc9tHukUbs9550","toolName":"bash","result":{"content":[{"type":"text","text":"(no output)"}]},"isError":false}
{"type":"message_end","message":{"role":"toolResult","toolCallId":"call_00_T108QBl1vubc9tHukUbs9550","toolName":"bash","content":[{"type":"text","text":"(no output)"}],"isError":false,"timestamp":1783039346613}}
{"type":"turn_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"The user wants me to create a file named marker.txt with the word \"flamingo\" in the current directory.","thinkingSignature":"reasoning"},{"type":"toolCall","id":"call_00_T108QBl1vubc9tHukUbs9550","name":"bash","arguments":{"command":"echo \"flamingo\" > marker.txt"}}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":1604,"output":75,"cacheRead":0,"cacheWrite":0,"reasoning":24,"totalTokens":1679,"cost":{"input":0.000157192,"output":0.0000147,"cacheRead":0,"cacheWrite":0,"total":0.00017189200000000001}},"stopReason":"toolUse","timestamp":1783039345129,"responseId":"gen-1783039345-rzB3K6QwViGnOeq0Qd1t","responseModel":"deepseek/deepseek-v4-flash-20260423"},"toolResults":[{"role":"toolResult","toolCallId":"call_00_T108QBl1vubc9tHukUbs9550","toolName":"bash","content":[{"type":"text","text":"(no output)"}],"isError":false,"timestamp":1783039346613}]}
{"type":"turn_start"}
{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"The file has been created. Now I need to reply with only \"done\".","thinkingSignature":"reasoning"},{"type":"text","text":"done"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":29,"output":18,"cacheRead":1664,"cacheWrite":0,"reasoning":16,"totalTokens":1711,"cost":{"input":0.000002842,"output":0.000003528,"cacheRead":0.00003328,"cacheWrite":0,"total":0.00003965}},"stopReason":"stop","timestamp":1783039346614,"responseId":"gen-1783039346-d91NyEfNu1AJLtKnzGtR","responseModel":"deepseek/deepseek-v4-flash-20260423"}}
{"type":"turn_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"The file has been created. Now I need to reply with only \"done\".","thinkingSignature":"reasoning"},{"type":"text","text":"done"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":29,"output":18,"cacheRead":1664,"cacheWrite":0,"reasoning":16,"totalTokens":1711,"cost":{"input":0.000002842,"output":0.000003528,"cacheRead":0.00003328,"cacheWrite":0,"total":0.00003965}},"stopReason":"stop","timestamp":1783039346614,"responseId":"gen-1783039346-d91NyEfNu1AJLtKnzGtR","responseModel":"deepseek/deepseek-v4-flash-20260423"},"toolResults":[]}
{"type":"agent_end","messages":[{"role":"user","content":[{"type":"text","text":"Create a file named marker.txt in the current directory containing exactly the word: flamingo. Then reply with only: done"}],"timestamp":1783039345048},{"role":"assistant","content":[{"type":"thinking","thinking":"The user wants me to create a file named marker.txt with the word \"flamingo\" in the current directory.","thinkingSignature":"reasoning"},{"type":"toolCall","id":"call_00_T108QBl1vubc9tHukUbs9550","name":"bash","arguments":{"command":"echo \"flamingo\" > marker.txt"}}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":1604,"output":75,"cacheRead":0,"cacheWrite":0,"reasoning":24,"totalTokens":1679,"cost":{"input":0.000157192,"output":0.0000147,"cacheRead":0,"cacheWrite":0,"total":0.00017189200000000001}},"stopReason":"toolUse","timestamp":1783039345129,"responseId":"gen-1783039345-rzB3K6QwViGnOeq0Qd1t","responseModel":"deepseek/deepseek-v4-flash-20260423"},{"role":"toolResult","toolCallId":"call_00_T108QBl1vubc9tHukUbs9550","toolName":"bash","content":[{"type":"text","text":"(no output)"}],"isError":false,"timestamp":1783039346613},{"role":"assistant","content":[{"type":"thinking","thinking":"The file has been created. Now I need to reply with only \"done\".","thinkingSignature":"reasoning"},{"type":"text","text":"done"}],"api":"openai-completions","provider":"openrouter","model":"deepseek/deepseek-v4-flash","usage":{"input":29,"output":18,"cacheRead":1664,"cacheWrite":0,"reasoning":16,"totalTokens":1711,"cost":{"input":0.000002842,"output":0.000003528,"cacheRead":0.00003328,"cacheWrite":0,"total":0.00003965}},"stopReason":"stop","timestamp":1783039346614,"responseId":"gen-1783039346-d91NyEfNu1AJLtKnzGtR","responseModel":"deepseek/deepseek-v4-flash-20260423"}],"willRetry":false}`

const piErrorTranscript = `{"type":"session","version":3,"id":"019f256d-cc81-79b2-b3fd-13a314db6c8c","timestamp":"2026-07-03T00:43:00.609Z","cwd":"C:\\Users\\cfbra\\AppData\\Local\\Temp\\claude\\C--Users-cfbra-Projects-golbi-ai-decide\\8a137664-e9e0-412a-a8d7-4dcba48f25eb\\scratchpad\\pi-probes"}
{"type":"agent_start"}
{"type":"turn_start"}
{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"Reply with only the single word: pong"}],"timestamp":1783039380624}}
{"type":"message_end","message":{"role":"assistant","content":[],"api":"openai-completions","provider":"openrouter","model":"totally/bogus-model-xyz","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},"stopReason":"error","timestamp":1783039380703,"errorMessage":"400: {\"message\":\"totally/bogus-model-xyz is not a valid model ID\",\"code\":400}"}}
{"type":"turn_end","message":{"role":"assistant","content":[],"api":"openai-completions","provider":"openrouter","model":"totally/bogus-model-xyz","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},"stopReason":"error","timestamp":1783039380703,"errorMessage":"400: {\"message\":\"totally/bogus-model-xyz is not a valid model ID\",\"code\":400}"},"toolResults":[]}
{"type":"agent_end","messages":[{"role":"user","content":[{"type":"text","text":"Reply with only the single word: pong"}],"timestamp":1783039380624},{"role":"assistant","content":[],"api":"openai-completions","provider":"openrouter","model":"totally/bogus-model-xyz","usage":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":0,"cost":{"input":0,"output":0,"cacheRead":0,"cacheWrite":0,"total":0}},"stopReason":"error","timestamp":1783039380703,"errorMessage":"400: {\"message\":\"totally/bogus-model-xyz is not a valid model ID\",\"code\":400}"}],"willRetry":false}`

func TestParsePiStream_TextOnly(t *testing.T) {
	res, err := parsePiStream(strings.NewReader(piPongTranscript), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q, want pong", res.FinalMessage)
	}
	if res.SessionID != "019f256c-bd40-75ab-9179-f74d156bf2fa" {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if len(res.ToolCalls) != 0 {
		t.Errorf("ToolCalls = %d, want 0", len(res.ToolCalls))
	}
	if res.Stats == nil || res.Stats.NumTurns != 1 {
		t.Fatalf("Stats = %+v, want 1 turn", res.Stats)
	}
	if res.Stats.Usage.InputTokens != 1587 || res.Stats.Usage.OutputTokens != 18 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
	if math.Abs(res.Stats.TotalCostUSD-0.000159054) > 1e-9 {
		t.Errorf("TotalCostUSD = %v", res.Stats.TotalCostUSD)
	}
}

func TestParsePiStream_ToolRun(t *testing.T) {
	var progress strings.Builder
	res, err := parsePiStream(strings.NewReader(piToolTranscript), &progress)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "done" {
		t.Errorf("FinalMessage = %q, want done (last message wins)", res.FinalMessage)
	}
	if len(res.ToolCalls) != 1 {
		t.Fatalf("ToolCalls = %d, want 1", len(res.ToolCalls))
	}
	tc := res.ToolCalls[0]
	if tc.Name != "bash" || tc.ResultErr {
		t.Errorf("ToolCall = %+v", tc)
	}
	if !strings.Contains(string(tc.Input), "marker.txt") {
		t.Errorf("tool Input = %s", string(tc.Input))
	}
	if tc.Result != "(no output)" {
		t.Errorf("tool Result = %q", tc.Result)
	}
	if res.Stats == nil || res.Stats.NumTurns != 2 {
		t.Fatalf("Stats = %+v, want 2 turns", res.Stats)
	}
	wantCost := 0.000171892 + 0.00003965
	if math.Abs(res.Stats.TotalCostUSD-wantCost) > 1e-9 {
		t.Errorf("TotalCostUSD = %v, want %v", res.Stats.TotalCostUSD, wantCost)
	}
	if res.Stats.Usage.InputTokens != 1604+29 || res.Stats.Usage.CacheReadInputTokens != 1664 {
		t.Errorf("Usage = %+v", res.Stats.Usage)
	}
	if !strings.Contains(progress.String(), "bash") {
		t.Errorf("progress trace missing tool name: %q", progress.String())
	}
}

func TestParsePiStream_ErrorRun(t *testing.T) {
	_, err := parsePiStream(strings.NewReader(piErrorTranscript), nil)
	if err == nil || !strings.Contains(err.Error(), "not a valid model ID") {
		t.Fatalf("want model error surfaced, got: %v", err)
	}
}

// TestParsePiStream_EmptyFinalMessageErrors: a clean stop (not the error /
// aborted case) that produced no assistant text is a successful-but-empty
// completion, surfaced as errCLIEmptyOutput. The empty check runs after pi's
// stop-reason judgment, so a genuine model error still surfaces as such.
func TestParsePiStream_EmptyFinalMessageErrors(t *testing.T) {
	in := `{"type":"session","id":"s1"}
{"type":"message_end","message":{"role":"assistant","content":[],"stopReason":"stop","usage":{"input":1,"output":0,"cost":{"total":0}}}}`
	_, err := parsePiStream(strings.NewReader(in), nil)
	if !errors.Is(err, errCLIEmptyOutput) {
		t.Fatalf("err = %v, want errCLIEmptyOutput", err)
	}
	if !strings.Contains(err.Error(), "pi agent") {
		t.Errorf("error should name the adapter: %v", err)
	}
}

func TestParsePiStream_SkipsNoise(t *testing.T) {
	in := "not json\n" + `{"type":"unknown_event","id":"ses_z"}` + "\n" + piPongTranscript
	res, err := parsePiStream(strings.NewReader(in), nil)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if res.FinalMessage != "pong" {
		t.Errorf("FinalMessage = %q", res.FinalMessage)
	}
	if res.SessionID != "019f256c-bd40-75ab-9179-f74d156bf2fa" {
		t.Errorf("SessionID = %q (the unknown event's id must not win)", res.SessionID)
	}
}
