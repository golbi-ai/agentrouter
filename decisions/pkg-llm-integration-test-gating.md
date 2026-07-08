---
id: pkg-llm-integration-test-gating
type: decision
governs:
    - llm/**
status: current
confidence: high
source: legacy
decision: |
    pkg/llm integration tests are gated behind //go:build integration and never run in the default suite. Each test skips when its precondition is absent (per-provider credential or binary check). HTTP 429 from upstream is treated as a skip, not a failure — rate limits on shared free-tier models are environmental, not code defects.
rationale: |
    Extends test-claude-integration-exception from internal/claude to pkg/llm. Integration tests are black-box (package llm_test) and add one real round-trip per provider to validate wire-format structs against actual CLI and API behavior — the class of schema drift that unit tests over httptest cannot catch. Per-provider preconditions allow partial runs when only some credentials are present. HTTP 429 on free models is an upstream environmental condition: the request, auth, and parse paths are exercised before the rate-limit response surfaces, so skipping keeps CI green without masking real defects.
alternatives_rejected:
    - option: Run pkg/llm integration tests unconditionally in go test ./...
      reason: |
        Slow, non-deterministic, credential-dependent, and unavailable in offline or CI environments. Same rationale as test-claude-integration-exception for internal/claude.
    - option: Use an OpenRouter keyless path for the Anthropic provider integration test
      reason: |
        OpenRouter returns 401 without a key even for free models; the Anthropic provider uses the Anthropic Messages API format, which is distinct from OpenAI-compatible. There is no shared keyless endpoint.
    - option: Gate on a single DECIDE_INTEGRATION env var (matching internal/claude)
      reason: |
        Each pkg/llm provider has a different credential requirement; a single gate would either run all providers (failing when only one key is present) or none. Per-provider precondition checks are more granular and allow partial runs in environments where only some credentials exist.
    - option: Treat HTTP 429 as a test failure
      reason: |
        Free shared models are frequently rate-limited upstream. A 429 is an environmental condition; the request, auth, and parse paths are still exercised before it surfaces. Failing on 429 makes CI non-deterministic without indicating a code defect.
triggers_review_if: |
    A new provider is added that requires a different precondition strategy (e.g. a local model with no credentials), or CI is configured to run integration tests as a gated step.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Gemini integration test gate uses DECIDE_GEMINI_API_KEY (and DECIDE_GEMINI_MODEL). The 2026-06-28 check argued the DECIDE_ prefix is reserved for runtime-behavior overrides (project-env-var-override, decide-model-env-var-override) and that credentials should use provider-native names (GEMINI_API_KEY / GOOGLE_API_KEY), matching ANTHROPIC_API_KEY / OPENROUTER_API_KEY. Shipped code diverged from that recommendation — flag for human review before release.
patterns:
    - //go:build integration build tag on pkg/llm integration test files
    - Black-box test package (package llm_test) exercising the public Provider interface
    - t.Skip with a reason when the per-provider precondition is not met
    - skipIfRateLimited helper converting HTTP 429 / rate-limit errors into t.Skip
    - OPENROUTER_API_KEY and OPENROUTER_FREE_MODEL env vars for the OpenAI-compatible test
    - OpenRouter model selection for the OpenAI-compatible test is owned by openrouter-integration-model-selection
    - ANTHROPIC_API_KEY env var for the Anthropic test
    - DECIDE_GEMINI_API_KEY (and optional DECIDE_GEMINI_MODEL, default gemini-3.1-flash-lite) for the Gemini test — see gaps_identified on the naming caveat
    - claude binary PATH check for ClaudeCLI test
antipatterns:
    - pkg/llm integration tests running unconditionally under go test ./...
    - Sharing API key environment variables between providers (each checks its own)
    - Anthropic integration test using the OpenRouter endpoint or borrowing an OpenAI-compatible key
    - Integration tests in an internal test package (package llm) that expose unexported types
    - Treating HTTP 429 as a test failure in free-tier provider integration tests
---

Integration tests live in `pkg/llm/integration_test.go` under `package llm_test`.

Run with: `go test -tags integration ./pkg/llm/`

Default `go test ./...` never executes them, matching the contract established by `test-claude-integration-exception` for `internal/claude`.

## Per-provider preconditions

| Provider | Precondition | Notes |
|---|---|---|
| ClaudeCLI | `claude` binary in `$PATH` | runs the `claude` binary via pkg/llm, which checks for it |
| OpenAI-compatible | `OPENROUTER_API_KEY` set | model selection per `openrouter-integration-model-selection`; override via `OPENROUTER_FREE_MODEL` |
| Anthropic | `ANTHROPIC_API_KEY` set | no free-model equivalent; all Messages API calls require a paid key |
| Gemini | `DECIDE_GEMINI_API_KEY` set | model via `DECIDE_GEMINI_MODEL`, default `gemini-3.1-flash-lite` (cheapest current-generation stable id; the test exercises the wire protocol, not model quality); env-var naming flagged in gaps_identified (provider-native `GEMINI_API_KEY` was the check's recommendation) |

## Rate-limit (HTTP 429) handling

`skipIfRateLimited` converts any error whose message contains `429` or `rate-limit` into `t.Skip`. The OpenAI-compatible test selects its model per `openrouter-integration-model-selection` (a curated instruct `:free` list tried with per-model rate-limit fallback); `skipIfRateLimited` remains the backstop for when every curated model is rate-limited.

For reliable (non-skipping) OpenAI-compatible validation, point `OPENROUTER_FREE_MODEL` at a paid model or use an OpenRouter key with credits.
