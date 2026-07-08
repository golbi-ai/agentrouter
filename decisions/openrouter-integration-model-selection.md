---
id: openrouter-integration-model-selection
type: decision
governs:
    - llm/integration_test.go
status: current
confidence: high
source: legacy
decision: |
    The OpenAI-compatible integration test selects a provider by trying a curated list of
    general-purpose instruct :free models in order. Environmental conditions roll to the next
    model: a rate-limit, or an output-cap truncation (finish_reason "length" without the
    expected reply). Exhausting the list skips rather than fails. The request carries a small
    bounded MaxTokens so instruct output stays near the short assertion. The openrouter/free
    auto-router is not used; guard/safety and reasoning-only free models are excluded.
    OPENROUTER_FREE_MODEL overrides to a single model with no fallback.
rationale: |
    openrouter/free was the prior default for rate-limit resilience, but the free pool also
    contains guard/safety models (returning safety verdicts) and reasoning-only models (empty
    content, addressed by openai-reasoning-content-fallback) — both hard-fail the strict
    instruction-following assertion rather than triggering a skip. A curated instruct list
    fixes both failure modes: curation excludes non-instruct models; per-model fallback
    preserves rate-limit resilience; the strict assertion is preserved because instruct models
    follow plain instructions. Output-cap truncation is the same class of environmental
    condition as a rate-limit — a free model's internal max-tokens cap can cut off the reply
    before the asserted token surfaces — so it rolls to the next model rather than failing, and
    a bounded request MaxTokens keeps instruct output from rambling past the short prompt. The
    free catalog churns — the list needs periodic refresh.
alternatives_rejected:
    - option: openrouter/free auto-router (prior default)
      reason: Routes to guard/safety and reasoning-only models that hard-fail the assertion; failures are indistinguishable from real bugs.
    - option: Single pinned instruct model, no fallback
      reason: Higher sustained rate-limit exposure than a fallback list; the curated list provides resilience without sacrificing curation.
    - option: Weaken the assertion to accept any non-empty response
      reason: Loses the schema and parse drift signal the test exists to catch.
    - option: Pin a specific model via OPENROUTER_FREE_MODEL in CI environment variables
      reason: Same single-model rate-limit risk; the curated list in test code is strictly better and requires no CI configuration.
    - option: Only set request MaxTokens, accept that a low-cap model still fails
      reason: A request ceiling bounds output but cannot raise a model's lower internal cap; a 64-token model would still truncate and hard-fail. Rolling to the next model is what makes the test reliable.
    - option: Top-level t.Skip on truncation instead of rolling to the next model
      reason: Inconsistent with the per-model rate-limit fallback; rolling reuses the same loop and exhausts remaining curated models before skipping.
triggers_review_if: |
    Curated models 404 or consistently fail to follow instructions (the free catalog churns);
    or OpenRouter adds API-level filtering to instruct models, eliminating the need for a
    maintained list.
supersedes: null
last_validated: 2026-06
gaps_identified:
    - pkg-llm-integration-test-gating documents openrouter/free as the OpenRouter default and lists single-model pinning as alternatives_rejected — both are now superseded by the curated-list approach; that decision's OpenRouter-specific sub-rule, alternatives_rejected entries, and antipatterns should be amended to reflect this decision.
patterns:
    - Curated list var of instruct :free model IDs tried in order
    - Per-model rate-limit predicate used in a continue loop, not a top-level skip
    - Bounded MaxTokens on the request to keep instruct output near the short assertion
    - Truncation (finish_reason length without the expected reply) rolls to the next curated model
    - All-models-exhausted t.Skipf rather than t.Fatalf
    - OPENROUTER_FREE_MODEL env override collapses list to single element
antipatterns:
    - openrouter/free used as the default model string
    - Single model attempt with no fallback loop across alternatives
    - Soft assertion accepting any non-empty response from free models
    - Treating output-cap truncation as a hard test failure rather than rolling to the next model
    - CI environment variable as the primary mechanism for avoiding routing roulette
mechanical_checks:
    - description: openrouter/free hardcoded as default model without curated fallback list
      regex: '"openrouter/free"'
      severity: contradicts
      files: llm/integration_test.go
---
