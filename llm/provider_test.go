package llm

import (
	"errors"
	"testing"
)

func TestTotalInputTokens(t *testing.T) {
	var nilStats *Stats
	if got := nilStats.TotalInputTokens(); got != 0 {
		t.Errorf("nil Stats TotalInputTokens = %d, want 0", got)
	}
	s := &Stats{InputTokens: 10, CacheCreationInputTokens: 100, CacheReadInputTokens: 1000}
	if got := s.TotalInputTokens(); got != 1110 {
		t.Errorf("TotalInputTokens = %d, want 1110", got)
	}
}

func TestNormalizeFinishReason(t *testing.T) {
	cases := map[string]string{
		"stop":          "stop",
		"end_turn":      "stop",
		"stop_sequence": "stop",
		"length":        "length",
		"max_tokens":    "length",
		"tool_use":      "",
		"":              "",
	}
	for in, want := range cases {
		if got := normalizeFinishReason(in); got != want {
			t.Errorf("normalizeFinishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChanStreamAccumulates(t *testing.T) {
	s := newChanStream(8, nil)
	go func() {
		s.push("foo")
		s.push("") // empty deltas are dropped
		s.push("bar")
		s.finish(Response{FinishReason: "stop", Stats: &Stats{OutputTokens: 2}}, nil)
	}()

	var got string
	for s.Next() {
		got += s.Delta()
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
	if got != "foobar" {
		t.Errorf("streamed deltas = %q, want %q", got, "foobar")
	}
	r := s.Response()
	if r.Text != "foobar" {
		t.Errorf("Response.Text = %q, want %q (accumulated deltas)", r.Text, "foobar")
	}
	if r.FinishReason != "stop" || r.Stats == nil || r.Stats.OutputTokens != 2 {
		t.Errorf("Response terminal fields not propagated: %+v", r)
	}
}

func TestChanStreamError(t *testing.T) {
	s := newChanStream(8, nil)
	go func() {
		s.push("x")
		s.finish(Response{}, errors.New("boom"))
	}()
	for s.Next() {
	}
	if s.Err() == nil {
		t.Fatal("Err = nil, want error")
	}
}

// When the producer sets a final Text (e.g. the CLI result event is
// authoritative over possibly-backtracked partial deltas), it wins over the
// accumulated deltas.
func TestChanStreamFinalTextWins(t *testing.T) {
	s := newChanStream(8, nil)
	go func() {
		s.push("par")
		s.finish(Response{Text: "corrected final"}, nil)
	}()
	for s.Next() {
	}
	if got := s.Response().Text; got != "corrected final" {
		t.Errorf("Response.Text = %q, want %q", got, "corrected final")
	}
}
