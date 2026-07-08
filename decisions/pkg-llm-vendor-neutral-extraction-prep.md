---
id: pkg-llm-vendor-neutral-extraction-prep
type: decision
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    pkg/llm is prepared for extraction as a vendor-neutral public module (agentrouter), so its
    public surface is curated by intent, not by whatever happens to be exported. Supported surface:
    the provider/runner interfaces and per-provider constructors, the neutral value types, the
    raw-CLI escape hatch (invocation options, blocking-run and arg-building entry points, env-scrub
    helper, no-output sentinel), and the runner test double. Concrete provider/runner
    implementations and batch-policy internals stay unexported. A type stays exported when it is the
    field or element type of an exported type; options with zero callers are removed outright. The
    module reads no configuration environment variable: model is always an explicit value (empty
    means the vendor default), any override resolved in the command layer. Its one retained env
    convention is the live-CLI integration-test gate, which accepts an AGENTROUTER_-prefixed alias
    for the decide-branded gate variable.
rationale: |
    Unexporting or removing a symbol after a module is published is a breaking change, so the
    surface is tightened now — while every caller is in-repo and a rename is free — rather than
    after extraction. Curation is by intent: concrete provider/runner types and batch-policy
    wrappers are implementation detail reached only through the interfaces, so they go unexported;
    but a type that names an exported field or element must stay exported or callers cannot
    construct those literals. Dead options with no callers are removed end-to-end rather than
    unexported, since unexporting only renames dead code and leaves a permanently-unset branch. The
    raw-CLI escape hatch and the runner test double are kept as committed public surface because
    callers need low-level control below the Provider seam and a deterministic test double. Reading
    no configuration env var is the strongest vendor-neutral posture for the runtime library —
    cleaner than swapping a decide-branded override for a neutral one — so model resolution
    (including any operator override) lives in decide's command layer. Only the integration-test
    gate, a test concern, keeps the AGENTROUTER_ alias so an extracted module has a vendor-neutral
    gate.
alternatives_rejected:
    - option: Leave the surface as-is and curate at extraction time
      reason: Every unexport/removal becomes a breaking change once published; doing it pre-extraction while all callers are in-repo makes every rename free.
    - option: Unexport dead options instead of removing them
      reason: Unexporting only renames dead code; nothing can call the lowercased form, leaving a permanently-unset field and a dead conditional as accidental complexity.
    - option: Unexport field/element types along with their wrappers
      reason: A type that names an exported field must stay exported or external callers cannot construct those struct literals.
    - option: Read a vendor-neutral (AGENTROUTER_-prefixed) env var as the module's primary model override
      reason: Reversed before shipping — a runtime library reading any configuration env var couples it to application policy; env-free with command-layer resolution is cleaner.
    - option: Keep DECIDE_ as the only namespace for the integration-test gate
      reason: A vendor-neutral module needs a non-branded gate alias; DECIDE_INTEGRATION stays canonical for decide's own CI and docs.
triggers_review_if: |
    The actual module extraction lands (package move / go.mod split) and the public surface needs
    to move with it, or a symbol currently kept private is needed by an external caller.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - AGENTROUTER_MODEL was removed before shipping; pkg/llm is now env-free for model configuration and the shared model resolver was deleted end-to-end. See decide-model-env-var-override.
    - 'This work is #261 Phase 0 prep only — no package move or go.mod split. pkg-llm-public-placement''s "extract to a standalone public module — no such plan exists" alternative is being reversed by #261''s later phases; that reconciliation belongs to the extraction PR.'
    - propagate-agent-runner-interface and propagate-agent-test-injection bodies still name the production runner as ClaudeAgentRunner (now unexported claudeAgentRunner) and describe FakeRunner as an internal-only test seam (now a supported public test double) — stale; flag for a refinement pass.
    - claude-run-json-stats-api's body/alternatives reference RunJSON, now unexported to runJSON; the design reasoning is unchanged but the symbol name is stale.
    - pkg-llm-provider-architecture's patterns/constructor-signature block still names WithReasoningEffort (removed end-to-end here) and lists a claude.DefaultModel antipattern (symbol now unexported) — both stale; flag for a refinement pass.
patterns:
    - Provider/Runner interfaces and per-provider constructors as the public surface
    - Concrete provider/runner implementation types unexported
    - Raw-CLI escape hatch (invocation options, blocking-run, arg-builder, env-scrub helper, no-output sentinel) exported and documented as such
    - Runner test double exported in a non-_test.go file as the supported stub
    - A type kept exported because it is the field or element type of an exported type
    - Options with zero callers removed outright rather than unexported
    - The shared env-reading model resolver removed end-to-end (model resolution relocated to the command layer)
    - The integration-test gate accepting an AGENTROUTER_-prefixed alias for the DECIDE_-prefixed gate variable
antipatterns:
    - Exporting concrete provider/runner implementation types
    - Exporting batch-policy internals (the JSON-run wrapper, its result type, the internal model resolver, the default-model constant)
    - Unexporting a type that is the field or element type of an exported type
    - Retaining an exported option with no callers instead of removing it end-to-end
    - pkg/llm reading any configuration env var (including a model override) internally
mechanical_checks:
    - description: Exported concrete claude agent runner type (should be unexported)
      regex: type ClaudeAgentRunner\b
      severity: contradicts
      files: llm/**/*.go
    - description: Exported RunJSON batch-policy wrapper (should be unexported runJSON)
      regex: func RunJSON\(
      severity: contradicts
      files: llm/**/*.go
---

## The integration-gate instance

The AGENTROUTER_ alias survives only for the live-CLI integration-test gate: the gate accepts
`AGENTROUTER_INTEGRATION=1` as an alias for `DECIDE_INTEGRATION=1` (either enables).
`DECIDE_INTEGRATION` stays canonical for decide's own CI and docs; the AGENTROUTER_ alias exists
so the extracted module has a vendor-neutral gate. This extends `test-claude-integration-exception`
and `pkg-llm-integration-test-gating`. Unlike the model override — which became fully env-free —
the integration gate is a test concern, not runtime configuration, so it keeps the dual-namespace
convention.
