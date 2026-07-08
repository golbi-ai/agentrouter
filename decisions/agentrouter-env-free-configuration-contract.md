---
id: agentrouter-env-free-configuration-contract
type: decision
governs:
    - llm/**
status: current
confidence: high
source: log
decision: |
    agentrouter reads no environment variable for library configuration — every model, API key,
    and routing choice is passed explicitly as a constructor or per-call argument. Whether and how
    to expose an env-var override belongs entirely to the calling application's command layer. The
    module's behavior is a pure function of its arguments. The sole retained env convention is the
    live-CLI integration-test gate, which is a test concern, not runtime configuration.
rationale: |
    A runtime library that reads its own configuration env vars couples it to one application's
    configuration policy and makes its behavior depend on ambient process state a caller cannot
    see. Passing everything explicitly keeps behavior caller-controlled and testable. Override
    policy — naming, precedence, defaults — is left to the consumer, where it can differ per
    application. This was chosen over swapping a decide-branded override for a neutral one: for a
    standalone public module, env-free is a stronger neutral posture than any branded alias.
alternatives_rejected:
    - option: Read a vendor-neutral env var as the module's model override
      reason: Any configuration env read couples the library to application policy and hides behavior behind ambient state; explicit arguments keep it caller-controlled.
    - option: Keep a decide-branded env var as the module's config source
      reason: Brands a standalone module to one consumer; configuration belongs in the caller regardless of naming.
triggers_review_if: |
    A consumer needs the module to resolve configuration from the environment itself rather than
    from explicit arguments.
supersedes: null
last_validated: 2026-07
gaps_identified:
    - Extends pkg-llm-vendor-neutral-extraction-prep, which established the env-free posture as pre-extraction prep; this restates it as the standalone module's committed contract now that extraction has landed (that decision's extraction-lands trigger has fired).
patterns:
    - Model, API key, and routing passed as explicit constructor or per-call arguments
    - No environment read for configuration in the library's runtime paths
    - The integration-test gate the only env read, confined to test files
antipatterns:
    - Reading a model, key, or routing env var in a library runtime path
    - Defaulting configuration from ambient process environment
    - A decide- or vendor-branded configuration env var inside the module
---
