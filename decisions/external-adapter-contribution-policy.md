---
id: external-adapter-contribution-policy
type: process
governs:
    - CONTRIBUTING.md
    - .github/ISSUE_TEMPLATE/adapter_proposal.yml
status: current
confidence: high
source: log
decision: |
    External agent-CLI and HTTP adapter contributions are accepted during v0.x, in-tree only,
    behind a deliberately high bar. A contributor must open a maintainer-acknowledged proposal
    issue before sending code. An accepted adapter fits the existing provider contract exactly —
    a complete provider-facts registry entry plus a concrete unexported type behind its own
    per-provider constructor on the shared unexported scaffold — adding no exported base type,
    framework, or plugin interface, no new module dependency, and no runtime env-var read, and
    shipping a build-tag-gated integration test that self-skips on an absent precondition. The
    policy sets the review bar for in-tree PRs; it does not promise an out-of-tree adapter SPI.
rationale: |
    The scaffold is intentionally unexported (agent-cli-shared-scaffold-unexported), so any
    contribution policy risked being read as a promise of a stable public adapter contract. Framing
    the policy as a review bar for in-tree PRs — not an SPI — keeps external contributions welcome
    without forcing the exported-framework question, which stays a case-by-case maintainer call. A
    mandatory proposal-first gate prevents a drive-by PR from forcing that question; the
    dependency-free and env-free gates hold the module's committed boundaries against well-meaning
    adapters; the integration-test gate preserves wire-format coverage while accommodating that fork
    PRs cannot see repo secrets, so a maintainer runs the live leg before merge.
alternatives_rejected:
    - option: Promise an out-of-tree adapter SPI or exported plugin framework
      reason: Trips agent-cli-shared-scaffold-unexported; speculative public surface for external adapters that do not yet exist.
    - option: Accept unsolicited adapter PRs with no proposal gate
      reason: A drive-by PR forces the scaffold-export decision; the proposal gate keeps it a deliberate maintainer call.
    - option: Refuse all external adapters during v0.x
      reason: Forgoes community provider coverage the in-tree bar can admit safely without expanding public surface.
triggers_review_if: |
    A genuine external need for an out-of-tree adapter contract appears (also
    agent-cli-shared-scaffold-unexported's trigger), or the v1.0 transition changes the
    contribution posture.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Contribution licensing terms (DCO / CLA / inbound=outbound) were explicitly left undecided as out of scope for this work; a future separately-scoped decision should settle them rather than leaving CONTRIBUTING silent by default.
    - Reinforces agent-cli-shared-scaffold-unexported without changing it — the policy is compatible precisely because it stays in-tree and exports no scaffold.
patterns:
    - Adapter-proposal issue template requiring maintainer acknowledgment before code
    - Contribution guidance requiring a complete provider-facts row plus a concrete unexported adapter type and per-provider constructor
    - Stated gates forbidding new module dependencies and runtime env-var reads for contributed adapters
    - Required build-tag-gated integration test with precondition self-skip per contributed adapter
antipatterns:
    - Contribution guidance promising an exported adapter base type, framework, or plugin interface
    - Inviting out-of-tree adapters built against a stable public contract
    - Accepting an adapter PR that adds a go.mod dependency or reads a runtime env var
---
