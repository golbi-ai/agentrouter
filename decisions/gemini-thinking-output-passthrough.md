---
id: gemini-thinking-output-passthrough
type: decision
governs:
    - llm/gemini.go
status: current
confidence: medium
source: log
decision: |
    The Gemini provider builds Response.Text by concatenating every candidate
    content part, including parts the API flags as thought. Thinking content is
    not filtered out and no inline-tag stripping runs — Gemini emits structured
    thought parts, not <think> wrappers. Output passes through raw by default,
    mirroring the OpenAI-compatible pass-through posture; filtering is deferred
    to a future opt-in construction option rather than built speculatively.
rationale: |
    The pre-work check leaned toward Anthropic-style filtering — dropping
    thought-flagged parts so Response.Text holds only the answer. Pass-through
    was chosen instead: a library should surface what the model returned rather
    than silently discard part of it, and the OpenAI provider already sets the
    precedent that reasoning passes through by default with opt-in stripping.
    Deferring a thought-filtering option avoids speculative API surface, matching
    the provider-architecture posture of adding options only when a caller needs
    them. The accepted tradeoff: for a thinking model, Response.Text is the
    thinking text followed by the answer, concatenated, which a strict downstream
    parser may need to handle — acceptable for v1 because thinking models are a
    specialized opt-in, and the escape hatch (an explicit strip option) is cheap
    to add when a caller hits the rough edge.
alternatives_rejected:
    - option: Filter thought-flagged parts out of Response.Text (Anthropic-style)
      reason: Silently drops model output; a library should surface what the model returned. Filtering belongs behind an explicit opt-in, not the default.
    - option: Add a ThoughtsText/ReasoningText field to Response
      reason: A second output field forces every caller to check two fields, violating the single-authoritative-text-output contract in pkg-llm-api-surface.
    - option: Add a WithStripThinking construction option now
      reason: Speculative — no caller needs it yet. Provider-architecture's posture is to add options when a decision requires the flexibility, not before.
triggers_review_if: |
    A caller feeding Gemini thinking-model output to a strict parser needs filtered
    text (justifying a WithStripThinking option); or Gemini changes thought delivery
    from structured parts to inline tags (which would bring stripThinkTags into scope
    for the provider, see pkg-llm-think-tag-stripping).
supersedes: null
last_validated: 2026-07
gaps_identified:
    - 'Gemini thoughtsTokenCount handling is still unverified — confirm whether it is folded into OutputTokens, dropped, or surfaced. review-meta-token-bucket-schema''s triggers_review_if names exactly a fourth separately-billed token category (reasoning/thoughts). The related cachedContentTokenCount question is now resolved: it maps to CacheReadInputTokens as a subset of the prompt count with no subtraction, owned by pkg-llm-caching-contract.'
    - Prompt-level safety block (promptFeedback.blockReason with no candidate) error path is unverified; the check proposed erroring on that case while passing through candidate-level finishReason (SAFETY/RECITATION) raw per pkg-llm-api-surface.
patterns:
    - All candidate content parts concatenated into Response.Text without thought-part filtering
    - No stripThinkTags call in the Gemini provider (thought parts are structured, not inline-tagged)
    - No separate thoughts/reasoning output field on the neutral Response for Gemini
    - Thought-filtering / thinking-budget options deferred (no functional options on NewGemini in v1)
antipatterns:
    - Filtering thought-flagged parts out of Gemini Response.Text by default
    - Adding a separate ThoughtsText/ReasoningText field to the neutral Response for Gemini
    - Calling stripThinkTags in the Gemini provider
---

This is the cross-module output contract the pre-work check flagged as load-bearing. The default differs from what the check recommended (filter) — the author landed on pass-through during implementation. The decision is `confidence: medium` because (a) the resolution reverses the check's lean without a recorded user confirmation, and (b) the gemini.go assembly logic is outside the captured diff and was taken from the author's log ("I just concatenate all parts' text").
