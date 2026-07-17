---
id: claude-stream-json-turn-assembly
type: decision
governs:
    - llm/claude_cli.go
    - llm/claude_invoke.go
status: current
confidence: high
source: log
decision: |
    Claude CLI batch completion reads the stream-json event stream, never the json envelope,
    because the envelope's result text carries only the last assistant message of a
    multi-message turn — front-truncating long completions. Batch and streaming paths share
    one assembly rule keyed by message identity: a re-emitted message id rewrites that
    segment (last emission wins), a new id appends a segment, and prior messages are never
    discarded. Assembled assistant text is authoritative for the response text; the result
    event supplies stats, its text used only when no assistant text was seen.
rationale: |
    The envelope structurally lacks the earlier messages of a multi-message turn, so no
    post-processing can recover the lost text — switching formats is the only fix. Presence
    of assistant text is the authority selector, rejected in favor of length comparison,
    because a longer-wins heuristic could mask an intentional shorter rewrite; structural
    presence is a signal, not a heuristic. Stats keep the envelope path's conventions —
    per-model usage entries summed first, top-level usage as fallback, everything
    best-effort — so the stats contract survives the format switch, extended best-effort
    with API duration, turn count, and session id for parity. The empty-output contract is
    deliberately unchanged: the old path accepted an empty result without error, so no
    empty-success guard is added here (that sentinel governs the agent-CLI and Gemini
    seams); only a stream with no events at all errors, matching the old parse failure.
    Retry eligibility, spawn gating, and isolation posture are untouched — the subprocess
    remains a buffered single-shot batch call.
alternatives_rejected:
    - option: Prefer assembled text only when longer than the result text
      reason: A length heuristic can mask an intentional shorter rewrite; presence of assistant text is a structural signal, not a comparison.
    - option: Keep batch completion on the json envelope and post-process it
      reason: The envelope structurally drops all but the last assistant message; the lost text cannot be recovered downstream.
    - option: Add an empty-success guard to claude batch completion alongside the fix
      reason: The prior path accepted an empty result without error; changing the empty-output contract is out of scope for a truncation fix.
    - option: Keep the json-envelope batch runner as a second entry point
      reason: Batch completion was its only caller; dead code is removed end-to-end per the extraction-prep posture.
    - option: Treat an id-less non-extending assistant event as a rewrite of the current segment
      reason: Would discard prior messages on the strength of a missing id; older CLIs omit ids, so starting a new segment is the safe reading.
triggers_review_if: |
    The claude CLI changes its stream-json event shapes (message identity, result-event
    stats fields), starts emitting result text that is authoritative over the assistant
    events, or the identity-keyed assembly misreads a real multi-message turn.
supersedes: claude-run-json-stats-api
last_validated: 2026-07
gaps_identified:
    - claude-cli-error-surfacing's envelope-result detail preference degrades to the raw-stdout fallback on stream-json batch output (NDJSON does not parse as one envelope); this stays within that rule's stated preference order, so no change was made there.
    - The json-envelope parser is retained because it backs exit-error detail extraction and a compat shim — it is no longer a batch text source.
    - pkg-llm-api-surface's documented ClaudeCLI Chunk emission pattern was updated in-place by this capture; the neutral Chunk{Text, Replace} contract itself is unchanged.
    - Release framing per agentrouter-versioning-release-policy is PATCH — a bugfix delivering the complete text callers were always supposed to receive, with no API surface change.
    - governs may consolidate to llm/*.go (covers all 2 listed files)
patterns:
    - Batch claude completion invoked in print mode with stream-json plus verbose through the unexported batch runner
    - One shared pure assembler folding assistant events, consumed by both the batch parser and the stream goroutine
    - Same-message re-emission with non-prefix text replacing only that segment while completed segments survive
    - Result event supplying stats (per-model usage summed first, top-level usage fallback) with its text used only when no assistant text was seen
    - Id-less assistant events starting a new segment when they do not extend the current text
    - A stream with no events at all surfacing as a parse error, matching the old envelope path's unmarshal failure
antipatterns:
    - Taking the response text from the result event when assistant events carried text
    - Selecting the authoritative text by comparing lengths of assembled and result text
    - Treating a new assistant message id as a rewrite that discards prior messages
    - Batch claude completion reading the json envelope's result field
    - Duplicated multi-message assembly logic between the batch parser and the stream goroutine
mechanical_checks:
    - description: Batch claude completion routed through the stream-json runner
      regex: runStreamJSON\(
      severity: aligns
      files: llm/*.go
    - description: Reintroduced json-envelope batch runner (removed end-to-end)
      regex: func runJSON\(
      severity: contradicts
      files: llm/*.go
---

## Flag surface

Print-mode stream-json requires the verbose flag alongside it. Both are forced only inside
the unexported batch runner (`runStreamJSON`), so `BuildArgs` behavior for existing `Opts`
values — the committed public escape hatch — is unchanged; the streaming path already
expressed both flags.

## Assembly mechanics

`streamAssembler` is a pure type unit-tested hermetically (no CLI spawn, per
`test-claude-integration-exception`). Its emission contract for the streaming path: a
same-id prefix extension pushes the suffix; a same-id non-prefix re-emission replaces
completed+current; a new id pushes the new message's text as an append. The batch parser
(`parseStreamJSONResult`) folds the same events without emission, tolerates malformed
lines (matching the stream goroutine's posture), and surfaces a result event flagged
`is_error` as an error carrying its message. The gated integration test now exercises the
stream-json result event so schema drift in the batch path's stats fields is detectable.
