---
id: pkg-llm-provider-architecture
type: decision
governs:
    - llm/**
status: current
confidence: high
source: legacy
decision: |
    The LLM provider layer exposes two orthogonal contracts — blocking completion and streaming — with built-in implementations covering the zero-config CLI, the direct Anthropic API, OpenAI-compatible backends, and the Gemini Generative Language API. Concrete types are unexported; the public surface is the interfaces, value types, and per-provider constructors. One provider instance equals one model plus one backend; model is not a per-request field.
rationale: |
    Separating Completer from Streamer keeps each interface minimal: callers that only need blocking completions do not depend on streaming machinery, and vice versa. The built-in providers cover the primary use cases: ClaudeCLI requires no API key (zero-config default, consistent with cli-implementation-stack); Anthropic provides the Messages API directly for latency-sensitive or rate-limit-managed callers; OpenAI-compatible covers Ollama, OpenRouter, DeepSeek, vLLM, and any Chat Completions endpoint; Gemini targets Google's Generate Content API with native systemInstruction placement. Model per provider instance (not per request) reflects that a model string is only meaningful paired with its backend; multi-model workflows hold multiple provider instances.

    Per-provider constructors (NewClaudeCLI, NewAnthropic, NewOpenAI, NewGemini) replaced a shared ProviderConfig + NewProvider switch: ProviderConfig was a junk-drawer struct each provider used a subset of, and callers branch on their own loaded config anyway — explicit constructors with required args make required params visible at compile time. Gemini is implemented against its native Generate Content API rather than routed through NewOpenAI with a fixed Gemini base URL: the native wire keeps full fidelity over the caching lifecycle, finish-reason codes, and streaming that the OpenAI-compatibility shim narrows, for modest extra wire code. Unexported concrete types mean the public surface is exactly the interfaces and constructors; callers cannot type-assert to backend-specific structs. Provider-specific tuning (OpenRouter route_provider, reasoning effort, strip-think-tags) lives in functional options at construction time, not on the neutral Request. Raw net/http with hand-written request/response structs for Anthropic, OpenAI-compatible, and Gemini — no SDK module dependency, consistent with mcp-library-selection and store-yaml-parsing-library.
alternatives_rejected:
    - option: Single Provider interface with an IsStreaming() flag or streaming-optional method
      reason: |
        Forces every provider to implement streaming even when the caller only needs blocking completions. Inflates the interface surface and creates stub implementations.
    - option: Model field on Request (neutral per-request model selection)
      reason: |
        A model string without backend context is ambiguous. Per-request model selection requires the provider to validate or switch backends mid-call, which is provider-specific logic that cannot be expressed neutrally.
    - option: Use official Anthropic Go SDK or OpenAI Go client
      reason: |
        SDK module dependencies add version-coupling overhead for API surfaces that are small enough to hand-write. The SDK approach was explicitly rejected in cli-implementation-stack for the same reason. raw net/http is sufficient and consistent with the no-unnecessary-deps posture.
    - option: Route Gemini through NewOpenAI with a fixed Gemini base URL (its OpenAI-compatible endpoint)
      reason: |
        The compatibility shim narrows caching, finish-reason, and streaming fidelity; a native Generate Content implementation keeps full control of Gemini's wire format for modest extra code, consistent with the hand-written-structs posture.
    - option: Use the official Google Gen AI Go SDK for the Gemini provider
      reason: |
        Same posture as the Anthropic/OpenAI SDK rejection — the Generate Content surface this provider uses is small enough to hand-write against generativelanguage.googleapis.com with the shared httpClient, avoiding a new module dependency.
    - option: Single monolithic LLM interface with all capabilities
      reason: |
        Callers that only want completions would depend on streaming types they never use. The two-interface split follows the interface segregation principle: callers depend only on the methods they actually call.
    - option: Shared ProviderConfig struct + NewProvider(config) switch
      reason: |
        ProviderConfig becomes a junk-drawer struct each provider uses a subset of, and NewProvider must switch on type to parcel fields back out. Callers branch on their own loaded config anyway, so explicit per-provider constructors with required args are cleaner and make required params visible at compile time.
triggers_review_if: |
    A fifth provider backend is needed that does not fit the Completer/Streamer split (e.g., a batch API), or decide-hub needs multi-model within a single provider instance.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - normalizeFinishReason gained Gemini's STOP/MAX_TOKENS codes — extends the Response.FinishReason normalization contract owned by pkg-llm-api-surface (untouchable here).
    - Gemini's implicit zero-config server-side prefix caching joins the always-on model of pkg-llm-caching-contract (untouchable here); hits surface via cachedContentTokenCount mapped to CacheReadInputTokens as a subset of the prompt count.
    - TestIntegrationGemini gates on DECIDE_GEMINI_API_KEY rather than the DECIDE_INTEGRATION=1 sentinel of test-claude-integration-exception (untouchable here); also extends pkg-llm-integration-test-gating to a new provider.
patterns:
    - Per-provider constructors returning Provider interface (NewClaudeCLI, NewAnthropic, NewOpenAI, NewGemini)
    - Unexported concrete types (claudeCLI, anthropic, openAI, gemini)
    - Separate Completer and Streamer interface implementations
    - ClaudeCLI provider wrapping exec.Command
    - Anthropic provider using raw net/http with hand-written structs
    - OpenAI-compatible provider targeting Chat Completions endpoint
    - Gemini provider using raw net/http against the native Generate Content API (generativelanguage.googleapis.com)
    - Functional options for provider-specific knobs (WithRouteProvider, WithReasoningEffort, WithStripThinkTags)
    - Provider-specific options at construction time, not on Request
    - NewClaudeCLI constructed with empty model string at call sites (delegates model resolution to pkg/llm via DECIDE_MODEL or DefaultModel)
antipatterns:
    - Model string field on Request struct
    - Single interface combining Complete and Stream methods
    - Import of github.com/anthropics/anthropic-sdk-go in pkg/llm
    - Import of github.com/openai/openai-go in pkg/llm
    - Routing Gemini through the OpenAI-compatible constructor instead of a native implementation
    - Import of a Google Gen AI SDK (generative-ai-go / google.golang.org/genai) in pkg/llm
    - Per-call backend switching inside a single provider instance
    - Backend-specific fields (route_provider, reasoning) on neutral Request
    - Shared ProviderConfig + NewProvider constructor switch
    - Exported concrete provider types
    - Passing claude.DefaultModel explicitly to NewClaudeCLI at call sites in internal/cli (prevents DECIDE_MODEL env var from taking effect)
mechanical_checks:
    - description: Anthropic or OpenAI SDK import inside pkg/llm
      regex: '"github\.com/(anthropics|openai)/'
      severity: contradicts
      files: llm/**/*.go
    - description: Google Gemini SDK import inside pkg/llm (provider must use raw net/http)
      regex: generative-ai-go|google\.golang\.org/genai
      severity: contradicts
      files: llm/**/*.go
---

The four providers are not interchangeable — they differ in auth mechanism, rate-limit behavior, and caching semantics. Callers choose a provider at construction time for a specific model and backend; runtime provider selection is out of scope for v1.

## Constructor signatures

```go
func NewClaudeCLI(model string) Provider                                          // model="" defers to DECIDE_MODEL env var then DefaultModel; no error
func NewAnthropic(apiKey, model string) (Provider, error)
func NewOpenAI(baseURL, apiKey, model string, opts ...OpenAIOption) (Provider, error)
func NewGemini(apiKey, model string) (Provider, error)                            // generativelanguage.googleapis.com; no functional options in v1
```

OpenAI functional options: `WithRouteProvider(string)`, `WithReasoningEffort(string)`, `WithStripThinkTags(bool)`.

ClaudeCLI delegates auth to the installed claude binary (no API key required). When `model` is empty, model selection follows the `decide-model-env-var-override` resolution hierarchy: `DECIDE_MODEL` env var, then `DefaultModel`. Anthropic, OpenAI-compatible, and Gemini are for callers — primarily decide-hub — that manage API keys directly; each requires both an API key and a model at construction.

Gemini takes its key and model at construction (both required) and exposes no functional options in v1 — thinking-model output handling is structural, not opt-in; see `gemini-thinking-output-passthrough`. Its caching posture (implicit, server-side prefix caching, always-on) is covered by `pkg-llm-caching-contract`.
