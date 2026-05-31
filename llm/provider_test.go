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
		"stop":           "stop",
		"end_turn":       "stop",
		"stop_sequence":  "stop",
		"length":         "length",
		"max_tokens":     "length",
		"tool_use":       "tool_use",       // unrecognized: passed through
		"content_filter": "content_filter", // unrecognized: passed through
		"":               "",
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
		s.push("") // empty appends are dropped
		s.push("bar")
		s.finish(Response{FinishReason: "stop", Stats: &Stats{OutputTokens: 2}}, nil)
	}()

	var got string
	for s.Next() {
		got += s.Chunk().Text
	}
	if err := s.Err(); err != nil {
		t.Fatalf("Err = %v, want nil", err)
	}
	if got != "foobar" {
		t.Errorf("streamed text = %q, want %q", got, "foobar")
	}
	r := s.Response()
	if r.Text != "foobar" {
		t.Errorf("Response.Text = %q, want %q", r.Text, "foobar")
	}
	if r.FinishReason != "stop" || r.Stats == nil || r.Stats.OutputTokens != 2 {
		t.Errorf("Response terminal fields not propagated: %+v", r)
	}
}

// A Replace chunk resets accumulated text (the CLI rewrites mid-stream).
func TestChanStreamReplace(t *testing.T) {
	s := newChanStream(8, nil)
	go func() {
		s.push("hel")
		s.replace("hello world") // backtrack: full rewrite
		s.push("!")
		s.finish(Response{}, nil)
	}()

	var got string
	for s.Next() {
		c := s.Chunk()
		if c.Replace {
			got = c.Text
		} else {
			got += c.Text
		}
	}
	if got != "hello world!" {
		t.Errorf("reconstructed text = %q, want %q", got, "hello world!")
	}
	if r := s.Response().Text; r != "hello world!" {
		t.Errorf("Response.Text = %q, want %q", r, "hello world!")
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

// A terminal Text set by the producer wins over accumulated chunk text.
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
