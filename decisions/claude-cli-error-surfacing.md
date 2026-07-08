---
id: claude-cli-error-surfacing
type: decision
governs:
    - llm/claude_invoke.go
status: current
confidence: high
source: log
decision: |
    When a claude CLI invocation exits non-zero, the wrapped error must surface the
    CLI's actual failure detail, not stderr alone. The CLI reports API errors —
    credit-exhaustion 429s, prompt-too-long — in stdout (as the JSON envelope's
    result field, or as plain text), often with empty stderr. The detail is taken
    from the parsed envelope result first, raw stdout as fallback, with stderr
    appended when present, and is length-bounded. When both stdout and stderr are
    empty there is no detail to surface, so the error wraps an exported no-output
    sentinel carrying caller-agnostic retry-then-check-credits guidance — never a
    contentless "exit status N:". Callers detect that residual case via errors.Is.
rationale: |
    Wrapping stderr alone made credit exhaustion surface as a contentless
    "exit status 1:", indistinguishable from infrastructure breakage — the failure
    that masked issue #111's billing problem and made it look like the CLI itself
    was broken. Parsed result is preferred over raw stdout because the JSON envelope
    carries the clean API message; raw stdout is the fallback for non-JSON
    invocations. A length bound is used over verbatim passthrough because an error
    tail needs to identify the failure (the 429, the "Prompt is too long"), not
    carry a full payload. A bounded inline detail is chosen over the .raw.txt dump
    pattern (capture-error-dump-on-parse-failure) because that pattern fits opaque,
    non-reproducible parse failures; a non-zero exit's message is short and belongs
    inline in the returned error. The no-output sentinel's message is deliberately
    caller-agnostic and advises retry-then-check-credits rather than asserting
    "transient": an empty-output exit is usually a transient rate-limit or network
    blip but can also be a terminal billing failure, and an agent that assumed
    transient could loop forever against a permanent failure.
alternatives_rejected:
    - option: Wrap only stderr (prior behavior)
      reason: The CLI writes API errors to stdout with empty stderr, so the wrapped error carried no detail — credit exhaustion looked like a generic "exit status 1:".
    - option: Dump raw bytes to a .raw.txt diagnostic file
      reason: That pattern suits opaque, non-reproducible parse failures; a non-zero exit message is short and more useful inline in the returned error.
    - option: Last-newline-boundary truncation like the prompt-context diff cut
      reason: Overkill for a short error tail; a simple ellipsis cut at the byte bound is sufficient.
    - option: Surface a bare "exit status N:" when both stdout and stderr are empty
      reason: A contentless error is indistinguishable from infrastructure breakage and gives callers nothing to branch on; wrapping a sentinel carries cause/retry guidance and an errors.Is detection hook.
triggers_review_if: |
    The claude CLI changes where it reports errors (e.g. moves API errors to stderr, or changes the JSON envelope shape), or a caller needs the full untruncated detail surfaced.
supersedes: null
last_validated: 2026-06
patterns:
    - Non-zero-exit error detail drawn from the parsed JSON envelope result, then raw stdout
    - stderr appended to the failure detail only when non-empty
    - Failure detail truncated at a fixed length bound with a marker
    - Empty-stdout-and-stderr exit wrapping an exported no-output sentinel detectable via errors.Is
antipatterns:
    - Wrapping only stderr in a non-zero-exit error from the claude CLI
    - Surfacing a bare "exit status N" with no captured stdout detail
    - Returning a contentless "exit status N:" when both output streams are empty instead of the sentinel
---

## Channel preference

The CLI's exit-time error landing spot is not stderr in the common API-error case. Under `--output-format json` the message rides in the envelope's `result` field (with `is_error: true`); without JSON it is plain stdout text. stderr is reserved for process-level failures (missing binary, no API key). Surfacing all three — envelope result, then raw stdout, then stderr — in that preference order covers every observed failure mode without the caller needing to know which invocation form produced the error.

## The no-output residual case

The detail-surfacing logic above has a residual: a non-zero exit that wrote *neither* stdout nor stderr, where the assembled detail is the empty string (issue #154, a sibling of #111's stdout-swallowing case). Rather than emit `exit status N:` — a colon with nothing after it — the error wraps an exported sentinel (`ErrNoOutput`) alongside the original exit error via Go multi-`%w`, so `errors.Is` matches both the exit error and the sentinel. The sentinel is the supported cross-module detection contract: downstream packages (e.g. the MCP layer, see `mcp-llm-tool-error-recourse`) branch on `errors.Is(err, llm.ErrNoOutput)` to attach surface-specific recourse. The sentinel's own message stays caller-agnostic — any surface-specific advice is added by the detecting caller, not baked into the invocation layer.
