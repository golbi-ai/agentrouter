package llm

// FakeRunner is a deterministic Runner for tests. It records the
// last AgentOpts the caller passed and returns a pre-configured
// response (or error). Lives in a non-_test.go file so consumers
// in other packages — propagate tests, in particular — can
// construct it directly.
//
// Per test-claude-boundary-strategy, this is the substitute used in
// place of the real claude subprocess in tests. Real subprocess
// invocation is exercised separately by the integration tests under
// test-claude-integration-exception.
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
