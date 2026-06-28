package llm

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

// EnvProvider is the environment variable that selects which backend
// provides propagate's agentic Runner. Default is "claude"; any other
// value is rejected with a hard error listing valid agent-CLI backends
// and the opencode bridge as future options.
//
// DECIDE_PROVIDER is propagate-scoped (not global). Review, curate,
// and coherence use pkg/llm providers (Completer/Streamer) which are
// selected by their own call-site logic, not this env var. Making
// DECIDE_PROVIDER global would collide with pkg/llm's provider
// selection and is deferred to a future decision if needed.
const EnvProvider = "DECIDE_PROVIDER"

// providerDefault is the provider name used when DECIDE_PROVIDER is
// unset or empty.
const providerDefault = "claude"

// providerNotice ensures the DECIDE_PROVIDER stderr notice prints once
// per process, matching the DECIDE_MODEL precedence pattern.
var providerNotice sync.Once

// ResolveProvider returns the provider name to use for propagate's
// agentic Runner: the DECIDE_PROVIDER env var when set, else
// providerDefault. When the env var drives the choice, a one-line
// notice is printed to stderr (once per process) so operator-aware
// overrides are never silent.
func ResolveProvider() string {
	if p := os.Getenv(EnvProvider); p != "" {
		providerNotice.Do(func() {
			fmt.Fprintf(os.Stderr, "notice: using provider %q from DECIDE_PROVIDER (default %s)\n", p, providerDefault)
		})
		return p
	}
	return providerDefault
}

// NewRunner returns a Runner for the named provider, or an error if
// the provider does not implement the agentic Runner contract. Only
// "claude" satisfies the contract today; HTTP-only providers
// (anthropic, openai) and unrecognized values produce a hard error
// with guidance on how to resolve it.
//
// Callers that resolve via ResolveProvider should use this instead of
// constructing ClaudeAgentRunner{} directly — the capability check
// ensures the selected provider supports headless agentic invocation
// with the tool-using CLI subprocess model propagate requires.
func NewRunner(provider string) (Runner, error) {
	switch strings.ToLower(provider) {
	case "claude":
		return ClaudeAgentRunner{}, nil
	default:
		return nil, fmt.Errorf(
			"DECIDE_PROVIDER=%q is not an agent-CLI backend and cannot run propagate. "+
				"Set DECIDE_PROVIDER=claude or install an agent-CLI bridge (opencode bridge planned). "+
				"HTTP-only providers (anthropic, openai) implement Completer/Streamer, not the agentic Runner contract propagate requires. "+
				"See docs/design-provider-runner-contract.md for the Runner contract.",
			provider,
		)
	}
}
