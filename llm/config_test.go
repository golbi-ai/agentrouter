package llm

import "testing"

func TestNewProviderDefault(t *testing.T) {
	p, err := NewProvider(ProviderConfig{})
	if err != nil {
		t.Fatalf("NewProvider default = %v", err)
	}
	if _, ok := p.(*ClaudeCLI); !ok {
		t.Errorf("default provider = %T, want *ClaudeCLI", p)
	}
}

func TestNewProviderAnthropic(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")

	if _, err := NewProvider(ProviderConfig{Provider: "anthropic"}); err == nil {
		t.Error("anthropic without key = nil error, want error")
	}

	p, err := NewProvider(ProviderConfig{Provider: "anthropic", APIKey: "sk-test", Model: "claude-x"})
	if err != nil {
		t.Fatalf("anthropic with key = %v", err)
	}
	a, ok := p.(*Anthropic)
	if !ok {
		t.Fatalf("provider = %T, want *Anthropic", p)
	}
	if a.APIKey != "sk-test" || a.Model != "claude-x" {
		t.Errorf("anthropic config not applied: %+v", a)
	}

	// Env fallback.
	t.Setenv("ANTHROPIC_API_KEY", "sk-env")
	p, err = NewProvider(ProviderConfig{Provider: "anthropic"})
	if err != nil {
		t.Fatalf("anthropic env fallback = %v", err)
	}
	if p.(*Anthropic).APIKey != "sk-env" {
		t.Errorf("env fallback key = %q, want sk-env", p.(*Anthropic).APIKey)
	}
}

func TestNewProviderOpenAI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")

	if _, err := NewProvider(ProviderConfig{Provider: "openai", APIKey: "k"}); err == nil {
		t.Error("openai without BaseURL = nil error, want error")
	}

	p, err := NewProvider(ProviderConfig{
		Provider:        "openai",
		BaseURL:         "http://localhost:11434/v1",
		Model:           "llama3",
		RouteProvider:   "DeepSeek",
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatalf("openai with BaseURL = %v", err)
	}
	o, ok := p.(*OpenAI)
	if !ok {
		t.Fatalf("provider = %T, want *OpenAI", p)
	}
	if o.BaseURL != "http://localhost:11434/v1" || o.Model != "llama3" ||
		o.RouteProvider != "DeepSeek" || o.ReasoningEffort != "high" {
		t.Errorf("openai config not applied: %+v", o)
	}
}

func TestNewProviderUnknown(t *testing.T) {
	if _, err := NewProvider(ProviderConfig{Provider: "bogus"}); err == nil {
		t.Error("unknown provider = nil error, want error")
	}
}
