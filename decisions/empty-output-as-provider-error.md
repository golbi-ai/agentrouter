---
id: empty-output-as-provider-error
type: decision
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    Success-shaped empty output from agent CLI single-shot runs and from Gemini
    responses is converted to a provider-named error at the seam, so an empty
    completion never flows downstream as empty map-reduce input. Other backends'
    empty-success cases are not yet converted (see gaps). Three cases are covered: an agent CLI
    exiting zero with empty (post-normalization) stdout, an agent CLI cleanly ending a
    structured run with no final message, and an HTTP 200 whose candidates join to empty
    text (a safety/recitation block). This is a distinct class from the non-zero-exit
    no-output sentinel: when an agentic run's stream is clean-but-empty yet the process
    exited non-zero, the process's own exit error and stderr surface instead, keeping the
    two classes distinguishable. On batch-completion paths the sentinel is retry-eligible
    but capped at a single probe (a success-shaped empty is near-deterministic);
    workspace-mutating agentic runs surface it without replay.
rationale: |
    Passing an empty string downstream silently poisons a map-reduce fan-out — the caller
    cannot tell a legitimate empty result from a failed completion, so the seam converts it
    to an explicit error instead. A dedicated sentinel rather than reusing the non-zero-exit
    no-output sentinel keeps the two classes distinct: here the process claims success and
    returned nothing, which is a different diagnosis than an exit failure — so when a clean
    but empty stream coincides with a non-zero exit, the exit error wins and the crash's real
    cause (an auth/config failure) is not masked as success-shaped empty. The Gemini
    safety-block case is bounded to a single probe retry rather than the shared attempt
    budget because a safety refusal is near-deterministic — one probe separates a transient
    blip from a permanent block, and more attempts only loop against a refusal that will
    never succeed (the default-permanent posture). The same one-probe bound applies to the
    CLI batch empty-success sentinel for the same near-deterministic reason.
alternatives_rejected:
    - option: Pass empty output downstream as a valid completion
      reason: Silently corrupts map-reduce input; the caller cannot distinguish a legitimate empty result from a failed one.
    - option: Reuse claude's non-zero-exit no-output sentinel
      reason: That sentinel is defined for an exit failure; conflating a success-shaped empty with it loses the class distinction callers branch on.
    - option: Surface the empty-success sentinel even when the process exited non-zero
      reason: Masks the real exit failure's stderr (an auth/config crash) behind a generic "produced empty output"; the exit error is the informative one and the two classes must stay distinct.
    - option: Retry the safety block or the CLI empty-success sentinel under the full attempt budget
      reason: A near-deterministic empty is permanent; more than one probe just loops against it, spending budget for no gain.
    - option: Rely on per-adapter model-error/stop-reason judgment alone
      reason: Stop-reason catches explicit model errors but not a clean stop that produced no text; the empty guard is a separate layer that runs after it.
triggers_review_if: |
    A backend legitimately returns empty output as a meaningful result (so converting it to
    an error is wrong), or a caller needs to distinguish the three emptiness sub-cases rather
    than treating them uniformly.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Distinct from claude-cli-error-surfacing's ErrNoOutput (a non-zero exit); the two sentinels coexist, one for success-shaped empty and one for exit-failure empty.
    - Interacts with pi-adapter-runner-contract (untouchable) — the empty guard runs after pi's stop-reason judgment, so a genuine model error still surfaces as such and only a clean stop with no text becomes the empty sentinel.
    - Touches gemini-thinking-output-passthrough (untouchable) — its previously-unverified empty-candidate/safety-block path is now an explicit error path for candidate-level empty text.
    - Retry-eligibility and the single-probe cap of the batch case are governed jointly with llm-transient-failure-retry, which lists this sentinel among the retryable signals and caps it at one probe.
patterns:
    - Successful-exit-but-empty agent-CLI output converted to a provider-named sentinel error
    - Empty structured-run final message surfaced as an error naming the adapter
    - Gemini HTTP-200 with no candidate text surfaced as a provider-named empty-response error, tagged with the finish reason
    - Output normalization (e.g. ANSI strip) applied before the empty check so all-escape output is judged on real content
    - The empty guard layered after per-adapter model-error/stop-reason judgment
    - A parse-first adapter preferring the process exit error over the empty-success sentinel when the exit is non-zero
    - The batch empty-success sentinel retried at most one probe, not the full transient budget
antipatterns:
    - Returning an empty completion string downstream as valid map-reduce input
    - Reusing the non-zero-exit no-output sentinel for a success-shaped empty completion
    - Surfacing the empty-success sentinel on a non-zero exit, masking the crash's stderr
    - Checking emptiness before the normalization transform (all-escape output looks non-empty)
    - Retrying a deterministic safety-block or empty-success under the full attempt budget
mechanical_checks:
    - description: Empty-success completion converted to a provider-named sentinel error
      regex: errCLIEmptyOutput|errGeminiEmptyResponse
      severity: aligns
      files: llm/*.go
---

## Placement per path

The three cases land the guard at the seam where "produced nothing usable" is first known:

- **Batch CLI (`Complete`)**: after the trimmed-and-optionally-cleaned stdout is assembled.
  Kiro is the reason the clean transform runs *before* the check — its all-ANSI output is
  raw-non-empty but cleans to empty, so the clean must be inside the retry loop for the
  guard to see the real content.
- **Structured agentic runs (`Run` parse functions)**: at the end of the stream parse,
  after any explicit error/turn-failed event is already handled. For opencode/cursor/pi the
  `Run` path checks the process wait error before the parse error, so a real crash still
  surfaces its stderr and only a clean exit reaches the empty guard. codex checks parse
  first because `turn.failed` exits non-zero with empty stderr — *except* when the clean
  parse produced only the empty-success sentinel and the process exited non-zero, in which
  case the exit error and stderr win so a genuine crash (an auth/config failure that emitted
  only a stream-start event before exiting) is not masked as success-shaped empty. Every
  other parse error (`turn.failed`) still beats the wait error.
- **Gemini HTTP**: after joining candidate parts to text; an empty join is retried once
  locally in `Complete` (the status-code retry helper cannot host a body-shaped case).

No exported pkg/llm surface changed — empty-success becoming an error flows through the
existing `Provider`/`Runner`/`Response`/`AgentResult` signatures (pkg-llm-public-placement).
