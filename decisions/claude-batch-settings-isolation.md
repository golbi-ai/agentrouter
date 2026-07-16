---
id: claude-batch-settings-isolation
type: decision
governs:
    - llm/*.go
status: current
confidence: high
source: legacy
decision: |
    The batch entry points (the blocking Run and the unexported stream-json batch runner behind Complete) unconditionally pass --setting-sources project,local to the claude CLI, isolating decide's batch subprocess calls from the user's ~/.claude/settings.json. BuildArgs() (used by interactive streaming chat) is unchanged.
rationale: |
    ~/.claude/settings.json is designed for interactive Claude Code sessions. A user-level Stop hook in that file fires after every claude subprocess finishes, observes git state (uncommitted or unpushed files), exits non-zero with advisory text, and the subprocess Claude integrates that feedback into its response — replacing the requested structured output with hook-driven commentary. This is a categorical problem: user-level interactive config must never influence decide's batch subprocess behavior. Treating it as a per-incident surface issue (detect-and-warn) would produce false positives, require per-incident user intervention, and leave the root cause unaddressed.
alternatives_rejected:
    - option: Detect hook interference via heuristic string matching on subprocess output
      reason: Brittle — legitimate LLM output may contain phrases that match hook patterns. Treats a categorical failure mode as a per-incident surface condition, forcing user intervention every time a hook fires.
    - option: Document the conflict and instruct users to disable hooks
      reason: Users cannot know in advance which hooks interfere with decide. Creates a recurring support burden and places the fix on users rather than the tool.
triggers_review_if: |
    The --setting-sources flag is removed or its semantics change in a future claude CLI release; or a legitimate documented use case emerges where users need user-level settings to influence decide's batch subprocess behavior.
supersedes: null
last_validated: 2026-07
---

## Discovery context

The issue was surfaced during end-to-end testing of `decide consolidate --extract`. A Stop hook in the developer's `~/.claude/settings.json` fired after each per-theme subprocess call, observed uncommitted files in the working tree, and exited 2 with advisory feedback. The subprocess Claude integrated this feedback as if it were part of its task, returning hook commentary instead of the requested decision file frontmatter. All per-theme parse attempts failed silently.

## Scope boundary

- **Batch entry points (`Run()` and `runStreamJSON()`, via the shared batch policy)**: Force `IsolateSettings: true`. These are the batch entrypoints for all workflow commands — check, capture, consolidate, extract, review, init, distill. Structured output is their contract; user-level session config is inappropriate for all of them.
- **`BuildArgs()`**: Unchanged. Used by streaming interactive chat where the user is the principal and their settings should apply.

These functions live in `pkg/llm` (the single invocation home, `claude-invocation-module`) after the consolidation that absorbed the former `internal/claude` package.

## Trade-off

Any contributor who intentionally customized user-level Claude settings to influence decide's batch invocations (e.g., a preferred model or system prompt) will find those settings silently ignored after this change. This is accepted: that path was never documented or supported. Decide's batch calls always construct their own complete prompts and rely on structured output; interactive-session customization was never an appropriate interface for influencing them.
