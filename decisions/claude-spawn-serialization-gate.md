---
id: claude-spawn-serialization-gate
type: decision
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    Every claude-CLI process decide launches from pkg/llm — batch, agentic, and streaming —
    spawns through a shared package-level gate that serializes the launch window (spawn plus
    a brief settle), so only one claude process starts at a time. This protects the claude
    CLI's shared global state file, which it rewrites through a fixed-name temp file on
    startup and corrupts when decide's parallel batch pools launch simultaneously. The
    interactive chat REPL and non-claude agent CLIs are excluded — neither produces the
    simultaneous-launch fan-out the gate guards against.
rationale: |
    The gate sits beneath the existing concurrency-4 batch semaphores: bounded pools remain
    what limits total work, and the gate only serializes the millisecond launch window,
    costing (N-1)×settle per batch — negligible against multi-minute LLM calls. Serialization
    over a pre-launch check for the temp file: that file exists for only milliseconds, so the
    check is a TOCTOU race, and a stale temp file from a crashed process would wedge it. The
    exclusion reasoning differs from settings/env isolation, which either applies everywhere
    or exempts the interactive path by principal: here the collision risk is purely a function
    of simultaneous launch, so the single-process interactive REPL is safe to exclude and the
    unproven agent-CLI peer is left ungated rather than speculatively serialized.
alternatives_rejected:
    - option: Pre-launch existence check on the state-file temp path
      reason: TOCTOU — the temp file lives for milliseconds, and a stale one from a crashed process would wedge the gate or need staleness heuristics; strictly weaker than serializing.
    - option: A call-site stagger in the seed-from-code batch loop
      reason: Fixes one of three affected fan-out features; the next batch feature reintroduces the race. Wrong layer — the fix belongs at the shared spawn site.
    - option: Also gate the interactive chat REPL and the non-claude agent CLI
      reason: The REPL launches one human-driven process at a time and the peer CLI has no observed state-file behavior; both would be speculative serialization.
triggers_review_if: |
    The claude CLI changes its startup state-file handling (e.g. unique temp names, removing
    the collision), or the in-process gate proves insufficient because a second decide process
    or the operator's own claude session races the same state file — the cross-process case
    the gate cannot cover.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Residual limitation — the in-process gate cannot serialize a second decide process or the operator's own interactive claude session against the same global state file; the transient retry ([[llm-transient-failure-retry]]) is the in-decide mitigation there, with an upstream CLI fix (unique temp names) the true resolution.
patterns:
    - A shared package-level mutex held across the claude process spawn plus a fixed settle window
    - Batch runRaw split into a gated Start and a separate Wait with a combined error funnel
    - The agentic and streaming claude spawns routed through the same gate helper
    - The interactive chat REPL and agy peer CLI spawning without the gate
antipatterns:
    - A claude spawn from a batch, agentic, or streaming path bypassing the gate helper
    - A pre-launch existence or staleness check on the state-file temp path instead of serializing
    - A per-call-site stagger that fixes only one fan-out feature
    - Gating the single-process interactive REPL as if it were a fan-out participant
mechanical_checks:
    - description: Claude spawn routed through the serialization gate helper
      regex: startClaudeGated\(
      severity: aligns
      files: llm/*.go
---

## Preserving batch error semantics through the split

The batch path previously called `cmd.Run()`; the gate requires splitting that into a
gated `Start` followed by `Wait`. The combined error funnel keeps the pre-split behavior
byte-for-byte — a spawn failure and a non-zero exit surface through the same branches,
including the `ErrNoOutput` sentinel wrap ([[claude-cli-error-surfacing]]) and the
batch stats contract ([[claude-stream-json-turn-assembly]]).
