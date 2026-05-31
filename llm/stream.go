package llm

import (
	"strings"
	"sync"
)

// chanStream is the shared Stream implementation. A provider starts a producer
// goroutine that calls push (append) or replace (full rewrite) for each event
// and finish exactly once with the terminal Response (or error). The consumer
// drives it through the Stream interface.
type chanStream struct {
	chunks chan Chunk
	quit   chan struct{}
	once   sync.Once
	cancel func()

	cur Chunk
	acc strings.Builder

	mu    sync.Mutex
	final Response
	err   error
}

// newChanStream returns a stream with a buffered chunk channel. cancel is
// invoked by Close to abort the underlying request/subprocess; it may be nil.
func newChanStream(buffer int, cancel func()) *chanStream {
	return &chanStream{
		chunks: make(chan Chunk, buffer),
		quit:   make(chan struct{}),
		cancel: cancel,
	}
}

// push enqueues an append chunk (incremental text).
func (s *chanStream) push(text string) { s.send(Chunk{Text: text}) }

// replace enqueues a replacement chunk: text is the full content so far.
func (s *chanStream) replace(text string) { s.send(Chunk{Text: text, Replace: true}) }

// send enqueues a chunk, unblocking if the consumer has called Close so a
// producer goroutine never leaks on an abandoned stream. Empty append chunks
// are dropped; replace chunks always go through (a rewrite to empty is valid).
func (s *chanStream) send(c Chunk) {
	if c.Text == "" && !c.Replace {
		return
	}
	select {
	case s.chunks <- c:
	case <-s.quit:
	}
}

// finish records the terminal result and closes the channel. The producer must
// call it exactly once, after its final push/replace.
func (s *chanStream) finish(final Response, err error) {
	s.mu.Lock()
	s.final = final
	s.err = err
	s.mu.Unlock()
	close(s.chunks)
}

func (s *chanStream) Next() bool {
	c, ok := <-s.chunks
	if !ok {
		return false
	}
	s.cur = c
	if c.Replace {
		s.acc.Reset()
	}
	s.acc.WriteString(c.Text)
	return true
}

func (s *chanStream) Chunk() Chunk { return s.cur }

func (s *chanStream) Response() Response {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.final
	// A terminal Text set by the producer (e.g. the CLI result event) is
	// authoritative; otherwise the accumulated chunk text is the output.
	if r.Text == "" {
		r.Text = s.acc.String()
	}
	return r
}

func (s *chanStream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (s *chanStream) Close() error {
	s.once.Do(func() {
		if s.cancel != nil {
			s.cancel()
		}
		close(s.quit)
	})
	return nil
}
