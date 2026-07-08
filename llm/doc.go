// Package llm is a model-agnostic provider abstraction for LLM completions
// and streaming, with implementations for agent CLIs (claude, agy/Antigravity,
// opencode, codex, cursor-agent, pi, kiro-cli) and HTTP APIs (the Anthropic
// Messages API, OpenAI-compatible Chat Completions endpoints — OpenAI,
// Ollama, OpenRouter, DeepSeek, vLLM, ... — and the Gemini Generate Content
// API). Agent-CLI providers additionally implement the Runner surface for
// agentic, tool-using runs.
//
// It is a public, shared package: decide's own commands and the separate
// decide-hub module both consume it. The API surface is therefore a committed
// contract — keep it minimal.
//
// v0: the exported surface may still change until decide-hub actually adopts
// it; the decide/decide-hub coordination model for breaking changes is not yet
// settled (see decisions/pkg-llm-public-placement.md).
//
// # Construction
//
// Each provider has its own constructor returning the Provider interface:
// NewClaudeCLI, NewAgyCLI, NewOpencodeCLI, NewCodexCLI, NewCursorCLI,
// NewPiCLI, NewKiroCLI, NewAnthropic, NewOpenAI, NewGemini. The concrete
// types are unexported, so callers depend only on Provider (or the narrower
// Completer / Streamer).
//
// # Agentic runs
//
// Agent-CLI providers (claude, agy, opencode, codex, cursor, pi, kiro)
// additionally implement Runner, a third surface alongside Completer and
// Streamer for multi-turn, tool-using invocations — obtained the same way,
// through the provider's constructor. FakeRunner is a supported public test
// double for Runner: construct it, set Response or Err, and pass it wherever
// a Runner is expected to exercise Runner-dependent code without spawning a
// subprocess.
//
// # Raw claude invocation
//
// Opts, Run, BuildArgs, and ClaudeEnv are a lower-level, documented escape
// hatch for callers that need full control over a claude CLI invocation —
// building the exact argument list, managing the subprocess environment, and
// owning the process lifecycle — instead of going through Provider/Runner.
// ErrNoOutput is a stable, errors.Is-able sentinel wrapped into the error
// from a claude exit that produced no diagnosable output.
//
// # Model resolution
//
// pkg/llm reads no environment variables for model configuration — env vars
// are application policy, not a library concern. Every claude invocation
// without an explicit per-call model (and, for agent-CLI providers, without
// a constructor-time model) resolves to a built-in default. Callers that
// want an operator-facing override (decide's DECIDE_MODEL, for example)
// resolve it themselves and pass the result in explicitly at construction
// or per call (see decide-model-env-var-override).
//
// # Caching
//
// Caching is always on and is a provider responsibility, not a caller concern.
// Callers build a Request.Messages list and the provider transparently reuses
// the cacheable prefix (everything before the final, variable message):
//
//   - Anthropic sets a top-level cache_control breakpoint (automatic caching):
//     it caches up to the last block and moves the breakpoint forward as the
//     conversation grows.
//   - OpenAI-compatible endpoints cache prefixes automatically.
//   - Gemini applies implicit (zero-config, server-side) prefix caching
//     (subject to per-model minimum token thresholds); the provider sends no
//     caching directives and reports hits via Stats.CacheReadInputTokens.
//   - ClaudeCLI writes the stable prefix to a temp file and passes it via
//     --system-prompt-file (a byte-stable system prompt), so separate
//     `claude -p` processes reuse the server-side prompt cache; the final
//     message goes on stdin. (The CLI only caches the system prompt as a
//     distinct block, not a growing stdin prefix — hence the relocation.)
//   - AgyCLI makes no caching provision: the whole request is flattened into
//     a single --print argument (the CLI has no separate system channel).
//   - The other agent CLIs (opencode, codex, cursor, pi, kiro) likewise make
//     no decide-side caching provision: the flattened request rides the
//     tool's own session machinery, and any prompt caching is internal to
//     the CLI and its provider.
//
// There is no per-request cache flag and no continuation handle: the stable
// prefix is content-addressed. Cross-call cache warming (issue one "prime"
// request, await it, then fan out) is the caller's responsibility, because no
// provider benefits from concurrent cold requests racing the same prefix.
package llm
