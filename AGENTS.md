# Decision-Driven Development — Agent Guidance

This repo follows Decision-Driven Development (DDD): decisions are documented
before code is written, and code review checks that a diff expresses a
decision rather than an accidental choice. Decision quality is the
bottleneck here, not code production rate.

## The Most Important Thing

**Distinguish intentional from accidental. Current from stale.**

Before assuming any pattern, structure, or behavior in this codebase is
intentional, check whether it's covered by a decision. If it isn't, treat it
as potentially accidental. Do not build on top of undocumented assumptions
without flagging them.

## Decision Store

Decisions live as markdown files with YAML frontmatter in `decisions/`. Each
file records one decision, principle, or process choice — including the
alternatives considered and why they were rejected. Query them with `decide
check` before starting any significant work.

`decide` is used here as an installed binary (this is not the `decide`
source repo, so there is no `go run .`). Install it with:

```sh
curl -fsSL https://decide.golbi.ai/install.sh | sh
```

golbi-ai/decide's source is a private repo, but its releases and this
installer are public — no token or `go install` needed.

## Before You Start Work

For any task beyond a trivial change:

1. Run `decide check "<description of what you're about to do>"` and read
   the output fully before writing any code. Pay attention to relevant
   decisions (constraints to respect), conflicts (your approach may
   contradict an existing decision), and gaps (areas with no decision
   coverage).
2. If `decide check` returns significant gaps, stop and flag them. Either
   get explicit guidance on how to fill the gap, or make an intentional,
   documented choice about it before writing code.
3. Run `decide log "<your reasoning>"` to record what you decided and why.
   Plain text, no special format needed — this feeds `decide capture` later.

**Never hand-author a file in `decisions/`.** Always run `decide check`
first, then `decide log`, then let `decide capture` generate the file. The
check output and log entries are the paper trail for why a decision was
made; a decision file without that trail has no retrievable reasoning.

The one sanctioned exception is mechanical migration: when a decision file
is copied from another repo's store verbatim except for a scripted path
rewrite (as happened at this module's extraction), that is migration
mechanics, not authoring.

## While You Work

Focus on writing good code — the check→log workflow handles decision
documentation before implementation. If something load-bearing comes up
mid-implementation that wasn't in the gap list from `check`, stop and
surface it. For smaller choices, `decide log` a quick note and keep moving;
`decide capture` processes these after the work is done.

## The Ambiguity Rule

When you encounter ambiguity, your default is to surface it, not resolve it
silently. Test: is this covered by an existing decision? If yes, follow it.
If no, and the decision is non-trivial, surface it rather than inferring
your way past it.

## What "Load-Bearing" Means

Treat these as load-bearing and be especially cautious about deciding them
on inference alone: the public API surface (`Provider`, `Runner`,
`Request`/`Response`, per-provider constructors — this is a versioned public
module, so a breaking change here has downstream consequences), the
env-var-free configuration contract, the billing-agnostic boundary (facts
and vendor-reported `Stats` only — no pricing, plans, or quotas), and
anything that changes how a supported CLI or HTTP provider is invoked.

## Before You Commit

```sh
go test ./...
decide dr
```

Both must be green. If a test fails, fix the code or the test — don't skip
or delete it. If you believe a test is wrong, explain why in a `decide log`
entry before changing it.

Then:

```sh
decide capture
git add -A && git commit
```

`decide capture` reads your pending check/log entries and the diff, creates
or updates decision files in `decisions/`, and cleans up its own working
files. Commit the resulting decision files alongside your code changes.

## Verify Before You Assert

Never state something as fact without checking it — a file exists, a test
passes, a function has a given signature. Run the command, read the file,
look at the actual output. "I believe X but have not verified" is fine;
stating X as fact without checking is not.

## Process Anti-Patterns

- **Asserting without verifying** — stating something as fact from memory or
  pattern-matching instead of checking the actual state.
- **Confident resolution of ambiguity** — picking an approach and proceeding
  without surfacing it because it "seems reasonable."
- **Scope creep through inference** — noticing something adjacent and
  "fixing" it without surfacing the decision. Note it for later triage.
- **Over-engineering for unknown future needs** — adding flexibility no
  decision requires. If there's no decision requiring it, build the simple
  thing.

## When You're Genuinely Stuck

State the ambiguity, the options you see with your current lean, and what
information would resolve it. Ask — do not proceed and hope for the best.
Hidden uncertainty producing a silent wrong decision is the failure mode
this whole process exists to prevent.
