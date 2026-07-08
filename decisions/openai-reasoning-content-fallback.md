---
id: openai-reasoning-content-fallback
type: decision
governs:
  - llm/openai.go
status: current
confidence: high
decision: |
  When an OpenAI-compatible blocking completion response carries empty message content,
  the provider falls back to provider-specific reasoning fields — DeepSeek-native first,
  OpenRouter-normalized second — before returning empty text. Think-tag stripping applies
  to the resolved text regardless of which field sourced it. FinishReason is unaffected
  by the field-selection path.
rationale: |
  Reasoning models (DeepSeek R1 and similar) sometimes return empty content with all
  output in a provider-specific reasoning field. Streaming already surfaces this via
  content deltas; leaving blocking completions to return empty text was an asymmetry —
  callers could not distinguish "model produced nothing" from "model produced output in
  a reasoning field." The fallback is a provider-quirk workaround: the single authoritative
  text output field per pkg-llm-api-surface is unchanged; the field-selection logic is
  hidden inside the provider. Think-tag stripping is unchanged at its existing call site —
  reasoning fields don't carry think-tag wrappers, making stripping a near-no-op on
  the fallback path.
alternatives_rejected:
  - option: Add a separate ReasoningText field to Response
    reason: Forces every caller to check two fields; one authoritative output field is the correct contract per pkg-llm-api-surface.
  - option: Return an error when content is empty
    reason: Callers cannot distinguish empty output from reasoning-field output; hard errors make reasoning models unusable.
  - option: Fix only in streaming; leave blocking completions returning empty text
    reason: Callers cannot substitute streaming for synchronous use cases; the asymmetry must be fixed in blocking completions.
triggers_review_if: |
  Anthropic or ClaudeCLI begin returning output in reasoning fields with empty content; or
  OpenRouter normalizes reasoning output into message.content, making the fallback dead code.
supersedes: null
last_validated: 2026-06
gaps_identified: []
patterns:
  - Text selection tries message content before provider-specific reasoning fields
  - Think-tag stripping called on resolved text after field selection, not conditionally per source field
  - Unit tests covering all three selection branches — content wins, DeepSeek-native fallback, OpenRouter-normalized fallback
  - No separate reasoning output field on the neutral Response type
antipatterns:
  - Returning empty text when provider reasoning fields contain output
  - Conditionally skipping think-tag stripping when a reasoning field is the source
  - Promoting reasoning content to a new field on the neutral Response or pkg-llm-api-surface types
mechanical_checks:
  - description: Reasoning fallback fields present in OpenAI Complete response struct
    regex: 'json:"reasoning_content"'
    severity: aligns
    files: llm/openai.go
---
