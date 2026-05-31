package llm

import "testing"

func TestFlatten(t *testing.T) {
	if got := flatten([]Message{{RoleUser, "just this"}}); got != "just this" {
		t.Errorf("single-message flatten = %q, want %q", got, "just this")
	}
	got := flatten([]Message{{RoleUser, "hi"}, {RoleAssistant, "hello"}, {RoleUser, "bye"}})
	want := "User: hi\n\nAssistant: hello\n\nUser: bye"
	if got != want {
		t.Errorf("multi-message flatten = %q, want %q", got, want)
	}
}

func TestSplit(t *testing.T) {
	// Fan-out shape: stable prefix (System + corpus) becomes the cached system
	// prompt; the trailing diff is the variable tail.
	sys, tail := split(Request{
		System:   "instructions",
		Messages: []Message{{RoleUser, "corpus"}, {RoleUser, "diff"}},
	})
	if sys != "instructions\n\ncorpus" {
		t.Errorf("system = %q, want %q", sys, "instructions\n\ncorpus")
	}
	if tail != "diff" {
		t.Errorf("tail = %q, want %q", tail, "diff")
	}

	// Two fan-out requests sharing a prefix produce identical system content
	// (so the CLI's prompt cache hits) and distinct tails.
	a, ta := split(Request{Messages: []Message{{RoleUser, "corpus"}, {RoleUser, "batch A"}}})
	b, tb := split(Request{Messages: []Message{{RoleUser, "corpus"}, {RoleUser, "batch B"}}})
	if a != b {
		t.Errorf("shared-prefix requests produced different system prompts: %q vs %q", a, b)
	}
	if ta == tb {
		t.Error("distinct tails collapsed")
	}

	// Single message, no system: falls back to the default so the Claude Code
	// default system prompt is still suppressed.
	sys, tail = split(Request{Messages: []Message{{RoleUser, "just ask"}}})
	if sys != cliDefaultSystem {
		t.Errorf("empty-system single message: system = %q, want default", sys)
	}
	if tail != "just ask" {
		t.Errorf("tail = %q, want %q", tail, "just ask")
	}
}
