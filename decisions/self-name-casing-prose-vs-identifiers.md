---
id: self-name-casing-prose-vs-identifiers
type: decision
governs:
    - README.md
    - CONTRIBUTING.md
    - SECURITY.md
    - llm/README.md
status: current
confidence: high
source: log
decision: |
    The module's own name is written AgentRouter in natural-language documentation
    prose (README headline and body, CONTRIBUTING, SECURITY). It stays verbatim
    lowercase agentrouter everywhere it functions as an identifier: module and
    import paths, go get lines, badge and report-card URLs, the llm/README
    path-naming heading, and all code identifiers. Vendor-prefixed third-party
    product names are unchanged.
rationale: |
    Casing cannot be applied uniformly because the lowercase form is load-bearing
    wherever Go tooling, package indexes, or URLs resolve the literal string — a
    TitleCased import path or go get line would not resolve. All-lowercase
    everywhere was the prior state; it loses brand presentation in reader-facing
    prose for no functional gain now that the identifier uses are separable. The
    prose-vs-identifier boundary is the one split that keeps every machine-resolved
    string correct while presenting the product name properly to human readers. The
    directive that motivated the restyle is settled; what needed recording is the
    boundary so future doc edits follow it rather than drifting either way.
alternatives_rejected:
    - option: All-lowercase agentrouter everywhere including prose
      reason: Loses brand presentation in reader-facing docs; the prior state, changed by owner directive once identifier uses proved separable.
    - option: TitleCase AgentRouter everywhere including paths and URLs
      reason: Breaks module/import paths, go get lines, and badge URLs that must match the literal lowercase string Go tooling and indexes resolve.
triggers_review_if: |
    The module is renamed, or a doc surface blurs the prose/identifier line (e.g. a
    heading that is simultaneously a path and reader-facing prose).
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Refines public-doc-product-naming-and-capability-deferral (branch-local) for self-name casing only; that decision owns third-party naming and the docs-vs-registry boundary and is untouched here. Flag for a cross-reference if it is next revised.
    - governs may consolidate to **/*.md (covers all 4 listed files)
patterns:
    - Module's own name written AgentRouter in README/CONTRIBUTING/SECURITY prose
    - Lowercase agentrouter preserved in import paths, go get lines, and badge/report URLs
    - The llm/README path-naming heading kept lowercase because it names the import path
    - Vendor-prefixed third-party product names left unchanged during a self-name restyle
antipatterns:
    - TitleCased AgentRouter appearing inside an import path, go get line, or URL
    - Lowercase agentrouter used as the product name in natural-language doc prose
    - Restyling vendor-prefixed third-party names while restyling the self-name
mechanical_checks:
    - description: TitleCased self-name inside the module/import path (must stay lowercase)
      regex: golbi-ai/AgentRouter
      severity: contradicts
---
