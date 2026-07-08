---
id: llm-subprocess-post-kill-waitdelay
type: decision
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    Every context-bearing agent-CLI subprocess decide spawns from pkg/llm — the claude
    invocation family and the shared agent-CLI scaffold alike — sets a uniform post-kill
    grace period before waiting, so a killed shim's surviving grandchild (e.g. an npm
    .cmd wrapper's node child on Windows) cannot hold the stdout/stderr pipes open and
    block the wait indefinitely after context cancellation. The grace period lives once
    in the shared scaffold, not copied per adapter. It is not an operation timeout. A
    grace-expiry on an otherwise-clean exit is mapped to success, never a failure.
rationale: |
    This generalizes a cursor-only mitigation because the orphaned-grandchild-holds-pipes
    hazard is not cursor-specific — any agent CLI fronted by a shell or node shim can wedge
    the wait forever after the deadline (observed live hanging seed --from-code on
    kiro/Windows). Placing it in the shared scaffold over per-adapter copies avoids the
    N-way drift the shared-scaffold decision exists to prevent. A grace period differs from
    a hardcoded operation timeout: it starts only after the caller's context is already
    done, so it bounds pipe release after cancellation, never the operation — leaving the
    no-hardcoded-timeout caching contract intact. Mapping the grace-expiry-on-clean-exit
    case to success preserves the byte-for-byte error funnel: the direct child exited zero
    and its output is complete; only a grandchild held the pipes.
alternatives_rejected:
    - option: Copy the wait-delay into each adapter's spawn site
      reason: Drifts across adapters; the shared-scaffold decision exists precisely to prevent N-way duplication of subprocess plumbing.
    - option: Treat the wait-delay as an operation timeout or expose it as a tuning knob
      reason: It is a fixed grace period after cancellation, not a deadline; YAGNI, and framing it as a timeout would contradict the no-hardcoded-timeout caching contract.
    - option: Leave the mitigation cursor-only
      reason: The same shim-orphan hang reproduces on any agent CLI with a wrapper process; scoping to cursor leaves every other adapter able to hang.
    - option: Surface a grace-expiry on a cleanly-exited process as an error
      reason: The direct child exited zero and its output contract is complete; only a grandchild held the pipes open, so the outcome is success.
triggers_review_if: |
    An agent CLI needs a different grace period than the shared value, or the shared value
    proves too short (orphans routinely wedge past it) or long enough to matter.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Generalizes cursor-adapter-runner-contract's cursor-only post-kill wait (untouchable) — cursor now consumes the shared value replacing its cursorWaitDelay const, and this closes the latent gap where cursor's pipe-parse Run path lacked the mapping.
    - Overlaps claude-spawn-serialization-gate and claude-cli-error-surfacing (untouchable) — the grace period is set before Wait without disturbing the ErrNoOutput wrap, the DeadlineExceeded "claude timed out" branch, or the stats-envelope funnel.
    - The concrete grace value (10s) is an implementation constant recorded in the body, not the rule.
patterns:
    - A uniform post-kill grace period set on every context-bearing agent-CLI spawn before waiting
    - The grace period defined once in the shared agent-CLI scaffold and applied to both claude and the generic adapter spawns
    - Scaffold spawn sites defaulting the grace period when unset; direct-spawn sites setting it explicitly
    - Grace-expiry on a clean exit mapped to success on buffer-sink paths and to a nil wait error on pipe-parse paths
antipatterns:
    - A per-adapter copy of the wait-delay instead of the shared-scaffold value
    - Treating the grace period as an operation timeout or exposing it as a tuning knob
    - A context-bearing agent-CLI spawn that waits with no grace period, able to hang on an orphaned grandchild
    - Surfacing a grace-expiry on a clean exit as a failure that corrupts the error funnel
mechanical_checks:
    - description: Subprocess spawn sets a post-kill wait grace period
      regex: \.WaitDelay\s*=
      severity: aligns
      files: llm/*.go
---

The shared grace period is `cliWaitDelay = 10 * time.Second` — long enough for a killed
shim's node child to flush and exit in the common case, short enough that a wedged orphan
costs seconds not minutes. No jitter or configurability: it is a grace period, not a
tuning knob.

Go's `exec.Cmd.WaitDelay` begins only after the caller's context is done (or the process
has already exited), and `Wait()` returns `exec.ErrWaitDelay` **only** when the process
exited successfully but an inherited pipe write-end (a grandchild) kept the I/O pipes open
past the delay. That single new outcome is mapped to success on the buffer-sink paths
(`runRaw`, `runSingleShot`) and to a nil `waitErr` on the pipe-parse `Run` paths, so the
existing `DeadlineExceeded → "claude timed out"` branch and `ErrNoOutput` wrapping are
untouched.
