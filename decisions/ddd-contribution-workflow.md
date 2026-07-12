---
id: ddd-contribution-workflow
type: process
governs:
    - CONTRIBUTING.md
status: current
confidence: high
source: log
decision: |
    Decision-Driven Development is binding on all contributors, external humans included, not
    agents only. Before any non-trivial change a contributor runs a decision-store check and
    reads its full output; records reasoning as choices are made; and runs capture before
    committing so each decision file lands with its check/log trail attached. Files under the
    decision store are never hand-authored or hand-edited. The sole exception is mechanical
    migration that carries its own prior captured sanction, and any such exception must itself
    be captured rather than assumed.
rationale: |
    The store's value is the retrievable reasoning trail, so authorship must flow through
    check→log→capture rather than direct editing. Hand-authoring produces plausible files with
    no record of alternatives considered — the exact anti-pattern the workflow prevents.
    Documenting after merge lets reasoning drift or vanish, leaving reviewers unable to tell an
    intentional diff from an accidental one. Keeping the mandate as agent-only guidance would
    exempt external human contributors — precisely the class where silent drift is most likely —
    so the rule is lifted out of agent guidance and into the contributor contract.
alternatives_rejected:
    - option: Hand-author decision files directly
      reason: Produces plausible-looking decisions with no paper trail and invites post-hoc rationalization of an already-made choice.
    - option: Document decisions after the work merges
      reason: Reasoning drifts or is lost by then; reviewers cannot distinguish intentional from accidental choices in the landed diff.
    - option: Keep the workflow as agent-only guidance
      reason: External human contributors become the one author class exempt from the trail requirement, exactly where the store is most at risk of drift.
triggers_review_if: |
    The decision store's authoring tooling changes such that hand-editing gains a sanctioned
    path, or the check→log→capture sequence is restructured.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Co-governs CONTRIBUTING.md alongside external-adapter-contribution-policy by design; each owns a distinct process contract (adapter-acceptance bar vs. decision workflow) and neither extends the other.
patterns:
    - Contributor guidance mandating a decision-store check before non-trivial work
    - Guidance requiring capture-before-commit so decision files carry their check/log trail
    - An explicitly stated mechanical-migration exception that must itself be captured
antipatterns:
    - Contributor guidance permitting or instructing direct authoring of decision-store files
    - Deferring decision documentation until after a change is merged
    - Scoping the decision workflow to agents only, exempting human contributors
---
