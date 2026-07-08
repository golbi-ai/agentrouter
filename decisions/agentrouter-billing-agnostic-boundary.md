---
id: agentrouter-billing-agnostic-boundary
type: principle
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    agentrouter constructs providers, routes requests, and reports each vendor's own usage
    counters faithfully through Stats — including vendor-reported cost fields, best-effort and
    zero when the vendor omits them. It performs no dollar arithmetic beyond passing those values
    through: it never multiplies, discounts, estimates, or maintains a pricing table. It has no
    concept of plans, pricing multipliers, metering, quotas, or subscription-terms judgments —
    those are consumer policy. The one commercial-adjacent fact it does keep is the auth
    mechanism, because routing genuinely depends on whether a backend authenticates via its own
    login or a caller-supplied key.
rationale: |
    A router that touched pricing would couple the module to rate tables that go stale as vendors
    change prices, and to plan/quota policy that differs per consumer. Keeping strictly to
    vendor-reported facts lets each downstream layer its own billing, metering, and
    subscription-terms judgments without fighting the library. Auth mechanism is the sole
    commercial-adjacent fact retained, because request routing depends on the login-vs-key
    distinction. The boundary was previously implicit, scattered across the api-surface and
    caching contracts; stating it explicitly lets external consumers rely on it.
alternatives_rejected:
    - option: Maintain a per-model pricing table to compute cost
      reason: Goes stale as vendors change rates and add models; consumers needing accurate cost read vendor-reported values or maintain their own tables.
    - option: Enforce plans, quotas, or metering inside the router
      reason: These are per-consumer commercial policy; embedding them forces one billing model on every downstream and duplicates the consumer's own classification layer.
triggers_review_if: |
    A consumer needs the module itself to compute or enforce cost/quota policy rather than
    reporting vendor facts, or a vendor stops reporting usage counters the Stats surface exposes.
supersedes: null
last_validated: 2026-07
patterns:
    - Vendor-reported token counts and cost passed through Stats unmodified
    - CostUSD zero when the vendor does not report it, with no computed fallback
    - Auth-mechanism facts exposed because routing requires the distinction
antipatterns:
    - A per-model pricing table or cost-estimation logic inside the module
    - Multiplying, discounting, or estimating cost beyond vendor-reported values
    - Plan, quota, metering, or subscription-terms judgments inside the module
---
