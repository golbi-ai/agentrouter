package llm

import (
	"strings"
	"sync"
)

// chanStream is the shared Stream implementation. A provider starts a
// producer goroutine that calls push for each text delta and finish exactly
// once with the terminal Response (or error). The consumer drives it
// through the Stream interface.
type chanStream struct {
	deltas chan string
	quit   chan struct{}
	once   sync.Once
	cancel func()

	cur string
	acc strings.Builder

	mu    sync.Mutex
	final Response
	err   error
}

// newChanStream returns a stream with a buffered delta channel. cancel is
// invoked by Close to abort the underlying request/subprocess; it may be
// nil.
func newChanStream(buffer int, cancel func()) *chanStream {
	return &chanStream{
		deltas: make(chan string, buffer),
		quit:   make(chan struct{}),
		cancel: cancel,
	}
}

// push enqueues a text delta. It unblocks if the consumer has called Close,
// so a producer goroutine never leaks on an abandoned stream.
func (s *chanStream) push(delta string) {
	if delta == "" {
		return
	}
	select {
	case s.deltas <- delta:
	case <-s.quit:
	}
}

// finish records the terminal result and closes the delta channel. The
// producer must call it exactly once, after its final push.
func (s *chanStream) finish(final Response, err error) {
	s.mu.Lock()
	s.final = final
	s.err = err
	s.mu.Unlock()
	close(s.deltas)
}

func (s *chanStream) Next() bool {
	d, ok := <-s.deltas
	if !ok {
		return false
	}
	s.cur = d
	s.acc.WriteString(d)
	return true
}

func (s *chanStream) Delta() string { return s.cur }

func (s *chanStream) Response() Response {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.final
	// A terminal Text set by the producer (e.g. the CLI result event) is
	// authoritative over possibly-backtracked partial deltas. Otherwise the
	// accumulated deltas (true incremental output) are the text.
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
