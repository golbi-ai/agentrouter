---
id: codex-adapter-runner-contract
type: decision
governs:
    - llm/codex_cli.go
status: current
confidence: high
source: log
decision: |
    codex (OpenAI Codex CLI, binary codex) is admitted as an agent-CLI Provider+Runner with a
    structured Runner: its JSONL run stream yields a session id, per-turn token usage, and tool
    events, so per-decision token accounting works — but it reports no USD cost (cost stays zero)
    and exposes no turn-cap flag (hit-turns always false; the wall-clock timeout and post-hoc git
    scope check are the budget and scope floor). Batch completions run in a read-only sandbox that
    may run anywhere; agent runs use a workspace-write sandbox that keeps codex's own
    trusted-directory guard, and the agent workspace is pinned via an explicit directory flag
    because codex ignores the subprocess cwd. Routing/auth env vars, including the home-dir
    override, are stripped as a set so auth falls back to the user's own login; user-level codex
    config is not isolated (accepted limitation). Subscription-backed, so the one-time ToS notice
    fires.
rationale: |
    codex reports session, tokens, and tool events, so admitting it as structured preserves real
    token accounting rather than discarding it as the agy degraded case does; only USD cost and a
    hard turn cap stay unmapped because codex surfaces neither. The read-only/workspace-write split
    maps codex's own sandbox onto decide's batch-vs-agent posture: completions can run outside a
    git repo, while agent runs keep codex's trusted-directory guard, which costs nothing because
    propagate always runs at a git root and layers a free extra boundary under the post-hoc scope
    check. Stripping the home-dir override (not just the API-key vars) is load-bearing — it defeats
    a parent agent redirecting codex's auth/config, and codex then falls back to the user's own
    store. Config isolation is unavailable because the config-ignore flag would also discard the
    user's trust posture, so it is accepted rather than chosen.
alternatives_rejected:
    - option: Treat codex as an agy-style degraded runner with nil stats
      reason: codex reports session, per-turn tokens, and tool events; degrading it discards the token accounting the budgets depend on.
    - option: Skip the trusted-directory guard on agent runs
      reason: propagate runs at a git root, so the guard costs nothing and adds a boundary layered under the post-hoc scope check; disabling it forfeits that for no benefit.
    - option: Rely on the subprocess cwd for the agent workspace
      reason: codex binds the workspace from its own directory flag and ignores the process cwd; only passing it explicitly pins the scope the post-hoc check enforces.
    - option: Use the config-ignore flag to isolate user-level codex config
      reason: it would also discard the user's own trust posture; leaving user config to apply is the accepted limitation instead.
triggers_review_if: |
    codex adds a turn-cap flag or begins reporting USD cost (enabling hard turn / soft cost
    budgets), changes its JSONL event schema, or gains a config-isolation flag that preserves the
    user's trust posture.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Parallels opencode-adapter-runner-contract (structured) and diverges from kiro/agy (degraded); the shared backend-agnostic scope/wall-clock floor applies to all.
    - Model resolution follows byo-key-model-resolution-per-backend's agy posture (explicit > constructor > DECIDE_MODEL > omitted, deferring an empty value to codex's own default).
patterns:
    - The codex Runner parsing its JSONL stream into a session id, summed per-turn token usage, and tool calls
    - Batch completions in a read-only sandbox, agent runs in a workspace-write sandbox that keeps the trusted-directory guard
    - The agent workspace pinned via an explicit directory flag, not the subprocess cwd
    - codex routing/auth vars including the home-dir override stripped as a set so auth falls back to the user's own login
    - Prompt delivered on stdin so argv stays flag-only
    - Subscription classification firing the one-time ToS notice
antipatterns:
    - Treating codex as a nil-stats degraded runner and skipping token accounting
    - Asserting USD cost or a turn count from a codex run
    - Skipping the trusted-directory guard on agent runs
    - Scoping the agent workspace via the subprocess cwd instead of the explicit directory flag
    - Leaving codex's home-dir override env var unstripped
    - Treating cached input tokens as additive to input tokens rather than a subset
---
