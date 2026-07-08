---
id: pkg-llm-caching-contract
type: decision
governs:
    - llm/**
status: current
confidence: high
source: legacy
decision: |
    Caching is always-on for the four providers with transparent server-side caching —
    Anthropic (top-level automatic cache_control, no per-block breakpoints), OpenAI-compatible
    (automatic prefix caching), ClaudeCLI (stable prefix System + prior messages written to a
    temp file via --system-prompt-file; final message on stdin), and Gemini (implicit zero-config
    server-side prefix caching, default-on for 2.5+ models above per-model minimum token
    thresholds) — with no per-request flag. Gemini sends no caching directives on the wire; hits
    report via cachedContentTokenCount surfaced as CacheReadInputTokens, a subset of the prompt
    count with no subtraction. Explicit resource-based Gemini context caching stays rejected as
    unneeded. ClaudeCLI subprocess cancellation is via caller context with no hardcoded timeout.
    Prime-then-fanout is a caller contract, not provider-enforced singleflight.
rationale: |
    Always-on with no per-request flag is consistent with pkg-llm-provider-architecture's "provider-specific tuning at construction time, not on Request." Cache management is provider-internal and invisible to callers, aligned with the stateless-message-list contract in pkg-llm-api-surface.

    Anthropic's top-level automatic cache_control delegates breakpoint placement and advancement to the server. Per-block cache_control must NOT be set alongside automatic: matching-TTL makes automatic a no-op; mismatched TTL returns 400.

    ClaudeCLI's --system-prompt-file split is empirically required. The CLI collapses all stdin content into one block; Anthropic caches at block boundaries, so only the system prompt is a separately-cacheable block. Verified: two calls with the same ~11.6K-token stdin prefix but different one-line suffixes each wrote 11938 cache_creation tokens (cache_read 0); a stable --system-prompt-file with a varying final message read ~11.7K cached tokens on the second call. The temp-file form is also required because the stable prefix can exceed OS command-line length limits.

    Gemini now joins always-on: Google shipped implicit zero-config prefix caching, default-on for 2.5+ models, so there is finally an honest transparent-cache row to add rather than an "unsupported" note. The provider still sends nothing on the wire — implicit caching needs no directives — and hits surface through cachedContentTokenCount mapped to CacheReadInputTokens without subtraction, matching the OpenAI-compatible cached_tokens and codex cached_input_tokens subset convention (InputTokens stays the full prompt count; cached is billed cheaper within it). Anthropic remains the lone additive-style provider, whose input_tokens excludes cached. Explicit resource-based context caching stays rejected: implicit caching makes its create/reference lifecycle permanently unnecessary.

    ClaudeCLI subprocess cancellation is the caller's responsibility via context — no hardcoded cliTimeout. This is consistent with the API providers; internal/claude Opts.Timeout was always only an error-message string, not a deadline.

    Both Complete and Stream apply the full isolation flag set. BuildArgs is a pure function of Opts, so setting isolation on pkg/llm's Opts does not affect internal/chat callers.
alternatives_rejected:
    - option: Per-request cache flag or CacheControl field on Request
      reason: |
        Violates pkg-llm-provider-architecture's "provider-specific tuning at construction time" principle and leaks Anthropic-specific semantics into the neutral interface. OpenAI-compatible auto-caching has no per-request flag to expose.
    - option: PrimeSession or WarmCache method on provider interface
      reason: |
        Exposes provider-internal state management as a required API contract. No design that emerged for this package had stateful session semantics at the interface level; transparent priming (cold call writes, warm call reads from cache) achieves the same result without a two-phase call requirement.
    - option: Provider-level singleflight to enforce prime-before-fanout
      reason: |
        Couples the library to concurrency management that callers understand better in context. Concurrent cold calls are wasteful but not incorrect for any provider; blocking them in the provider produces latency surprises callers cannot observe or control.
    - option: Silent cold-call fallback on ClaudeCLI session error
      reason: |
        Historical — applies to the session-fork initial design. In the stateless design every call is cold by construction; fallback semantics do not arise.
    - option: Library-side logging for cache hits and misses
      reason: |
        Couples pkg/llm to a logger interface, conflicting with its minimal-dependency posture. Stats fields are the observable signal; callers that want cache telemetry read them.
    - option: ClaudeCLI session map (sha256 prefix-hash → session-id, mutex-protected, 5-min lazy TTL) with fork-for-Complete and resume-for-Stream
      reason: |
        Initial design. Replaced when --system-prompt-file was found to enable Anthropic server-side cache hits across separate cold invocations without managing local session state. The stateless design eliminates the Complete/Stream session-keying asymmetry and the cross-provider primer-response divergence (forked sessions carried the primer reply in context; API providers did not).
    - option: Per-block cache_control on Anthropic requests
      reason: |
        Incompatible with top-level automatic cache_control. A per-block breakpoint with the same TTL makes automatic a no-op; a different TTL returns 400. Manual placement is also fragile as conversation grows — automatic handles block advancement.
    - option: Hardcoded subprocess timeout (cliTimeout) for ClaudeCLI
      reason: |
        Removed. Per-call deadline is the caller's responsibility via context, consistent with API providers. A caller without a deadline lets the subprocess run to natural completion; callers with time budgets attach a context with deadline or cancel.
    - option: Implement explicit Gemini context caching (create cachedContent, reference by name) to honor the "always-on" framing
      reason: |
        Requires a stateful create/get/reference lifecycle that contradicts the provider-internal, stateless caching model the package commits to. Now moot: Gemini's implicit zero-config caching covers the transparent case with no lifecycle at all; explicit named-cache control could still be added later behind a construction-time option if a consumer needs it.
triggers_review_if: |
    A new Anthropic model changes the minimum cacheable token threshold or the automatic cache_control behavior; ClaudeCLI --system-prompt-file behavior changes such that byte-stable content no longer yields cache hits across invocations; Gemini's implicit caching behavior or minimum token thresholds change, or a consumer requires explicit Gemini context caching (named resource); or a consumer requires per-provider cache control.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - stripThinkTags semantics (return text before open tag on unterminated blocks, applied to OpenAI Complete output only) are implemented but have no formal decision coverage. Low risk — candidate for capture.
    - HTTP timeout strategy (transport-level dial/TLS/response-header timeouts vs Client.Timeout) is implemented but has no formal decision coverage. Low risk — candidate for capture.
    - pkg/llm API stability declaration (v0 marker) is concrete but tracked under pkg-llm-public-placement gap, not yet a standalone decision.
    - 'may conflict with pkg-llm-provider-architecture (untouchable here): its current-state prose still states Gemini has no transparent prefix caching / explicit lifecycle only, which this implicit-caching support reverses — flag for a follow-up repoint.'
    - Stats.TotalInputTokens() sums Input+CacheCreation+CacheRead — accurate for Anthropic (additive) but double-counts the cached subset for the subset-style providers (OpenAI, codex, and now Gemini). Its only consumer is a display string; flagged as out-of-scope follow-up.
patterns:
    - Anthropic provider setting top-level automatic cache_control on the request (no per-block breakpoints)
    - Consecutive same-role messages merged into one Anthropic messages entry with multiple content blocks before API call
    - ClaudeCLI stable prefix (System + all messages except last) written to temp file, passed via --system-prompt-file
    - ClaudeCLI varying tail (last message) sent on stdin
    - Minimal constant system prompt substituted when stable prefix is empty (suppresses Claude Code default dynamic preamble)
    - Temp file removed after cmd.Wait (Stream) or process exit (Complete)
    - ClaudeCLI applying --strict-mcp-config, --disable-slash-commands, --tools empty, --setting-sources project,local on both Complete and Stream
    - ClaudeCLI subprocess cancellation via caller context; no hardcoded timeout
    - Gemini provider sending no caching directives (no cache_control, no cachedContent reference), relying on implicit server-side caching
    - Gemini cachedContentTokenCount mapped to Stats.CacheReadInputTokens as a subset of the prompt count, no subtraction
    - Stats.CacheCreationInputTokens and Stats.CacheReadInputTokens as separate observable fields
    - modelUsage array summed for Stats population (not top-level usage field)
antipatterns:
    - CacheControl, UseCache, or cache-related field on Request or Message structs
    - PrimeSession, WarmCache, or ContinueSession method on Completer or Streamer interface
    - ClaudeCLI session map, fork operation, resume operation, or lazy TTL eviction
    - Log statements inside pkg/llm for cache hit or miss events
    - Passing isolation flags through BuildArgs (would affect internal/chat callers; set on pkg/llm's own Opts instead)
    - Setting per-block cache_control on Anthropic requests alongside automatic cache_control
    - Sending a cachedContent resource reference (explicit lifecycle) from the Gemini provider
    - Subtracting Gemini cachedContentTokenCount from InputTokens or treating it as additive rather than a reported subset
    - Using Client.Timeout for streaming providers (truncates SSE streams; use transport-level dial/TLS/response-header timeouts)
    - Summing top-level usage field instead of modelUsage array for ClaudeCLI stats
    - Hardcoded subprocess timeout for ClaudeCLI
---

## ClaudeCLI caching mechanism

The stable prefix contains `Request.System` concatenated with all `Request.Messages` except the last, flattened to text. This content is written to a temp file and passed via `--system-prompt-file`, replacing the Claude Code default system prompt (which includes dynamic `cwd`, git status, env, memory, and `CLAUDE.md` content that would bust cross-invocation caching). Replacing rather than appending is required for byte stability.

When `Request.System` is empty and there are no prior messages, a minimal constant string is substituted so the dynamic default is always suppressed. A single-message request uses only this fallback; the user message goes on stdin as the varying tail.

**Fidelity tradeoff:** because the stable prefix goes into the system prompt, a multi-turn history is rendered as flattened system context rather than discrete `user`/`assistant` turns. This is acceptable for the zero-config fallback provider. Callers needing exact turn structure should use an API provider.

The temp file is removed after `cmd.Wait` returns (Stream) or after the blocking call completes (Complete). The file path is opaque to caching — Anthropic's cache key is on content, not path.

## Anthropic direct provider

Consecutive same-role messages are merged into one `messages` entry with multiple content blocks before the API call. Callers still send `[]Message{{Role: "user", Content: A}, {Role: "user", Content: B}}`; the provider merges these so each original turn occupies a distinct block and the prefix boundary is stable across requests that extend the same prefix.

Minimum cacheable length (1024/2048/4096 tokens by model) produces a silent no-op below threshold — `CacheCreationInputTokens = 0` is the observable signal for a cache miss or below-threshold no-op; the library does not distinguish these cases. TTL is 5 minutes refreshed on use. Cost is 1.25× write and 0.1× read; always-on is near-free for any prefix reused even once.

## Gemini (implicit server-side caching)

Google ships implicit (zero-config) prefix caching, default-on for Gemini 2.5+ models, subject to per-model minimum token thresholds (values vary by model and revision — consult Google's caching doc rather than this file; live-verified on gemini-3.5-flash, where a second call sharing an ~8K-token prefix read 4,079 cached tokens). The provider sends no caching directives — no `cache_control`, no `cachedContent` resource reference. Cache hits report via `usageMetadata.cachedContentTokenCount`, a subset of `promptTokenCount`, mapped to `Stats.CacheReadInputTokens` with no subtraction (`InputTokens` stays the full `promptTokenCount`). This mirrors the OpenAI-compatible `cached_tokens` and codex `cached_input_tokens` subset conventions; Anthropic remains the lone additive-style provider (its `input_tokens` excludes cached).

Explicit resource-based context caching (create a `cachedContent` object, reference by name) stays rejected: implicit caching makes its lifecycle unnecessary. It could return later as a construction-time option if a consumer needs named-cache control.

## Stats and observability

`Stats.CacheCreationInputTokens` and `Stats.CacheReadInputTokens` are the exclusive cache observability surface; the library does not log or warn on cache hits or misses. For ClaudeCLI, the `modelUsage` array is summed rather than the top-level `usage` field, consistent with `review-stats-model-usage-sums`.

## Additional implementation notes

`stripThinkTags`: on an unterminated `<think>` block, the function returns the text *before* the open tag (real content), not the reasoning that follows it. Applies to OpenAI Complete output only; Stream deltas are left raw.

HTTP timeouts: the package uses a package-local `http.Client` with Transport-level `DialContext`, TLS-handshake, and response-header timeouts. `http.Client.Timeout` is not used because it covers the full body read and would truncate SSE streams. Per-request cancellation is via caller context.
