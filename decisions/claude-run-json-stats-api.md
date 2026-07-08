---
id: claude-run-json-stats-api
type: decision
governs:
    - llm/**
status: current
confidence: high
source: legacy
decision: |
    A stats-aware variant of the Claude entry point returns structured metadata (tokens, cost, duration) alongside the response text, while the plain-text entry point stays unchanged for callers that do not need stats. The metadata fields are best-effort (zero when the CLI omits them), and the stats type is named distinctly to avoid colliding with the package's neutral provider stats type.
rationale: |
    Returning stats from Run would require a breaking signature change across ~10 callers (check, capture, distill, init, consolidate) that have no use for stats. A parallel function RunJSON isolates the change to callers that need it. The CLIStats pointer (not value) means nil is distinguishable from zero stats, and callers that go through the plain-text Run path naturally receive nil without an empty struct. RunJSON forces OutputFormat to "json" regardless of what the caller set, because stats are only available in the JSON envelope — --print gives plain text only and exposes no metadata. When the claude subprocess code folded into pkg/llm, the former claude.Stats was renamed CLIStats because pkg/llm already exported a neutral Stats type for the provider surface.
alternatives_rejected:
    - option: Extend Run to return (string, *CLIStats, error)
      reason: Breaking change for all ~10 existing callers; those callers have no use for stats.
    - option: Add an out-param *CLIStats to Opts
      reason: Using a configuration struct as both input and output is confusing and non-idiomatic.
    - option: Name the variant RunWithStats
      reason: RunJSON communicates the mechanism (forces --output-format json); RunWithStats implies the JSON mode is hidden, but it is intentional and worth surfacing.
    - option: Keep the name Stats after the package move
      reason: pkg/llm already exports a neutral Stats type; reusing the name would collide. CLIStats marks the CLI-envelope-specific shape.
triggers_review_if: |
    A third caller needs stats but cannot tolerate --output-format json overhead, or a caller needs stats without switching to JSON mode.
supersedes: null
last_validated: 2026-06
---

RunJSON delegates to the shared internal `runRaw` function after forcing `opts.OutputFormat =
"json"`. Run does the same but unwraps only `Text`. `parseJSONResult` is the single parser for
the JSON envelope, extracting `result`, `is_error`, `cost_usd`, `duration_ms`, `duration_api_ms`,
and `num_turns`. CLIStats fields are best-effort: older CLI versions omit them and the zero value
is returned without error.

The existing `parseJSONResponse([]byte) (string, error)` is kept for backward compatibility with
tests that call it directly; it delegates to `parseJSONResult` and unwraps Text.
