---
id: agentrouter-versioning-release-policy
type: process
governs:
    - go.mod
status: current
confidence: high
source: log
decision: |
    agentrouter ships as tag-driven v0.x semver starting at v0.1.0. Pre-1.0 there is no /vN
    major-version import-path convention: breaking changes are allowed in MINOR bumps with a
    release-note callout of what broke, while PATCH bumps stay additive and non-breaking.
    Downstream consumers pin the same tag and bump together, rather than floating on branch HEAD
    or a caret/tilde version range. Local co-development against an unreleased change uses a
    workspace-level go.work; a go.mod replace directive is for temporary local testing only and
    must never land in a commit.
rationale: |
    Tag-driven v0.x with breaking changes in MINOR bumps matches Go's pre-1.0 module convention —
    no /vN suffix, no stability promise yet — deferring a v1 commitment until the surface settles
    after extraction. Pinned lockstep bumps over floating HEAD or a version range keep each pre-1.0
    break explicit and reviewable rather than silently pulled. go.work over a committed replace
    directive keeps every repo's go.mod pointing at real tagged releases, so a machine-local path
    never leaks into history or breaks other clones.
alternatives_rejected:
    - option: Float consumers on branch HEAD or a caret/tilde version range
      reason: Pulls breaking pre-1.0 changes silently; pinned lockstep bumps keep each break explicit and reviewed.
    - option: Commit a go.mod replace directive for local co-development
      reason: Leaks a machine-local path into history and breaks other clones; go.work is the uncommitted workspace-level mechanism for this.
    - option: Release at v1.0.0 with strict semver immediately
      reason: The surface is still settling post-extraction; v0.x with MINOR-level breaks defers the stability promise until it stabilizes.
triggers_review_if: |
    The surface stabilizes enough to commit to v1.0.0 and strict semver, or a consumer needs to
    float against unreleased changes without a workspace.
supersedes: null
last_validated: 2026-07
mechanical_checks:
    - description: Committed go.mod replace directive (local-dev only, must not land)
      regex: ^replace\s
      severity: contradicts
      files: go.mod
---
