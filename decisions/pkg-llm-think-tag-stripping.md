---
id: pkg-llm-think-tag-stripping
type: decision
governs:
    - llm/openai.go
status: current
confidence: high
source: legacy
decision: |
    stripThinkTags removes <think>...</think> reasoning blocks from OpenAI-compatible Complete output. It is opt-in via the NewOpenAI WithStripThinkTags option, defaulting OFF. On an unterminated block, it returns text before the <think> tag. Stream deltas pass through raw. Anthropic, ClaudeCLI, and Gemini providers do not call stripThinkTags.
rationale: |
    Reasoning models (DeepSeek R1, Qwen thinking variants) emit chain-of-thought inside <think> blocks that break downstream XML/JSON parsers. Stripping in the provider keeps the caller contract clean without requiring callers to handle provider-specific output shapes.
    The default is OFF because a library should not silently modify model output. Callers feeding output to strict parsers (e.g., decide review) opt in explicitly via WithStripThinkTags; callers that want raw reasoning are not surprised by invisible transformation.
    The unterminated-block behavior (return text before <think>) was a bug fix. On truncated output (MaxTokens hit mid-reasoning), text after the open tag is an incomplete reasoning fragment; text before is the actual partial response.
    Stream deltas pass through raw regardless of the option: incremental stripping across delta boundaries requires accumulating the full response, eliminating latency benefit, and interactive consumers may want to render reasoning progress.
    Only OpenAI-compatible applies this stripping. The other providers separate reasoning structurally rather than emitting inline <think> tags: Anthropic exposes a dedicated thinking field; ClaudeCLI runs with --tools empty so reasoning blocks do not appear in output; Gemini delivers thinking as content parts flagged thought (see gemini-thinking-output-passthrough), not inline tags. stripThinkTags would be a no-op in those providers and applying it would falsely imply they emit the OpenAI inline-tag shape.
alternatives_rejected:
    - option: Always-on stripping for Complete (no opt-in)
      reason: |
        A library should not silently transform model output. Callers unaware of stripping may be surprised when reasoning content disappears. Opt-in via WithStripThinkTags is the least-surprising default.
    - option: Strip think tags from Stream delta text
      reason: |
        Requires accumulating all deltas before stripping, eliminating streaming latency benefit. Incorrect for interactive consumers that surface reasoning.
    - option: Return text after unterminated <think> tag
      reason: |
        Prior behavior; a bug. The post-tag text is incomplete truncated reasoning, not a usable response. Text before the tag is the correct partial response.
    - option: Return an error on unterminated think tags
      reason: |
        Unterminated blocks arise naturally when MaxTokens is hit mid-reasoning. Surfacing an error would conflate truncation with a real failure, complicating callers that already handle FinishReason=length.
    - option: Apply stripping in all non-OpenAI providers
      reason: |
        Anthropic, ClaudeCLI, and Gemini do not produce inline <think> tags in their text output paths (Anthropic uses a thinking field, ClaudeCLI runs --tools empty, Gemini uses thought-flagged parts). Applying the strip would be a no-op but adds coupling and a false impression that all providers emit reasoning in the inline-tag format.
triggers_review_if: |
    A future ClaudeCLI, Anthropic, or Gemini output mode emits inline <think> tags in the primary text field; or a streaming consumer needs stripped output at the Stream level.
supersedes: null
last_validated: 2026-06
patterns:
    - stripThinkTags called on Complete response text only when WithStripThinkTags is set, in openai.go
    - Stream handler passing text deltas to chanStream without stripping
    - Return value on unterminated block is text before the open think tag
    - stripThinkTags defined and called only within openai.go
antipatterns:
    - Calling stripThinkTags unconditionally (without checking WithStripThinkTags option)
    - Calling stripThinkTags on individual Stream delta strings
    - Returning reasoning text (after <think>) on an unterminated block
    - Calling stripThinkTags in anthropic.go, claude_cli.go, or gemini.go
mechanical_checks:
    - description: stripThinkTags called outside openai.go
      regex: stripThinkTags
      severity: contradicts
      files: llm/anthropic.go
    - description: stripThinkTags called outside openai.go
      regex: stripThinkTags
      severity: contradicts
      files: llm/claude_cli.go
    - description: stripThinkTags called outside openai.go
      regex: stripThinkTags
      severity: contradicts
      files: llm/gemini.go
---

The function applies iteratively: multiple `<think>...</think>` pairs are all stripped in one pass. The iteration terminates when no more `<think>` open tag is found; the remaining string (after all complete pairs are stripped) is returned.

The `before/after` terminology maps to `strings.Cut(s, "<think>")`: `before` is text preceding the open tag, `after` is text following it. On a terminated block, `strings.Cut(after, "</think>")` further divides into the reasoning content (discarded) and the continuation `rest` (appended to `before`). On an unterminated block, the `closed` bool from `strings.Cut` is false, and `before` (the real pre-block content) is returned directly.
