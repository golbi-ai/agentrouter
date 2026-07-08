package llm

// FakeRunner is a deterministic Runner for tests. It records the
// last AgentOpts the caller passed and returns a pre-configured
// response (or error). Lives in a non-_test.go file so consumers
// in other packages — propagate tests, in particular, and any
// external module that needs to stub the Runner seam — can
// construct it directly.
//
// FakeRunner is a supported, documented part of the public API, not
// an internal test leftover: it is the intended way for a caller
// (inside or outside this module) to exercise Runner-dependent code
// without spawning a real claude subprocess. Construct it, set
// Response or Err, pass it wherever a Runner is expected, and
// optionally inspect CalledWith afterward.
//
// Per test-claude-boundary-strategy, this is the substitute used in
// place of the real claude subprocess in tests. Real subprocess
// invocation is exercised separately by the integration tests under
// test-claude-integration-exception. See propagate-agent-test-injection
// for why this type deliberately ships in the production binary
// instead of living in a _test.go file.
type FakeRunner struct {
	// Response is returned by Run when Err is nil.
	Response *AgentResult

	// Err, when non-nil, is returned from Run instead of Response.
	Err error

	// CalledWith captures the most recent options the caller passed
	// to Run. Empty until Run is invoked at least once.
	CalledWith AgentOpts
}

// Run implements Runner. Records opts on the receiver, then returns
// the configured response or error.
func (f *FakeRunner) Run(opts AgentOpts) (*AgentResult, error) {
	f.CalledWith = opts
	if f.Err != nil {
		return nil, f.Err
	}
	return f.Response, nil
}
