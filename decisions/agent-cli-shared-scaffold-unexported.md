---
id: agent-cli-shared-scaffold-unexported
type: decision
governs:
    - llm/agentcli.go
status: current
confidence: high
source: log
decision: |
    Agent-CLI adapters in pkg/llm share their subprocess plumbing — environment stripping,
    single-shot prompt flattening, buffered exec with uniform timeout and stderr error shaping,
    and the stdout-to-stream scaffold — as unexported package-level helpers, not as an exported
    base type, framework, or plugin interface. Each adapter stays a concrete unexported type
    constructed by its own per-provider constructor returning Provider; the shared helpers
    remove the N-way duplication without adding any public surface.
rationale: |
    Adding several adapters at once created a multiply-by-N duplication hazard — each
    re-implementing env strip, prompt merge, exec shaping, and pseudo-streaming — and the
    reference adapter had already drifted internally. Extraction removes that, but keeping the
    helpers unexported functions rather than an exported base type preserves the committed
    pkg/llm public surface (interfaces plus per-provider constructors) unchanged. Building an
    adapter framework now would be speculative abstraction for adapters that do not yet exist;
    the simple shared-function form is enough until a real consumer need for a public framework
    appears.
alternatives_rejected:
    - option: An exported base adapter type or plugin framework
      reason: expands the committed pkg/llm public surface for no consumer need; over-engineering for future adapters that may never land.
    - option: Leave each adapter fully self-contained
      reason: an N-way copy of env-strip, exec, and error-shaping drifts; the reference adapter's own arg-building duplication already demonstrated the hazard.
triggers_review_if: |
    An external consumer needs to implement its own agent-CLI adapter against a stable public
    contract, which would justify promoting the scaffold to an exported surface.
supersedes: null
last_validated: 2026-07
patterns:
    - Shared env-strip, prompt-flatten, single-shot exec, and line-stream helpers as unexported package functions
    - Each adapter a concrete unexported type behind a per-provider constructor returning Provider
    - Adapters consuming the shared helpers rather than re-implementing subprocess plumbing
antipatterns:
    - An exported base adapter type, framework, or plugin interface in pkg/llm
    - Per-adapter re-implementation of env stripping, prompt flattening, or exec error shaping
    - Exposing the shared scaffold as public API
---
