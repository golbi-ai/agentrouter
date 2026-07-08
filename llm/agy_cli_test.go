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

// TestAgyBuildArgs_DefaultModel pins that an empty constructor model omits
// --model entirely, letting agy fall back to its own configured default.
// pkg/llm reads no environment variables for this — a caller-side override
// (e.g. decide's DECIDE_MODEL) is resolved by the caller and passed to
// NewAgyCLI explicitly, before buildArgs ever runs.
func TestAgyBuildArgs_DefaultModel(t *testing.T) {
	a := &agyCLI{model: ""}
	args := a.buildArgs("test")
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "--model") {
		t.Errorf("--model unexpectedly present when no model set; got: %s", joined)
	}
}

// TestAgyBuildArgs_ConstructorModel pins that the constructor's model, once
// set, is always passed through — agy has no per-call override (unlike the
// other agent-CLI adapters), so a caller resolving a model must do so before
// construction.
func TestAgyBuildArgs_ConstructorModel(t *testing.T) {
	a := &agyCLI{model: "explicit-model"}
	joined := strings.Join(a.buildArgs("test"), " ")
	if !strings.Contains(joined, "--model explicit-model") {
		t.Errorf("constructor model not applied; got: %s", joined)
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
