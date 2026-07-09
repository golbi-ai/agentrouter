---
id: public-doc-product-naming-and-capability-deferral
type: decision
governs:
    - README.md
    - llm/doc.go
    - llm/README.md
    - llm/facts.go
status: current
confidence: high
source: log
decision: |
    The module's public documentation foregrounds searchable third-party product
    names (Claude Code, OpenAI Codex, Cursor, AWS Kiro, Google Antigravity) for
    discoverability: the vendor-neutral posture constrains only consumer-brand
    coupling, not factual identification of the backends the module drives.
    Backends with no vendor attribution stay unattributed. Every capability or
    cost claim in docs defers to the per-adapter contracts and the
    billing-agnostic boundary rather than restating them. Product display labels
    live in documentation only, never in the provider-facts registry, which
    carries routing facts, not menu labels.
rationale: |
    Foregrounding product names looks like it fights vendor-neutrality, but the
    neutral posture is about not coupling to the consumer's brand — naming the
    agents the module drives is factual identification, and suppressing it would
    forfeit discoverability for no principled gain. Capability text defers to the
    adapter contracts rather than duplicating them because inline restatement
    drifts as the contracts evolve, leaving public docs asserting stale
    capabilities. The product label is kept out of the facts registry so that
    registry stays a routing contract a caller can trust for detection, not a
    presentation surface.
alternatives_rejected:
    - option: Put the product display label in the provider-facts registry
      reason: The registry carries routing facts consumed programmatically; a menu label would pollute the contract callers probe for backend detection.
    - option: Restate each adapter's capabilities inline in docs
      reason: Duplicates the adapter contracts and drifts out of sync; docs defer to them as the single source of truth.
    - option: Suppress third-party product names to preserve neutrality
      reason: Neutrality governs consumer-brand coupling, not identification of supported backends; suppression costs discoverability for no benefit.
triggers_review_if: |
    A backend's vendor product name changes, a new adapter needs a product label,
    or the module's vendor-neutral posture is reinterpreted to bar third-party
    naming.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Refines the scope boundary of pkg-llm-vendor-neutral-extraction-prep (untouchable here) — that decision's neutrality is about the consumer brand; this clarifies third-party backend naming is permitted. Flag for a cross-reference if that decision is next revised.
patterns:
    - Searchable third-party product names in README/doc.go headings for discoverability
    - Product display column present in docs but absent from the provider-facts registry
    - Capability and cost claims in docs deferring to adapter contracts and the billing-agnostic boundary
    - Backends lacking vendor attribution left unattributed rather than invented
antipatterns:
    - A product/display label field added to the provider-facts registry
    - Doc prose asserting per-adapter token/cost/turn capabilities inline instead of deferring
    - Inventing a vendor attribution for a backend no contract attributes
    - Suppressing accurate third-party product names citing vendor-neutrality
---
