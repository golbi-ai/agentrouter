package llm

// This file is pkg/llm's provider facts table: the routing information a
// caller needs to select and invoke a supported backend, independent of any
// policy (menu presentation, ordering, credential persistence, ToS
// classification, resolution precedence) a caller layers on top of it. It is
// the pre-extraction (#261) counterpart of decide's own providerRegistry
// (internal/cli/llmrun.go) — decide consumes ProviderFacts by ID instead of
// hardcoding a second copy of each backend's binary name and kind.
//
// FACTS ONLY: no menu labels, no display ordering, no default-provider
// choice, no ToS/subscription prose, no pricing or plan concepts. Those are
// decide's policy judgments, not portable facts about the backend itself —
// see provider-registry-single-source-of-truth and
// pkg-llm-vendor-neutral-extraction-prep.

// ProviderKind classifies how a provider is invoked.
type ProviderKind int

const (
	// KindAgentCLI providers are driven by shelling out to an installed
	// agent CLI binary (BinaryName names it).
	KindAgentCLI ProviderKind = iota
	// KindHTTP providers call a vendor HTTP API directly; BinaryName is
	// empty for these.
	KindHTTP
)

func (k ProviderKind) String() string {
	switch k {
	case KindAgentCLI:
		return "agent-cli"
	case KindHTTP:
		return "http"
	default:
		return "unknown"
	}
}

// AuthMechanism classifies how a provider authenticates — a routing fact
// (what credential path the provider code takes), not a policy judgment
// about subscriptions, ToS notices, or billing.
type AuthMechanism int

const (
	// AuthOwnCLILogin: the provider authenticates entirely through its own
	// CLI's credential store (a subscription login, or the CLI's own
	// separately-configured API key). The caller never supplies or injects
	// a credential.
	AuthOwnCLILogin AuthMechanism = iota
	// AuthCallerAPIKey: the caller must supply an API key at construction;
	// the provider has no credential store of its own.
	AuthCallerAPIKey
	// AuthEither: the provider can run under its own credential store, or
	// be driven by a caller-supplied API key routed in at construction
	// (e.g. opencode's WithOpencodeBridgeKey).
	AuthEither
)

func (a AuthMechanism) String() string {
	switch a {
	case AuthOwnCLILogin:
		return "own-cli-login"
	case AuthCallerAPIKey:
		return "caller-api-key"
	case AuthEither:
		return "either"
	default:
		return "unknown"
	}
}

// ModelResolution classifies how a provider arrives at a model id when the
// caller passes no explicit per-call model — a routing fact about resolution
// behavior, not the concrete default value. Concrete per-backend default
// model ids are either a pkg/llm-internal implementation detail (unexported,
// e.g. the claude CLI's package default) or a decide policy choice (e.g. the
// Anthropic/Gemini HTTP fallback ids in internal/cli/llmrun.go) — neither
// belongs in this facts table (decide-model-env-var-override,
// byo-key-model-resolution-per-backend, pkg-llm-vendor-neutral-extraction-prep).
type ModelResolution int

const (
	// ModelResolutionPackageDefault: the provider has its own package-level
	// default model and applies AGENTROUTER_MODEL/DECIDE_MODEL through the
	// shared resolver, printing the once-per-process override notice.
	// Claude is the only provider with this behavior.
	ModelResolutionPackageDefault ModelResolution = iota
	// ModelResolutionCLIDefault: the provider has no package-level default;
	// an empty resolved model defers to the underlying CLI's own configured
	// default. AGENTROUTER_MODEL/DECIDE_MODEL still apply through the
	// shared resolver, silently (no notice).
	ModelResolutionCLIDefault
	// ModelResolutionCallerRequired: the provider has no internal default
	// and does not read the model env vars itself; the constructor requires
	// an already-resolved model id from the caller.
	ModelResolutionCallerRequired
)

func (m ModelResolution) String() string {
	switch m {
	case ModelResolutionPackageDefault:
		return "package-default"
	case ModelResolutionCLIDefault:
		return "cli-default"
	case ModelResolutionCallerRequired:
		return "caller-required"
	default:
		return "unknown"
	}
}

// ProviderFact is one row of routing facts about a backend pkg/llm supports
// built in.
type ProviderFact struct {
	// ID is the stable, canonical provider identifier — the map key in
	// ProviderFacts and the value callers key their own tables on.
	ID string
	// BinaryName is the agent-CLI binary probed on PATH and spawned via
	// exec.Command; empty for KindHTTP providers.
	BinaryName string
	Kind       ProviderKind
	Auth       AuthMechanism
	// ModelResolution describes how the provider's constructor arrives at a
	// model id when called with an empty explicit model.
	ModelResolution ModelResolution
}

// ProviderFacts is the stable-ID-keyed table of every backend pkg/llm
// supports built in: the seven agent CLIs (claude, opencode, codex, cursor,
// pi, kiro, agy) and the three HTTP providers (anthropic, openai, gemini).
// IDs match the canonical names decide's own providerRegistry uses; alias
// spellings (e.g. "antigravity" for agy, "cursor-agent" for cursor,
// "kiro-cli" for kiro) are a decide menu concern and are not duplicated
// here.
//
// # Constructor mapping
//
// Construction is deliberately NOT part of this table: per-provider
// constructors have genuinely heterogeneous signatures, and building a
// caller (which credential source, which model fallback, which error text)
// is policy that belongs with the caller, not the library. The mapping from
// ID to constructor, for reference:
//
//	claude     NewClaudeCLI(model string) Provider
//	opencode   NewOpencodeCLI(model string, opts ...OpencodeOption) Provider
//	codex      NewCodexCLI(model string) Provider
//	cursor     NewCursorCLI(model string) Provider
//	pi         NewPiCLI(model string) Provider
//	kiro       NewKiroCLI(model string) Provider
//	agy        NewAgyCLI(model string) Provider
//	anthropic  NewAnthropic(apiKey, model string) (Provider, error)
//	openai     NewOpenAI(baseURL, apiKey, model string, opts ...OpenAIOption) (Provider, error)
//	gemini     NewGemini(apiKey, model string) (Provider, error)
var ProviderFacts = map[string]ProviderFact{
	"claude": {
		ID:              "claude",
		BinaryName:      "claude",
		Kind:            KindAgentCLI,
		Auth:            AuthOwnCLILogin,
		ModelResolution: ModelResolutionPackageDefault,
	},
	"opencode": {
		ID:              "opencode",
		BinaryName:      "opencode",
		Kind:            KindAgentCLI,
		Auth:            AuthEither,
		ModelResolution: ModelResolutionCLIDefault,
	},
	"codex": {
		ID:              "codex",
		BinaryName:      "codex",
		Kind:            KindAgentCLI,
		Auth:            AuthOwnCLILogin,
		ModelResolution: ModelResolutionCLIDefault,
	},
	"cursor": {
		ID:              "cursor",
		BinaryName:      "cursor-agent",
		Kind:            KindAgentCLI,
		Auth:            AuthOwnCLILogin,
		ModelResolution: ModelResolutionCLIDefault,
	},
	"pi": {
		ID:              "pi",
		BinaryName:      "pi",
		Kind:            KindAgentCLI,
		Auth:            AuthOwnCLILogin,
		ModelResolution: ModelResolutionCLIDefault,
	},
	"kiro": {
		ID:              "kiro",
		BinaryName:      "kiro-cli",
		Kind:            KindAgentCLI,
		Auth:            AuthOwnCLILogin,
		ModelResolution: ModelResolutionCLIDefault,
	},
	"agy": {
		ID:              "agy",
		BinaryName:      "agy",
		Kind:            KindAgentCLI,
		Auth:            AuthOwnCLILogin,
		ModelResolution: ModelResolutionCLIDefault,
	},
	"anthropic": {
		ID:              "anthropic",
		Kind:            KindHTTP,
		Auth:            AuthCallerAPIKey,
		ModelResolution: ModelResolutionCallerRequired,
	},
	"openai": {
		ID:              "openai",
		Kind:            KindHTTP,
		Auth:            AuthCallerAPIKey,
		ModelResolution: ModelResolutionCallerRequired,
	},
	"gemini": {
		ID:              "gemini",
		Kind:            KindHTTP,
		Auth:            AuthCallerAPIKey,
		ModelResolution: ModelResolutionCallerRequired,
	},
}
