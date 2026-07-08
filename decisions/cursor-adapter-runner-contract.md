---
id: cursor-adapter-runner-contract
type: decision
governs:
    - llm/cursor_cli.go
status: current
confidence: high
source: log
decision: |
    cursor is admitted as an agent-CLI Provider+Runner whose stream-json run stream is
    partially structured: it yields a session id, tool events, per-run token usage, and
    wall-clock durations, but no USD cost and no turn count, so those budgets cannot fire
    and the wall-clock timeout plus post-hoc git scope check are the budget floor. Batch
    completions use a read-only ask mode; agent runs force edits under cursor's
    workspace-trust gate and pin the workspace via the subprocess cwd. cursor exposes no
    system-prompt flag, so a system prefix is prepended to the user prompt. Routing/auth env
    vars are stripped as a set; the platform app-data directory holding cursor's auth cannot
    be stripped. Subscription-backed, so the one-time ToS notice fires.
rationale: |
    cursor reports tokens and durations but neither cost nor turns, placing it between the agy
    degraded case and a fully structured runner — surfacing the token/duration stats it does report
    while accepting that cost and turn budgets fall back to wall-clock. Both the trust gate and the
    force flag are required headless: the trust gate exits non-zero without opt-in even in read-only
    ask mode, and edits are silently dropped without the force flag. The spawn holds a short
    wait-delay after kill because cursor-agent runs behind a shell-shim-to-node chain and killing
    the shim orphans the node grandchild that holds the I/O pipes. Auth isolation is partial because
    cursor's credentials live in the platform app-data directory, which cannot be stripped without
    breaking the subprocess entirely.
alternatives_rejected:
    - option: Treat cursor as reporting no stats (agy-style)
      reason: its terminal result event carries token usage and durations worth surfacing, so degrading it throws away real accounting.
    - option: Pass a system prompt via a dedicated flag
      reason: cursor exposes no system-prompt flag; the prefix is folded into the user prompt instead.
    - option: Rely on a workspace flag for scoping
      reason: cursor binds the workspace from the subprocess cwd, so a separate flag is unnecessary and the post-hoc check enforces the scope.
    - option: Keep cursor batch calls outside the shared transient-retry policy (the original stance, now reversed)
      reason: superseded — the shared retry was extended to the agent-CLI spawn seam so cursor's batch Complete now inherits it; only the workspace-mutating agentic Run stays single-attempt. See body.
triggers_review_if: |
    cursor begins reporting USD cost or a turn count (enabling those budgets), adds a turn-cap or
    system-prompt flag, or changes its stream-json event schema.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Model resolution follows byo-key-model-resolution-per-backend's agy posture (explicit > constructor > DECIDE_MODEL > omitted, deferring an empty value to cursor's account default).
    - Parallels opencode/codex (structured) but reports fewer stats (no cost, no turns); the shared wall-clock/scope floor applies.
    - Batch-retry exclusion reversed — see body. cursor's batch Complete now inherits the shared agent-CLI transient retry ([[llm-transient-failure-retry]]); the earlier "cursor stays outside the retry policy" stance no longer holds.
patterns:
    - The cursor Runner parsing stream-json into a session id, tool calls, token usage, and durations
    - Batch completions in read-only ask mode, agent runs forcing edits under the workspace-trust gate
    - The agent workspace pinned via the subprocess cwd
    - A system prefix prepended to the user prompt because cursor has no system-prompt flag
    - cursor routing/auth vars stripped as a set with the app-data auth dir documented as unstrippable
    - A short post-kill wait so the orphaned node child releases the I/O pipes
    - cursor batch Complete routed through the shared agent-CLI transient-retry seam; the agentic Run path never replayed
antipatterns:
    - Treating cursor as a nil-stats degraded runner and dropping its token/duration stats
    - Asserting USD cost or a turn count from a cursor run
    - Spawning cursor agent runs without both the trust and force flags
    - Killing the cursor shim without the wait-delay, orphaning the node child on the I/O pipes
    - Replaying cursor's workspace-mutating agent Run on a transient failure
---

## Auth isolation limitation

Env-var stripping isolates routing/auth for the subprocess, but cursor's credentials live in
the platform app-data directory, which cannot be stripped without breaking the subprocess
entirely. Partial auth isolation is therefore an accepted limitation of this adapter.

## Batch-retry exclusion (reversed)

The original contract kept cursor's batch calls outside the shared LLM transient-retry
policy, on the reasoning that the policy was scoped to claude-CLI and HTTP providers only.
That exclusion was reversed: the shared retry was extended to the agent-CLI spawn seam so
every adapter's batch completion inherits it ([[llm-transient-failure-retry]]), because a
single transient 429 during a concurrency-4 map-reduce fan-out otherwise fails the whole
command. cursor's batch `Complete` therefore retries under the shared bounded budget; only
the workspace-mutating agentic `Run` path stays single-attempt (replaying a run that may
have already edited the tree is unsafe).
