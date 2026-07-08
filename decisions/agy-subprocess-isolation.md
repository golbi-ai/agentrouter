---
id: agy-subprocess-isolation
type: decision
governs:
    - llm/agy_cli.go
status: current
confidence: high
source: log
decision: |
    Every agy subprocess decide spawns runs with Google/Gemini routing and authentication
    environment variables stripped as a set — the Gemini and Google API keys, the Google Cloud
    project, and the application-credentials path — so the subprocess uses agy's own configured
    endpoint and credentials, never ones inherited from the surrounding process. agy exposes no
    setting-sources equivalent, so its user-level config and hooks are not isolated; this is an
    accepted, documented limitation, unlike the claude adapter which isolates user settings.
rationale: |
    The failure mode is the same categorical one claude-subprocess-env-isolation guards: an
    agent harness that sets Google/Gemini routing or auth vars for its own purposes would
    silently redirect decide's agy calls to the wrong endpoint or credential. The vars are
    stripped together because a caller routing to a third party sets key, project, and
    credentials as a group; partial stripping risks pairing decide's intended endpoint with
    foreign auth. Settings isolation is unavailable rather than chosen: agy has no flag
    analogous to claude's setting-sources isolation. Blocking the adapter over that gap was
    rejected because the post-hoc working-tree scope check still bounds what agy can change, so
    the limitation is accepted and documented instead of forfeiting the adapter.
alternatives_rejected:
    - option: Strip only the Gemini API key
      reason: A caller routing to a third party sets key, project, and credentials together; leaving the project or credentials vars risks pairing decide's endpoint with foreign auth.
    - option: Block the agy adapter until a settings-isolation equivalent exists
      reason: agy ships no setting-sources flag; gating on it forfeits the adapter for a limitation the backend-agnostic scope check already mitigates.
triggers_review_if: |
    agy adds a setting-sources-equivalent flag (enabling the user-settings isolation the claude
    adapter has), or changes which environment variables configure its routing and auth.
supersedes: null
last_validated: 2026-06
gaps_identified:
    - Parallels claude-subprocess-env-isolation and claude-batch-settings-isolation (untouchable) at the agy backend; the settings-isolation half has no agy analogue and is an accepted gap, not a met invariant.
patterns:
    - The agy subprocess env set from a filtered environment that drops the Google/Gemini auth and routing vars
    - Routing and auth vars stripped together as a set, not individually
    - agy user-level settings/hooks left un-isolated as a documented limitation
antipatterns:
    - Spawning agy with inherited os.Environ() (cmd.Env unset)
    - Stripping only the Gemini API key while leaving the Google project or credentials vars
    - Claiming agy isolates user-level settings the way the claude adapter does
---
