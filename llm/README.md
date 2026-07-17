# agentrouter/llm

[![Go Reference](https://pkg.go.dev/badge/github.com/golbi-ai/agentrouter/llm.svg)](https://pkg.go.dev/github.com/golbi-ai/agentrouter/llm)

One Go interface over the major coding-agent CLIs — Claude Code (`claude`),
OpenAI Codex (`codex`), Cursor (`cursor-agent`), opencode, AWS Kiro
(`kiro-cli`), Google Antigravity (`agy`), and the pi coding agent — and LLM
HTTP APIs (Anthropic, OpenAI-compatible endpoints such as OpenAI, Ollama,
OpenRouter, DeepSeek, and vLLM, and Gemini). Batch completions, streaming,
and agentic tool-using runs behind one `Provider`/`Request`/`Response`
shape. Pure stdlib — zero dependencies.

```sh
go get github.com/golbi-ai/agentrouter/llm
```

```go
p, err := llm.NewAnthropic(apiKey, "claude-sonnet-4-6")
if err != nil {
	log.Fatal(err)
}
resp, err := p.Complete(ctx, llm.Request{
	Messages: []llm.Message{{Role: llm.RoleUser, Content: "Say hello."}},
})
```

Agent-CLI providers additionally implement `llm.Runner` for multi-turn,
tool-using agentic runs, reached by a type assertion on the constructed
`Provider`.

Full documentation — the providers table, the explicit-configuration
contract, testing, and versioning — lives in the
[repository README](../README.md).
