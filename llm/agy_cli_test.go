package llm

import (
	"strings"
	"testing"
)

func TestAgyBuildArgs(t *testing.T) {
	a := &agyCLI{model: "gemini-2.5-flash"}
	args := a.buildArgs("hello world")
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--print hello world",
		"--model gemini-2.5-flash",
		"--dangerously-skip-permissions",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("agy buildArgs missing %q in: %s", want, joined)
		}
	}
}

func TestAgyBuildArgs_DefaultModel(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "")
	a := &agyCLI{model: ""}
	args := a.buildArgs("test")
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "--model") {
		t.Errorf("--model unexpectedly present when no model set; got: %s", joined)
	}
}

func TestAgyBuildArgs_EnvModelOverride(t *testing.T) {
	t.Setenv(EnvModelAgentRouter, "")
	t.Setenv(EnvModel, "gemini-2.5-pro")
	a := &agyCLI{model: ""}
	joined := strings.Join(a.buildArgs("test"), " ")
	if !strings.Contains(joined, "--model gemini-2.5-pro") {
		t.Errorf("env-var model not applied; got: %s", joined)
	}

	a.model = "explicit-model"
	joined = strings.Join(a.buildArgs("test"), " ")
	if !strings.Contains(joined, "--model explicit-model") {
		t.Errorf("explicit model should beat env var; got: %s", joined)
	}
}

// TestAgyBuildArgs_AgentRouterModelOverride pins that AGENTROUTER_MODEL wins
// over DECIDE_MODEL when both are set (#261 Phase 0 env-var neutralization).
func TestAgyBuildArgs_AgentRouterModelOverride(t *testing.T) {
	t.Setenv(EnvModel, "gemini-2.5-pro")
	t.Setenv(EnvModelAgentRouter, "gemini-3.5-flash")
	a := &agyCLI{model: ""}
	joined := strings.Join(a.buildArgs("test"), " ")
	if !strings.Contains(joined, "--model gemini-3.5-flash") {
		t.Errorf("AGENTROUTER_MODEL not applied; got: %s", joined)
	}
	if strings.Contains(joined, "gemini-2.5-pro") {
		t.Errorf("DECIDE_MODEL should not win when AGENTROUTER_MODEL is set; got: %s", joined)
	}
}

func TestFlattenRequest(t *testing.T) {
	req := Request{
		System: "You are helpful.",
		Messages: []Message{
			{Role: RoleUser, Content: "hello"},
			{Role: RoleAssistant, Content: "hi there"},
			{Role: RoleUser, Content: "how are you"},
		},
	}
	prompt := flattenRequest(req)
	if !strings.Contains(prompt, "You are helpful.") {
		t.Error("system not in prompt")
	}
	if !strings.Contains(prompt, "Assistant: hi there") {
		t.Error("assistant role not labeled")
	}
	if !strings.Contains(prompt, "User: hello") {
		t.Error("user role not labeled")
	}
}

func TestFlattenRequest_SystemOnly(t *testing.T) {
	req := Request{
		System:   "sys",
		Messages: []Message{{Role: RoleUser, Content: "q"}},
	}
	prompt := flattenRequest(req)
	if !strings.HasPrefix(prompt, "sys\n\nUser: q") {
		t.Errorf("unexpected prompt: %q", prompt)
	}
}

func TestCombinePrompts(t *testing.T) {
	if got := combinePrompts("sys", "user"); got != "sys\n\nuser" {
		t.Errorf("combinePrompts with system = %q", got)
	}
	if got := combinePrompts("", "user"); got != "user" {
		t.Errorf("combinePrompts without system = %q", got)
	}
}

func TestAgyEnv_stripsKnownVars(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "secret")
	t.Setenv("GOOGLE_API_KEY", "secret")
	t.Setenv("DECIDE_PROVIDER", "agy")
	env := agyEnv()
	for _, kv := range env {
		if strings.HasPrefix(kv, "GEMINI_API_KEY=") || strings.HasPrefix(kv, "GOOGLE_API_KEY=") {
			t.Errorf("agyEnv leaked %q", kv)
		}
	}
	found := false
	for _, kv := range env {
		if kv == "DECIDE_PROVIDER=agy" {
			found = true
			break
		}
	}
	if !found {
		t.Error("agyEnv stripped non-Google var DECIDE_PROVIDER")
	}
}
