# AgentRouter — one Go interface for every major coding-agent CLI and LLM API

[![Go Reference](https://pkg.go.dev/badge/github.com/golbi-ai/agentrouter/llm.svg)](https://pkg.go.dev/github.com/golbi-ai/agentrouter/llm)
[![Go Report Card](https://goreportcard.com/badge/github.com/golbi-ai/agentrouter)](https://goreportcard.com/report/github.com/golbi-ai/agentrouter)
[![CI](https://github.com/golbi-ai/agentrouter/actions/workflows/ci.yml/badge.svg)](https://github.com/golbi-ai/agentrouter/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/golbi-ai/agentrouter)](https://github.com/golbi-ai/agentrouter/releases)
[![License](https://img.shields.io/github/license/golbi-ai/agentrouter)](LICENSE)

Drive **Claude Code** (`claude`), **OpenAI Codex** (`codex`), **Cursor**
(`cursor-agent`), **opencode**, **AWS Kiro** (`kiro-cli`), **Google
Antigravity** (`agy`), and the **pi coding agent** (`pi`) from Go through a
single `Provider` interface — or call the Anthropic, OpenAI-compatible
(OpenAI, Ollama, OpenRouter, DeepSeek, vLLM), and Gemini HTTP APIs with the
same `Request`/`Response` shapes, regardless of which backend answers the
call. Pure stdlib — zero dependencies.

The library is billing-agnostic: it constructs providers, routes requests,
and reports each vendor's own usage counters faithfully (including
vendor-reported cost, where the vendor reports one). It has no concept of
pricing plans, metering, or subscription-terms judgments — that policy
belongs in the calling application.

## Who this is for

You're building a CLI tool, TUI, or backend in Go that should work with
whatever coding agent your user already has installed and logged in —
Claude Code, Codex, Cursor, opencode, Kiro, Antigravity, pi — without
hardcoding one vendor. AgentRouter turns "which agent?" into a config
value instead of an architecture decision:

- **Agent-CLI orchestration** — shell out to the user's own authenticated
  agent CLI (their login, their machine) through one `Runner` interface.
- **Multi-provider batch and streaming** — the same `Request`/`Response`
  code path whether the answer comes from a local agent CLI or a vendor
  HTTP API.
- **Installed-agent detection** — [`ProviderFacts`](llm/facts.go) carries
  each backend's binary name, so probing what's on `PATH` is an
  `exec.LookPath` loop, not a hardcoded list.
- **Testing without subprocesses** — `FakeRunner` is a supported public
  test double for `Runner`-dependent code.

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
fact columns below (ID, Kind, Binary, Auth) mirror its fields. The Product
column is a display label for orientation only — deliberately kept out of
`ProviderFacts`, which carries routing facts, not menu labels.

| ID          | Product                  | Kind       | Binary        | Auth              |
|-------------|--------------------------|------------|---------------|-------------------|
| `claude`    | Claude Code (Anthropic)  | agent-cli  | `claude`      | own CLI login     |
| `opencode`  | opencode                 | agent-cli  | `opencode`    | own login or caller-supplied key (BYO-key bridge) |
| `codex`     | Codex CLI (OpenAI)       | agent-cli  | `codex`       | own CLI login     |
| `cursor`    | Cursor CLI               | agent-cli  | `cursor-agent`| own CLI login     |
| `pi`        | pi coding agent          | agent-cli  | `pi`          | own CLI login     |
| `kiro`      | Kiro CLI (AWS)           | agent-cli  | `kiro-cli`    | own CLI login     |
| `agy`       | Antigravity CLI (Google) | agent-cli  | `agy`         | own CLI login     |
| `anthropic` | Anthropic Messages API   | http       | —             | caller-supplied API key |
| `openai`    | OpenAI-compatible Chat Completions (OpenAI, Ollama, OpenRouter, DeepSeek, vLLM, ...) | http | — | caller-supplied API key |
| `gemini`    | Gemini Generate Content API | http    | —             | caller-supplied API key |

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

Downstream consumers pin the same tag and bump
together rather than tracking `main`.

## FAQ

### How do I call Claude Code from Go?

Construct the provider with `llm.NewClaudeCLI("")` (empty model uses the
package default) and either call `Complete`/`Stream` for one-shot requests
or type-assert to `llm.Runner` for agentic, tool-using runs — see
[Agentic runs](#agentic-runs). The library shells out to the `claude`
binary already installed and logged in on the machine.

### How do I run Codex, Cursor, or another agent CLI programmatically?

The same way: `NewCodexCLI`, `NewCursorCLI`, `NewOpencodeCLI`, `NewPiCLI`,
`NewKiroCLI`, and `NewAgyCLI` all return the same `Provider` interface, and
all implement `Runner`. Switching agents is a constructor swap, not a
rewrite.

### How do I detect which agent CLIs a user has installed?

Iterate [`ProviderFacts`](llm/facts.go) and probe each agent-CLI entry's
`BinaryName` with `exec.LookPath`. That's the complete detection story —
no config file, no registry.

### How is this different from a single-vendor SDK?

Vendor SDKs (the Claude Agent SDK, openai-go, ...) go deep on one backend.
AgentRouter is the thin, uniform seam across many: one `Provider` /
`Request` / `Response` shape over seven agent CLIs and three HTTP API
families. If your application must work with whichever backend the user
happens to have, this is the layer for that — and nothing stops you from
also using a vendor SDK where you need vendor-specific depth.

### Does AgentRouter track cost or usage?

It reports each vendor's own usage counters faithfully via `Stats` —
tokens, and cost only where the vendor itself reports one. It is
deliberately billing-agnostic: no pricing tables, no plans, no quota
logic. That policy belongs in the calling application.

### Does it read environment variables?

No. Models and API keys are explicit constructor/call arguments — see
[Configuration](#configuration). If you want an environment-variable
override, resolve it in your application and pass the result in.

## Decision records

`decisions/` carries this module's architecture decision records, migrated
from the parent project at extraction and maintained going forward with the
[`decide`](https://github.com/golbi-ai/decide) Design Driven Development
tool. Each file documents one decision, its rationale, and the alternatives
considered — see `AGENTS.md` for the workflow.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
