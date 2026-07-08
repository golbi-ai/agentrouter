---
id: pkg-llm-internal-claude-coexistence
type: decision
governs:
    - llm/**
status: current
confidence: high
source: legacy
decision: |
    All LLM execution lives in one package, pkg/llm: the claude CLI subprocess
    internals (invocation, settings/env isolation, model resolution, the no-output
    error sentinel, and the agentic Runner) sit as siblings of the Anthropic/OpenAI
    HTTP providers. The former internal/claude is dissolved in. With the import cycle
    gone, the claude CLI is just another Provider; single-shot execution is uniform
    through llm.Provider.Complete rather than a subscription-vs-HTTP code fork. The
    agentic Runner is a third public surface alongside Completer and Streamer.
rationale: |
    The two-package split existed for exactly one reason: pkg/llm's ClaudeCLI provider
    imported internal/claude, so internal/claude could not import pkg/llm back without a
    cycle — which forced backend dispatch up into internal/cli and kept the subscription
    path as a cross-package delegation. Folding internal/claude into pkg/llm removes the
    cycle at its root, so the delegation boundary and the dispatch bridge become pure
    overhead. The subprocess invariants the split protected are preserved as same-package
    code, not lost: settings/env isolation (claude-batch-settings-isolation,
    claude-subprocess-env-isolation), modelUsage stat-summing (review-stats-model-usage-sums),
    and a caller-supplied per-call timeout all still live on the claude-CLI code. The
    agentic Runner fits neither Completer nor Streamer — pkg-llm-provider-architecture's
    triggers_review_if anticipated a surface that does not fit that split — so it is
    admitted as a deliberate third public surface rather than forced into one interface.
alternatives_rejected:
    - option: Keep two packages with ClaudeCLI delegating across the boundary
      reason: Its sole justification (breaking the import cycle) disappears once internal/claude folds into pkg/llm; the boundary is then churn that buys nothing.
    - option: Force the agentic Runner to implement Completer or Streamer
      reason: It is multi-turn tool-use, not a single completion or token stream; a forced fit would distort both interfaces. A third surface is honest.
    - option: Leave the claude subprocess code in internal/claude and have pkg/llm keep delegating
      reason: Perpetuates the cycle workaround and the dispatch bridge for no remaining benefit now that the cycle can be removed outright.
triggers_review_if: |
    A fourth backend is added that fits neither the Provider (Completer/Streamer) surface
    nor the agentic Runner surface; or a consumer needs the claude subprocess code split
    back out of pkg/llm.
supersedes: null
last_validated: 2026-06
gaps_identified: []
patterns:
    - Claude CLI invocation, agentic Runner, and HTTP providers as siblings in one pkg/llm package
    - The claude CLI exposed as a Provider, selected and run identically to the HTTP providers
    - Single-shot execution flowing through llm.Provider.Complete with no subscription-vs-HTTP branch
    - The agentic Runner exported as a third public surface beside Completer and Streamer
    - Settings/env isolation and modelUsage stat-summing kept on the claude-CLI code as same-package functions
antipatterns:
    - A separate internal/claude package re-introduced to host the subprocess code
    - A cross-package delegation from pkg/llm back to a claude-only invocation module
    - A subscription-vs-HTTP execution fork in command call sites
    - Reimplementing the claude subscription path as a second subprocess outside pkg/llm
---
