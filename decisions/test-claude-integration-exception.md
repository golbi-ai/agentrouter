---
id: test-claude-integration-exception
type: decision
governs:
    - llm/**_test.go
status: current
confidence: high
source: legacy
decision: |
    Integration tests that invoke the real Claude CLI subprocess are permitted in the claude-CLI package (pkg/llm), gated behind DECIDE_INTEGRATION=1, and skipped by default in go test and CI.
rationale: |
    test-claude-boundary-strategy prohibits subprocess calls in tests because they are slow, non-deterministic, and unavailable offline. Its triggers_review_if clause anticipated exactly this case: "non-trivial response parsing added that would benefit from contract-validation tests against the real CLI." The Stats/Usage JSON parsing added for review session stats is that case — the struct fields must match the actual CLI JSON schema, and a pure-unit test cannot detect schema drift. A gated integration test satisfies both concerns: the boundary is preserved for normal go test and CI runs, while deliberate schema-checking is available when needed.
alternatives_rejected:
    - option: Keep test-claude-boundary-strategy as a hard rule with no exceptions
      reason: The triggers_review_if clause was written precisely because the authors anticipated this case. Treating it as a hard rule leaves CLIStats struct drift undetectable until production failures.
    - option: Use a Go build tag instead of an env var gate
      reason: Build tags require go test -tags integration and are harder to discover; an env var is simpler for one-off runs and self-documents in the skip message.
triggers_review_if: |
    A second integration test that invokes the Claude CLI is added outside the claude-CLI package, suggesting the pattern should be generalized to a repo-wide integration test strategy rather than remaining package-local.
supersedes: null
last_validated: 2026-07
---

`TestCLIJSONSchema` is the canonical example of this pattern. It calls the unexported stream-json batch runner (`runStreamJSON`, the path behind `Complete`) against a real Claude session and asserts all `CLIStats` and `Usage` fields are populated, re-runs with raw `exec.Command` to verify every field the structs depend on is present, and logs unrecognized fields with `t.Logf("NOTE: ...")` so future CLI schema additions surface without failing the test. The test skips automatically when `DECIDE_INTEGRATION != "1"` (or its `AGENTROUTER_INTEGRATION` alias is unset) or when `claude` is not on PATH. The test lives in `pkg/llm` after the consolidation that dissolved the former `internal/claude` package.
