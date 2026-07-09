---
id: package-examples-compile-only-default-suite
type: decision
governs:
    - llm/example_test.go
status: current
confidence: high
source: log
decision: |
    Documentation Example functions live in the default test suite — not behind
    the integration build tag — and must be compile-only: no execution-forcing
    output assertions, and no real subprocess or HTTP spawn, so the default suite
    stays fast, deterministic, and offline. Examples construct providers and
    reference only the supported exported surface (interfaces, per-provider
    constructors, neutral value types), never unexported concrete types or
    batch-policy internals.
rationale: |
    Examples earn their keep as always-compiled, pkg.go.dev-rendered documentation
    only if they run in the default suite — hiding them behind the integration tag
    would let them rot uncompiled. But an executing example would spawn a real CLI
    or HTTP call, reintroducing exactly the slowness and offline-fragility the
    integration gate exists to keep out of the default run. Compile-only in the
    default suite is the sole combination that gives living, verified doc snippets
    without a network or subprocess dependency. Restricting them to the exported
    surface keeps the docs aligned with what external callers can actually reach.
alternatives_rejected:
    - option: Gate examples behind the integration build tag
      reason: They would no longer compile in the default run, so drift against the API goes undetected — the opposite of what a compiled example is for.
    - option: Add execution-forcing output assertions to examples
      reason: Forces the default suite to spawn real CLIs/HTTP, breaking the offline, deterministic guarantee the integration gate protects.
triggers_review_if: |
    An example needs to demonstrate real runtime output, or the default-suite
    offline guarantee changes.
supersedes: null
last_validated: 2026-07
patterns:
    - Example functions in the default (untagged) test suite, black-box test package
    - Examples constructing providers without invoking real subprocess/HTTP calls
    - Examples referencing only exported constructors, interfaces, and value types
antipatterns:
    - Example functions behind the integration build tag
    - Execution-forcing output comments that make examples run in the default suite
    - Examples spawning a real CLI or HTTP request under go test ./...
    - Examples referencing unexported concrete provider types or batch-policy internals
mechanical_checks:
    - description: Execution-forcing output comment in package examples (forces default-suite execution)
      regex: '//\s*Output:'
      severity: contradicts
      files: llm/example_test.go
---
