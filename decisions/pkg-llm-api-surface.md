---
id: pkg-llm-api-surface
type: decision
governs:
    - llm/**
status: current
confidence: high
source: legacy
decision: |
    pkg/llm's neutral API surface: Request{System, Messages, MaxTokens, Temperature, Cwd}; Message{Role, Content}; Response{Text, FinishReason, Stats}; Stats with input/output/cache token counts, DurationMS, and CostUSD; Chunk{Text string, Replace bool} as the streaming unit. System is a dedicated string field. Temperature is an optional pointer (nil = provider default) honored by the HTTP providers and ignored by the CLI-backed ones, which expose no sampling flag. Cwd is the CLI-backed subprocess working directory — empty inherits the process CWD, and HTTP providers ignore it. Multi-turn is a stateless message list. FinishReason is empty only when the provider reported nothing; otherwise stop/length or the raw provider string.
rationale: |
    System as a dedicated field (not a Message with Role="system") lets each provider place it natively: Anthropic exposes a top-level system parameter; OpenAI-compatible injects it as the first message with role "system". A single placement convention avoids ambiguity about whether a system-role message in Messages duplicates or conflicts with a top-level system field.

    FinishReason is included so callers can detect truncation — the review pipeline produces XML output and must know if MaxTokens was hit before the closing tag. Passing through the raw provider string for unrecognized reasons (tool_use, content_filter, etc.) preserves information; empty string is reserved for "provider reported nothing." Stats carries per-token breakdown per review-stats-model-usage-sums: cache-read tokens are billed at a different rate, so they are tracked separately. CostUSD is provider-returned and best-effort; no pricing table is maintained. Multi-turn is a stateless message list portable across providers; ClaudeCLI's session-resume is a provider-internal optimization invisible to callers. Cwd lives on Request rather than at construction because it varies per call under the MCP server (see llm-subprocess-cwd-threading); it is a no-op for HTTP providers, which resolve nothing against a working directory.

    Temperature lives on Request, not at construction, because it is a universal per-call sampling parameter meaningful uniformly across every provider — unlike route_provider or reasoning effort, which are provider-specific and stay construction-time options per pkg-llm-provider-architecture. It follows the Stats pointer idiom: nil means unset (provider default) and is omitted from the wire; a set pointer (including a pointer to 0) is sent. Per-call placement is load-bearing because pkg/review receives an injected Completer and cannot reconstruct a temperature-0 provider — the only way it can pin determinism is per-call on Request (see review-temperature-zero-determinism). CLI-backed providers ignore it because none expose a sampling flag, an accept-but-don't-enforce posture consistent with how MaxTokens is already ignored there.

    Chunk.Replace bool exists because ClaudeCLI emits accumulated text that can rewrite mid-stream (Replace=true means Text is the full replacement; Replace=false means append). API providers always append. This matches decide-hub's existing delta/replace streaming model so decide-hub can adopt pkg/llm without regression. Response.Text remains the final authoritative text regardless of streaming behavior.
alternatives_rejected:
    - option: System message as first entry in Messages with Role="system"
      reason: |
        Ambiguous when Messages already contains a system-role entry. Each provider would need its own logic to extract it; the neutral contract would not be self-describing.
    - option: No FinishReason field
      reason: |
        Callers that produce structured output (XML, JSON) must detect truncation. Without FinishReason, they must infer truncation from incomplete content, which is fragile.
    - option: Stats as value (not pointer)
      reason: |
        Some providers or call sites may not populate stats (e.g. a stub provider in tests). A nil pointer is unambiguously "not available"; a zero-value Stats struct is indistinguishable from a provider that returned zero tokens.
    - option: Session/conversation ID on Request for multi-turn
      reason: |
        Session IDs are provider-specific (ClaudeCLI has them; Anthropic does not use a session ID in the stateless Messages API). The stateless message-list model works uniformly across all three providers.
    - option: CostUSD computed from a per-model pricing table in pkg/llm
      reason: |
        A pricing table goes stale as providers update rates and add models. Zero-when-unreported is the documented best-effort contract; callers that need accurate cost must use a provider that reports it.
    - option: Delta() string as the per-iteration streaming method
      reason: |
        ClaudeCLI emits accumulated (not incremental) text and can rewrite mid-stream. A plain delta string cannot express replacement without out-of-band signaling. Chunk{Text, Replace bool} makes the contract explicit and matches decide-hub's existing streaming model.
    - option: FinishReason empty string for unrecognized provider values
      reason: |
        Callers cannot distinguish "provider reported nothing" from "provider reported something we don't recognize." Passing through the raw value preserves information; empty is reserved exclusively for the not-reported case.
    - option: Thread the working directory at provider construction instead of on Request
      reason: |
        The directory varies per call under the MCP server (different per-call dir targets); a construction-time value would force a new provider per call. Request.Cwd keeps one provider serving many directories.
    - option: Temperature as a construction-time functional option (like route_provider)
      reason: |
        Temperature is a universal per-call sampling parameter, not provider-specific tuning; and pkg/review's injected Completer cannot reconstruct a temperature-0 provider, so review could not pin determinism without a per-call field. Distinguished from the rejected per-request CacheControl field (pkg-llm-caching-contract): cache control is a stateful provider-internal concern, temperature is stateless and uniform.
triggers_review_if: |
    A provider is added that cannot represent System as a dedicated field (e.g., a local model that only supports a flat prompt string), or the Stats fields need to distinguish per-provider billing dimensions beyond cache-read/cache-write.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Request.Cwd extends the neutral-Request contract that pkg-llm-provider-architecture restricts (what lives on Request vs. construction-time options); that record may want a refresh naming the new field.
    - Request.Cwd changes where the ClaudeCLI resolves project/local --setting-sources tiers, an area pkg-llm-caching-contract's ClaudeCLI settings/isolation coverage overlaps.
    - Request.Temperature is a second per-call field added to the neutral Request; pkg-llm-provider-architecture's construction-time-tuning principle (untouchable here) still governs provider-specific knobs (route_provider, reasoning) and is not weakened — only universal sampling is admitted per-call. That record's patterns/antipatterns may want a refresh noting the exception.
patterns:
    - Request.System as a string field separate from Messages
    - Request.Cwd as the CLI-backed-provider subprocess working directory; empty inherits process CWD; HTTP providers ignore it
    - Request.Temperature as an optional *float64; nil omits it from the wire; HTTP providers honor it, CLI-backed providers ignore it
    - Response.FinishReason as string (stop/length or raw provider value; empty only when not reported)
    - Response.Stats as *Stats pointer
    - Stats with CacheCreationInputTokens and CacheReadInputTokens fields
    - Stream.Chunk() returning Chunk{Text string, Replace bool}
    - Stream.Response() returning the terminal Response with Stats after iteration
    - Messages slice holding user/assistant turns only
    - CostUSD zero when provider does not report it (best-effort)
    - Chunk.Replace=true when ClaudeCLI rewrites accumulated text mid-stream
antipatterns:
    - 'System prompt as Message{Role: system} in the Messages slice'
    - No FinishReason on Response
    - Stats as inline value type on Response
    - Model string field on Request
    - Session ID or provider handle on Request
    - An HTTP provider applying Request.Cwd instead of ignoring it
    - Temperature as a value (not pointer) on Request, losing the nil-means-default distinction
    - A set Request.Temperature emitted on the wire by a CLI-backed provider that has no sampling flag
    - Stats summing cache-read and input tokens into a single InputTokens field
    - Hardcoded per-model pricing table in pkg/llm to compute CostUSD
    - Delta() string on Stream (removed; use Chunk())
    - FinishReason empty string as sentinel for unrecognized provider reason
mechanical_checks:
    - description: Stats struct without CacheReadInputTokens field
      regex: type Stats struct \{[^}]*\bCacheReadInputTokens\b
      severity: aligns
      files: llm/**/*.go
    - description: Delta() method on Stream interface (should be Chunk())
      regex: Delta\(\) string
      severity: contradicts
      files: llm/**/*.go
---

The Stream interface follows a pull model (caller calls Next in a loop) rather than a channel or callback model. This avoids goroutine leaks when callers stop consuming early and keeps the API synchronous from the caller's perspective.

`Response()` on a Stream is only valid after `Next()` returns false (end of stream). Calling it mid-stream returns nil. This matches standard iterator conventions.

## Request.Cwd

`Cwd` is the working directory for CLI-backed provider subprocesses (ClaudeCLI, opencode, other agent CLIs); it is applied as the subprocess `cmd.Dir`. Empty means inherit the process CWD — the prior behavior, unchanged for every existing caller. HTTP providers (Anthropic direct, OpenAI-compatible) ignore it because they resolve nothing against a working directory. See `llm-subprocess-cwd-threading` for why MCP-reachable callers pin the target repo root and CLI-only callers pass empty.

## Request.Temperature

`Temperature` is an optional `*float64` sampling control. Nil means the provider default and is omitted from the wire entirely; a non-nil pointer (including a pointer to `0`) is serialized. The HTTP providers honor it: Anthropic and OpenAI-compatible set a top-level `temperature`, Gemini sets `generationConfig.temperature` (created when MaxTokens>0 OR Temperature!=nil, so a MaxTokens-only request is byte-identical to before). The CLI-backed providers (ClaudeCLI, opencode, codex, cursor, pi, kiro, agy) expose no sampling flag and ignore it, sampling at the vendor default — an accept-but-don't-enforce posture matching how they already ignore MaxTokens. Placement on Request (not a construction-time option) is required by pkg/review's injected-Completer model; see `review-temperature-zero-determinism`.

## Chunk replace semantics

`Chunk.Replace=false` means append `Text` to accumulated content. `Chunk.Replace=true` means `Text` is the complete replacement for all accumulated content so far.

API providers (Anthropic direct, OpenAI-compatible) always emit incremental deltas — `Replace` is always false. ClaudeCLI emits per-message accumulated text, and a long turn may span several assistant messages. The ClaudeCLI provider tracks message identity when emitting Chunks: extending the current message emits the suffix as an append; a re-emission of the same message with rewritten text emits `Replace=true` carrying the full accumulated turn (completed messages plus the rewrite); a new message appends its text as a fresh segment, so earlier messages are never dropped. See `claude-stream-json-turn-assembly` for the assembly rule shared with the batch path.

`Response().Text` is always the final authoritative full text regardless of how Chunk events were emitted during streaming.

## Stats best-effort semantics

Stats fields are best-effort and zero when the provider does not report them:

| Field | ClaudeCLI | Anthropic direct | OpenAI-compatible |
|---|---|---|---|
| DurationMS | time.Since around request | time.Since around request | time.Since around request |
| CostUSD | CLI total_cost_usd | always zero (not reported) | usage.cost if present (OpenRouter yes; vanilla OpenAI may omit) |
| CacheReadInputTokens | from usage | from usage | from usage if present |
