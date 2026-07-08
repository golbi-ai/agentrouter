---
id: kiro-adapter-single-turn-runner
type: decision
governs:
    - llm/kiro_cli.go
status: current
confidence: high
source: log
decision: |
    kiro (AWS Kiro, binary kiro-cli) is admitted as an agent-CLI Provider+Runner in the
    agy-shaped degraded single-shot form: it emits plain text with no structured events, so tool
    calls are empty, stats nil, hit-turns false, and session id empty. The combined prompt is
    sent in one headless non-interactive call and stdout — ANSI-stripped and tolerant of a
    trailing usage footer — becomes the final message. Permission posture: trust-no-tools for
    read-only batch completions, trust-all-tools for agent runs, safe only because propagate's
    backend-agnostic post-hoc git scope check is the load-bearing boundary. Routing/auth env
    vars are stripped as a set, but kiro's OAuth tokens live in a sqlite db beside the
    executable that env overrides cannot detach, so credential isolation is an accepted,
    documented limitation.
rationale: |
    The shipped kiro version emits no structured run output (its json flag covers only
    list/info subcommands), so the agy degraded contract fits and per-decision turn/cost
    budgets fall back to wall-clock plus scope. trust-all for agent runs mirrors agy's
    skip-permissions reasoning: the post-hoc scope check bounds any backend regardless of its
    permission model, so trust-all is safe while trust-no-tools keeps batch completions
    read-only. Env is stripped as a set so a parent's kiro/AWS routing cannot misroute the
    subprocess; auth isolation is unavailable rather than chosen because kiro persists tokens
    on disk next to the binary and no env override detaches them. ANSI is stripped in-adapter
    because the color-off env var degrades but does not remove the escapes.
alternatives_rejected:
    - option: Parse kiro output as structured events
      reason: the shipped version emits plain ANSI text with no run-stream schema; there is nothing structured to parse.
    - option: Rely on env overrides to isolate kiro's auth
      reason: tokens live in a sqlite db beside the executable that KIRO_HOME/KIRO_DATA_DIR/LOCALAPPDATA do not detach; the subprocess always uses the user's login.
    - option: Use the color-off env var to clean output
      reason: it degrades escapes to a bare reset but does not remove them; the adapter must strip ANSI itself.
triggers_review_if: |
    kiro gains structured output (its agent-protocol subcommand or session JSONL transcripts)
    enabling tool/stat observability and turn budgets, or a way to detach its on-disk auth via
    environment.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Parallels agy-adapter-single-turn-runner and agy-subprocess-isolation; kiro's auth-isolation gap is stronger than agy's (env cannot detach it at all) and is an accepted, documented limitation.
patterns:
    - The kiro Runner sending one combined prompt headlessly and reading ANSI-stripped stdout as the final message
    - Empty tool calls, nil stats, false hit-turns for the degraded contract
    - trust-no-tools for batch completions, trust-all-tools for agent runs
    - kiro routing/auth env vars stripped as a set with the on-disk auth limitation documented
antipatterns:
    - Parsing kiro stdout as a structured event stream
    - Asserting cost, turn, or session stats from a kiro run
    - Claiming kiro's on-disk OAuth auth is env-isolated
    - Granting trust-all-tools to a batch completion path
---
