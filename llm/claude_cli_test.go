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

// A long single-turn generation spans several assistant messages; the CLI's
// result field carries only the last of them. The assembler must keep every
// message, distinguish same-message rewrites from new messages by message id,
// and prefer the assembled text over the result text.
func TestStreamAssemblerMultiMessage(t *testing.T) {
	a := &streamAssembler{}

	if chunk, replace := a.apply("m1", "Hello"); chunk != "Hello" || replace {
		t.Fatalf("first event: chunk=%q replace=%v", chunk, replace)
	}
	if chunk, replace := a.apply("m1", "Hello world"); chunk != " world" || replace {
		t.Fatalf("same-message extension: chunk=%q replace=%v", chunk, replace)
	}
	// New message id: the prior message is retained, the new text appends.
	if chunk, replace := a.apply("m2", ", and more"); chunk != ", and more" || replace {
		t.Fatalf("new message: chunk=%q replace=%v", chunk, replace)
	}
	if got := a.text(); got != "Hello world, and more" {
		t.Fatalf("assembled text = %q", got)
	}
	// The result field holds only the last message; assembled text wins.
	if got := a.finalText(", and more"); got != "Hello world, and more" {
		t.Fatalf("finalText = %q", got)
	}
}

func TestStreamAssemblerSameMessageRewriteReplaces(t *testing.T) {
	a := &streamAssembler{}
	a.apply("m1", "first message")
	a.apply("m2", "draft answer")
	chunk, replace := a.apply("m2", "rewritten answer")
	if !replace {
		t.Fatal("same-id non-prefix re-emission must be a replacement")
	}
	// Replace chunks carry the full streamed text, so completed messages survive.
	if chunk != "first messagerewritten answer" {
		t.Fatalf("replacement chunk = %q", chunk)
	}
	if got := a.text(); got != "first messagerewritten answer" {
		t.Fatalf("assembled text = %q", got)
	}
}

func TestStreamAssemblerIDLessEvents(t *testing.T) {
	a := &streamAssembler{}
	// Id-less accumulated emissions (older CLIs) extend in place.
	if chunk, replace := a.apply("", "par"); chunk != "par" || replace {
		t.Fatalf("first id-less: chunk=%q replace=%v", chunk, replace)
	}
	if chunk, replace := a.apply("", "partial"); chunk != "tial" || replace {
		t.Fatalf("id-less extension: chunk=%q replace=%v", chunk, replace)
	}
	// An id-less event that does not extend the text starts a new segment
	// rather than discarding what came before.
	if chunk, replace := a.apply("", "next message"); chunk != "next message" || replace {
		t.Fatalf("id-less new segment: chunk=%q replace=%v", chunk, replace)
	}
	if got := a.text(); got != "partialnext message" {
		t.Fatalf("assembled text = %q", got)
	}
}

func TestStreamAssemblerFinalTextFallsBackToResult(t *testing.T) {
	a := &streamAssembler{}
	if got := a.finalText("  result only  "); got != "result only" {
		t.Fatalf("finalText fallback = %q", got)
	}
	a.apply("m1", "   ")
	if got := a.finalText("result"); got != "result" {
		t.Fatalf("whitespace-only assistant text must fall back: %q", got)
	}
}
