// Package llm provides one Go interface over the major coding-agent CLIs
// (Claude Code, OpenAI Codex, Cursor, opencode, pi, AWS Kiro, Google
// Antigravity) and LLM HTTP APIs (Anthropic, OpenAI-compatible endpoints
// such as OpenAI, Ollama, OpenRouter, DeepSeek, and vLLM, and Gemini) for
// batch completions, streaming, and agentic tool-using runs.
//
// It is a model-agnostic provider abstraction: the agent CLIs (claude,
// agy/Antigravity, opencode, codex, cursor-agent, pi, kiro-cli) and the
// HTTP APIs (the Anthropic Messages API, OpenAI-compatible Chat Completions
// endpoints, the Gemini Generate Content API) all sit behind the same
// Provider, Request, and Response types. Agent-CLI providers additionally
// implement the Runner surface for agentic, tool-using runs.
//
// It is a public, shared package with a committed API surface — keep
// additions minimal and consult README.md for the versioning policy before
// making a breaking change.
//
// # Three surfaces
//
// Every provider implements Completer (blocking Complete) and, where the
// backend supports it, Streamer (streaming Stream) for one-shot batch
// requests. Agent-CLI providers (claude, agy, opencode, codex, cursor, pi,
// kiro) additionally implement Runner for multi-turn, tool-using invocations
// — reached by a type assertion on the constructed Provider, not through a
// separate constructor. The claude CLI also exposes a lower-level, "you own
// the args" escape hatch — Opts, BuildArgs, ClaudeEnv, and Run — for callers
// that need full control over the invocation: building the exact argument
// list, managing the subprocess environment, and owning the process
// lifecycle, instead of going through Provider/Runner.
//
// # Construction
//
// Each provider has its own constructor returning the Provider interface:
// NewClaudeCLI, NewAgyCLI, NewOpencodeCLI, NewCodexCLI, NewCursorCLI,
// NewPiCLI, NewKiroCLI, NewAnthropic, NewOpenAI, NewGemini. The concrete
// types are unexported, so callers depend only on Provider (or the narrower
// Completer / Streamer / Runner).
//
// # Agentic runs
//
// FakeRunner is a supported public test double for Runner: construct it, set
// Response or Err, and pass it wherever a Runner is expected to exercise
// Runner-dependent code without spawning a subprocess.
//
// # Explicit configuration
//
// This package reads no environment variables for model configuration — env
// vars are the calling application's policy, not a library concern. Every
// claude invocation without an explicit per-call model (and, for agent-CLI
// providers, without a constructor-time model) resolves to a built-in
// default. Callers that want an operator-facing override resolve it
// themselves (from an env var, config file, or flag) and pass the result in
// explicitly at construction or per call. The one exception is the
// integration-test gate documented in the README's Testing section, which is
// test scaffolding, not library configuration.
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
//     no caller-side caching provision: the flattened request rides the
//     tool's own session machinery, and any prompt caching is internal to
//     the CLI and its provider.
//
// There is no per-request cache flag and no continuation handle: the stable
// prefix is content-addressed. Cross-call cache warming (issue one "prime"
// request, await it, then fan out) is the caller's responsibility, because no
// provider benefits from concurrent cold requests racing the same prefix.
package llm
