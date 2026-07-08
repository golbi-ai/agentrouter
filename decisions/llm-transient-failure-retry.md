---
id: llm-transient-failure-retry
type: decision
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    Transient failures on pkg/llm's LLM calls retry under one shared bounded policy: a small
    fixed attempt budget with exponential backoff and jitter, retries living inside the
    caller's existing time budget (no fresh deadlines) and surfaced to stderr. It covers the
    HTTP providers' Complete and pre-stream requests and every agent-CLI batch completion
    through their shared spawn seam. Classification is narrow and default-permanent — only
    recognized throttling / overload / shared-store-contention signatures plus the no-output
    and empty-success sentinels retry; timeouts, truncation, parse/validation failures, 4xx,
    transport errors, and unrecognized failures never do. Retry counts split by class:
    recognized transient signatures use the full budget, but the empty-success sentinel is
    capped at a single probe because a success-shaped empty is near-deterministic. In-flight
    streaming bodies and multi-turn agentic runs are never replayed.
rationale: |
    This deliberately splits from subprocess-spawn-failure-retry on a different axis: that
    rule governs deterministic CI-gate subprocesses where a non-zero exit is the semantic
    result and is never retried, whereas a throttled claude CLI also exits non-zero yet is
    infrastructure noise, so LLM calls classify on error content, not spawn-vs-exit. Jitter
    keeps a batch pool's cells from re-colliding in lockstep. Narrow, default-permanent
    classification honors the transient-vs-terminal-billing ambiguity of the no-output
    sentinel — a two-retry bound is exactly that sentinel's retry-then-check-credits advice,
    and a genuine billing failure just fails again cheaply rather than looping forever. The
    empty-success sentinel is capped at one probe rather than the full budget because a
    success-shaped empty is near-deterministic — one probe separates a transient blip from a
    permanent empty result and matches Gemini's safety-block one-probe bound; more attempts
    only loop against a permanent condition. Extending the same seam to all agent-CLI batch
    completions gives the six non-claude adapters parity: without it, a single transient 429
    during a concurrency-4 map-reduce fan-out fails the whole command. Streaming and agentic
    runs are excluded because replaying a mid-stream or multi-turn run — one that may already
    have mutated the workspace — is not the transparent operation that re-issuing a
    single-shot prompt is. Retries are visible (matching the LLM-correction-loop convention,
    not the silent CI-gate round) and fixed constants rather than env or construction
    options, per building the simple thing until a tuning need appears.
alternatives_rejected:
    - option: Retry any failure, including a real non-zero exit or 4xx
      reason: Masks a genuine result — a permanent billing failure or a client error — and can loop forever against a failure that will never succeed.
    - option: Keep the empty-success sentinel on the full shared batch budget
      reason: A success-shaped empty is near-deterministic; extra probes only loop against a permanent empty. One probe matches Gemini's safety-block bound and the binding spec.
    - option: Silent single retry round like the CI-gate helper
      reason: Hides that the provider needed a second attempt; visible retries match the codebase's other LLM-correction loops.
    - option: DECIDE_-prefixed env knobs or construction-time options for attempts/backoff
      reason: No tuning need exists yet; fixed constants are simpler, and construction options are where tunability would land if a driver appears.
    - option: A batching / concurrency abstraction in the neutral Provider interface
      reason: Over-engineering — no driver for per-provider pool sizes today; a Concurrency() hint would get its own decision when 429-aware admission is actually needed.
    - option: Honor Retry-After uncapped
      reason: A server hint could park a call outside the shared per-call time budget; it is honored but capped.
    - option: Serialize every agent CLI's spawn to prevent shared-store contention instead of retrying it
      reason: Only claude has the observed fixed-name-temp startup race (claude-spawn-serialization-gate); the other adapters' shared-store (sqlite) contention surfaces as a database-locked/busy error the retry catches, so serializing them is speculative throughput cost with no evidence.
    - option: Give the agent-CLI seam its own single-round retry distinct from the shared budget
      reason: Divergence with no justification; the seam reuses the same fixed attempt budget and jittered backoff as claude and HTTP so there is one policy, not three (the empty-success cap is a per-sentinel bound inside that one policy, not a separate mechanism).
triggers_review_if: |
    A recognized-transient class needs widening or narrowing (a new throttling signature, or
    a signature found to be terminal), retries are observed to overrun the shared per-call
    time budget, or a per-provider concurrency/pool-size need emerges that would justify a
    Provider-interface tuning surface the fixed constants deliberately avoid.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Retry now wraps the Run/RunJSON entry points ([[claude-run-json-stats-api]]) and acts on the ErrNoOutput sentinel ([[claude-cli-error-surfacing]], [[mcp-llm-tool-error-recourse]]) before it reaches downstream recourse — bounded, so the sentinel's caller-agnostic contract is preserved.
    - remotestore-phase1-scope rejected retries as premature for its own client (internal/store/remotestore.go); this adds them for the pkg/llm provider clients — same topic, different client, neither contradicts nor duplicates.
    - The agent-CLI seam retries the empty-success sentinel defined by [[empty-output-as-provider-error]] on batch paths only, and caps it at a single probe (not the full transient budget); agentic Run paths surface it without replay.
    - Adding sqlite database-locked/busy to the transient signatures is the recorded non-extension of [[claude-spawn-serialization-gate]] (untouchable) — the gate stays claude-only and the retry is the mitigation for the peers' shared-store contention.
patterns:
    - One shared retry helper wrapping every provider HTTP Do call site
    - Run/RunJSON routed through a retrying wrapper over the raw invocation
    - Agent-CLI batch completions routed through the shared single-shot retry seam; agentic runs through a single-attempt policy
    - Bounded attempt budget with exponential backoff and per-attempt jitter
    - Empty-success sentinel capped at a single probe retry while recognized transient signatures keep the full budget
    - Retry sleeps aborting when the caller's context ends (no fresh deadline)
    - Retry-After honored for both delta-seconds and HTTP-date forms, capped below the time budget
    - Retried HTTP attempts refreshing the request body via GetBody so the final response is intact
    - Agent-CLI retry rebuilding the command and its stdin per attempt (an exec.Cmd and its Reader are single-use)
    - Each retry attempt surfaced to stderr with attempt count, delay, and truncated cause
    - Narrow default-permanent transient classification against recognized signatures plus the no-output and empty-success sentinels
antipatterns:
    - Retrying a timeout, truncation, parse/validation failure, 4xx, or unrecognized error
    - Retrying the empty-success sentinel under the full transient budget instead of the single-probe cap
    - Retrying an in-flight streaming body or a multi-turn agentic run
    - An agent-CLI batch completion bypassing the shared retry seam
    - A silent retry that hides the provider needing a second attempt
    - Uncapped Retry-After that can exceed the shared per-call time budget
    - Per-provider inline retry loops instead of the shared helper
    - DECIDE_ env or Request-level fields exposing retry tuning on the neutral API
mechanical_checks:
    - description: HTTP provider call routed through the shared retry helper
      regex: doWithRetry\(
      severity: aligns
      files: llm/*.go
---

## Three retry paths, one policy

The claude-CLI batch path (`runRawWithRetry` over `runRaw`), the shared agent-CLI seam
(`runSingleShot` driven by a `cliRetryPolicy` over each adapter's per-attempt command
factory), and the HTTP providers (`doWithRetry` over `httpClient.Do`) share the same
attempt budget and jittered backoff constants. The classifiers differ by domain:

- **HTTP** retries only statuses 429/500/502/503/529, failing 4xx and transport-level
  errors immediately (a connection reset mid-request may have billed server-side). Stream
  call sites retry only the pre-stream request — failure is detected on status before any
  frame is consumed.
- **claude CLI** matches recognized error signatures (429, rate limit, overloaded, 529,
  the `.claude.json` collision) plus `errors.Is(ErrNoOutput)`.
- **Agent-CLI seam** matches one shared narrow signature list (throttling + overload +
  503/service-unavailable + sqlite `database is locked`/`is busy`) plus the empty-success
  sentinel. Batch completions use the full attempt budget (`batchRetry`) for recognized
  transient signatures, but the empty-success sentinel is capped at a single probe
  (`cliEmptyMaxRetries`) even under that larger budget — a success-shaped empty is
  near-deterministic, so one probe separates a transient blip from a permanent empty result
  and further attempts only loop against it. Workspace-mutating agentic runs use a
  single-attempt policy (`runOnce`) — the empty guard still fires, it is just never
  replayed. The command factory rebuilds the `exec.Cmd` and its stdin per attempt because
  both are single-use.

The sqlite-contention markers are the recorded mitigation for the agent-CLI peers'
shared-store contention: the launch-serialization gate stays claude-only
([[claude-spawn-serialization-gate]]), and any shared-store lock surfaces as a retryable
error rather than being prevented by serialization.
