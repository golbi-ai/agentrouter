# agentrouter

A single Go interface over agent CLIs (claude, opencode, codex, cursor-agent,
pi, kiro-cli, agy) and HTTP LLM providers (Anthropic, OpenAI-compatible
endpoints, Gemini) — one `Provider` to construct, one `Request`/`Response`
shape to program against, regardless of which backend answers the call.

The library is billing-agnostic: it constructs providers, routes requests,
and reports each vendor's own usage counters faithfully (including
vendor-reported cost, where the vendor reports one). It has no concept of
pricing plans, metering, or subscription-terms judgments — that policy
belongs in the calling application.

## Install

```sh
go get github.com/golbi-ai/agentrouter/llm
```

## Quickstart

### Batch completion

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/golbi-ai/agentrouter/llm"
)

func main() {
	// The library reads no environment variables itself; resolving
	// ANTHROPIC_API_KEY here is this program's choice, not the library's.
	p, err := llm.NewAnthropic(os.Getenv("ANTHROPIC_API_KEY"), "claude-sonnet-4-6")
	if err != nil {
		log.Fatal(err)
	}

	resp, err := p.Complete(context.Background(), llm.Request{
		Messages: []llm.Message{
			{Role: llm.RoleUser, Content: "Say hello in one sentence."},
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(resp.Text)
}
```

`NewOpenAI(baseURL, apiKey, model string, opts ...OpenAIOption)` works the
same way against any OpenAI-compatible Chat Completions endpoint (OpenAI
itself, Ollama, OpenRouter, DeepSeek, vLLM, ...). Every constructor takes the
model as an explicit argument — see [Configuration](#configuration).

### Agentic runs

Agent-CLI providers (claude, agy, opencode, codex, cursor, pi, kiro)
additionally implement `Runner`, reached by a type assertion on the
constructed `Provider`:

```go
p := llm.NewClaudeCLI("") // empty model defers to the package default

runner, ok := p.(llm.Runner)
if !ok {
	log.Fatal("provider does not support agentic runs")
}

result, err := runner.Run(llm.AgentOpts{
	UserPrompt:   "List the Go files in the current directory.",
	AllowedTools: []string{"Bash(ls:*)"},
	MaxTurns:     4,
})
if err != nil {
	log.Fatal(err)
}
fmt.Println(result.FinalMessage)
```

The claude CLI additionally exposes a lower-level, "you own the args" escape
hatch — `Opts`, `BuildArgs`, `ClaudeEnv`, `Run` — for callers that need full
control over the invocation instead of going through `Provider`/`Runner`.
See the `llm` package doc comment for details.

## Providers

`llm/facts.go` is the source of truth for this table (`ProviderFacts`); the
columns below mirror its fields.

| ID          | Kind       | Binary        | Auth              |
|-------------|------------|---------------|-------------------|
| `claude`    | agent-cli  | `claude`      | own CLI login     |
| `opencode`  | agent-cli  | `opencode`    | own login or caller-supplied key (BYO-key bridge) |
| `codex`     | agent-cli  | `codex`       | own CLI login     |
| `cursor`    | agent-cli  | `cursor-agent`| own CLI login     |
| `pi`        | agent-cli  | `pi`          | own CLI login     |
| `kiro`      | agent-cli  | `kiro-cli`    | own CLI login     |
| `agy`       | agent-cli  | `agy`         | own CLI login     |
| `anthropic` | http       | —             | caller-supplied API key |
| `openai`    | http       | —             | caller-supplied API key |
| `gemini`    | http       | —             | caller-supplied API key |

"agent-cli" providers shell out to an installed, authenticated CLI binary;
"http" providers call a vendor HTTP API directly with a key you supply at
construction. `ProviderFacts` also carries a `ModelResolution` category
(package-default / CLI-default / caller-required) describing how each
provider fills in a model when none is passed — see the field's doc comment.

## Configuration

This library reads no environment variables for configuration. Models and
API keys are explicit constructor/call arguments; there is no ambient
default-provider or default-model lookup. If your application wants an
environment-variable override (a default model, a routing key), resolve it
yourself and pass the result in — that policy belongs to the calling
application, not this library.

The one exception is test scaffolding, not library configuration: gated live
integration tests read `DECIDE_INTEGRATION` / `AGENTROUTER_INTEGRATION` and a
handful of provider credential variables. See [Testing](#testing).

## Testing

**Unit suite** — no network, no subprocesses, no credentials:

```sh
go test ./...
```

One exception runs inside this suite by default but self-skips: pass
`DECIDE_INTEGRATION=1` or `AGENTROUTER_INTEGRATION=1` with a `claude` binary
on `PATH` to also run `TestCLIJSONSchema`, which invokes the real claude CLI
and validates the JSON envelope Stats/Usage parsing depends on.

**Live integration suite** — real provider/CLI round-trips, behind the
`integration` build tag:

```sh
go test -tags integration -run TestIntegration -v ./llm/
```

Each test skips on its own unless its precondition holds, so the command
above is safe to run with nothing configured:

| Test                          | Precondition                                         |
|--------------------------------|-------------------------------------------------------|
| `TestIntegrationClaudeCLI`     | `claude` on `PATH`                                     |
| `TestIntegrationOpenAICompatible` | `OPENROUTER_API_KEY` set                            |
| `TestIntegrationOpencode`      | `opencode` on `PATH` and `OPENROUTER_API_KEY` set (BYO-key bridge) |
| `TestIntegrationAnthropic`     | `ANTHROPIC_API_KEY` set                                |
| `TestIntegrationGemini`        | `GEMINI_API_KEY` set                                   |
| `TestIntegrationCodex`         | `codex` on `PATH` and logged in                        |
| `TestIntegrationCursor`        | `cursor-agent` on `PATH` and authenticated             |
| `TestIntegrationKiro`          | `kiro-cli` on `PATH` and logged in                     |
| `TestIntegrationPi`            | `pi` on `PATH` with `~/.pi/agent/auth.json` present    |

CI runs this suite on every PR with `OPENROUTER_API_KEY` set from a repo
secret (a `:free` OpenRouter model costs nothing per token); every other
precondition is unmet on the runner, so those tests skip there and only run
locally or with additional secrets configured.

## Versioning

This module is pre-1.0 (`v0.x`) and follows semver within that constraint:
releases are tag-driven starting at `v0.1.0`, minor version bumps may
contain breaking changes (called out in release notes), and patch bumps are
always additive/non-breaking. There is no stability guarantee across minor
versions until `v1.0.0`.

Downstream consumers (`decide`, `decide-hub`) pin the same tag and bump
together rather than tracking `main`.

## Decision records

`decisions/` carries this module's architecture decision records, migrated
from the parent project at extraction and maintained going forward with the
[`decide`](https://github.com/golbi-ai/decide) Design Driven Development
tool. Each file documents one decision, its rationale, and the alternatives
considered — see `AGENTS.md` for the workflow.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
