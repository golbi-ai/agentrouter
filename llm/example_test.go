// Compile-only usage examples rendered on pkg.go.dev. None of these
// assert example output, so `go test ./...` compiles but never executes
// them: no subprocess is spawned and no HTTP request is made, keeping the
// default suite hermetic (see pkg-llm-integration-test-gating).

package llm_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"

	"github.com/golbi-ai/agentrouter/llm"
)

// Run a one-shot batch completion against the Anthropic Messages API. The
// library reads no environment variables itself; resolving
// ANTHROPIC_API_KEY here is the example program's choice, not the
// library's.
func ExampleNewAnthropic() {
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

// NewOpenAI speaks to any OpenAI-compatible Chat Completions endpoint —
// OpenAI itself, Ollama, OpenRouter, DeepSeek, vLLM, and so on; the base
// URL selects the backend. Here: a local Ollama server, which needs no
// API key.
func ExampleNewOpenAI() {
	p, err := llm.NewOpenAI("http://localhost:11434/v1", "", "llama3.3")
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

// Drive Claude Code agentically from Go. Agent-CLI providers (Claude Code,
// Codex, Cursor, opencode, pi, Kiro, Antigravity) implement Runner for
// multi-turn, tool-using runs, reached by a type assertion on the
// constructed Provider. The subprocess uses the claude binary already
// installed and logged in on the machine.
func ExampleNewClaudeCLI() {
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
}

// Detect which supported agent CLIs are installed by probing each
// agent-CLI entry's BinaryName on PATH — no config file, no registry.
func ExampleProviderFacts() {
	for id, fact := range llm.ProviderFacts {
		if fact.Kind != llm.KindAgentCLI {
			continue
		}
		if _, err := exec.LookPath(fact.BinaryName); err == nil {
			fmt.Printf("%s is installed (binary %q)\n", id, fact.BinaryName)
		}
	}
}
