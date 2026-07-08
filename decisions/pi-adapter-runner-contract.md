---
id: pi-adapter-runner-contract
type: decision
governs:
    - llm/pi_cli.go
status: current
confidence: high
source: log
decision: |
    pi (pi coding agent, binary pi) is admitted as an agent-CLI Provider+Runner and is the one new
    adapter with a fully populated stat set: its JSONL run stream yields a session id, per-turn
    token usage AND USD cost, a turn count, and paired tool events, so per-decision token and cost
    accounting both work; only the hard turn cap is unmapped (no turn-cap flag, hit-turns always
    false, wall-clock timeout plus post-hoc scope check the floor). pi is BYO-key — it authenticates
    from its own key store, contributes no credential env var, and is exempt from the subscription
    ToS notice like the opencode bridge. pi has no permission system by design, so its isolation
    posture is a set of hygiene flags disabling sessions, extensions, skills, prompt-templates,
    context-files, approvals, and update/telemetry network calls, with batch completions
    additionally tool-disabled. Provider routing/auth env vars are stripped as a set so pi
    authenticates deterministically from its own store. Because json mode exits zero even on model
    errors, run success is judged from the final assistant stop reason, not the exit code.
rationale: |
    pi reports cost as well as tokens, so admitting it fully structured preserves both per-decision
    budgets — the richest of the new adapters. It is classified BYO-key rather than subscription
    because it has no consumer-subscription login and authenticates from its own key store, so it
    follows the opencode exemption from the ToS notice. pi ships no permission or sandbox model at
    all, so isolation cannot come from a permission mode; the hygiene flags close the
    extension/config/network attack surface instead, and read-only batch completions additionally
    disable tools. Judging success from the assistant stop reason rather than the exit code is
    forced by pi returning zero on model errors in json mode — the exit code is not a reliable
    failure signal there.
alternatives_rejected:
    - option: Treat pi as a degraded runner with nil stats
      reason: pi's message-end events report tokens and USD cost; degrading it discards both budgets it could otherwise honor.
    - option: Classify pi as subscription-backed
      reason: it has no consumer-subscription login and authenticates from its own BYO key store, so the ToS notice does not apply.
    - option: Trust the json-mode exit code for run success
      reason: pi exits zero on model errors in json mode, so the final assistant stop reason is the only reliable failure signal.
    - option: Rely on a permission mode for isolation
      reason: pi has no permission system; the hygiene flag set is the whole isolation posture.
triggers_review_if: |
    pi gains a turn-cap flag (enabling hard turn enforcement) or a tool-allowlist surface, changes
    its JSONL event schema, or adds a consumer-subscription login mode that would reclassify it as
    subscription-backed.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Model resolution follows byo-key-model-resolution-per-backend's agy posture (explicit > constructor > DECIDE_MODEL > omitted, provider-prefixed ids deferring an empty value to pi's default).
    - Parallels opencode-adapter-runner-contract but reports USD cost as well as tokens; the shared wall-clock/scope floor still applies since pi has no turn cap.
patterns:
    - The pi Runner parsing its JSONL stream into a session id, summed token+cost usage, a turn count, and paired tool calls
    - pi classified BYO-key (own key store, no credential env var) and exempt from the ToS notice
    - The hygiene flag set as pi's entire isolation posture, with batch completions additionally tool-disabled
    - Run success judged from the final assistant stop reason, not the json-mode exit code
    - Provider routing/auth vars stripped as a set so pi authenticates from its own store
    - The workspace bound via the subprocess cwd with no directory flag
antipatterns:
    - Treating pi as a nil-stats degraded runner and discarding its cost/token accounting
    - Firing the subscription ToS notice for BYO-key pi
    - Trusting the json-mode exit code instead of the assistant stop reason for run success
    - Relying on a permission mode pi does not have instead of the hygiene flags
---
