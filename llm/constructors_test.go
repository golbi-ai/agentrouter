package llm

import "testing"

func TestNewClaudeCLI(t *testing.T) {
	if NewClaudeCLI("") == nil {
		t.Fatal("NewClaudeCLI() returned nil")
	}
	if NewClaudeCLI("sonnet") == nil {
		t.Fatal("NewClaudeCLI(model) returned nil")
	}
}

func TestNewAnthropic(t *testing.T) {
	if _, err := NewAnthropic("", "m"); err == nil {
		t.Error("NewAnthropic without api key = nil error, want error")
	}
	if _, err := NewAnthropic("k", ""); err == nil {
		t.Error("NewAnthropic without model = nil error, want error")
	}
	p, err := NewAnthropic("k", "claude-x")
	if err != nil || p == nil {
		t.Fatalf("NewAnthropic = (%v, %v), want provider", p, err)
	}
}

func TestNewOpenAI(t *testing.T) {
	if _, err := NewOpenAI("", "k", "m"); err == nil {
		t.Error("NewOpenAI without base URL = nil error, want error")
	}
	if _, err := NewOpenAI("http://x/v1", "k", ""); err == nil {
		t.Error("NewOpenAI without model = nil error, want error")
	}

	// apiKey is optional (local endpoints); options apply.
	p, err := NewOpenAI("http://localhost:11434/v1", "", "llama3",
		WithRouteProvider("DeepSeek"), WithReasoningEffort("high"), WithStripThinkTags())
	if err != nil || p == nil {
		t.Fatalf("NewOpenAI = (%v, %v), want provider", p, err)
	}
	o, ok := p.(*openAI)
	if !ok {
		t.Fatalf("provider = %T, want *openAI", p)
	}
	if o.routeProvider != "DeepSeek" || o.reasoningEffort != "high" || !o.stripThinkTags {
		t.Errorf("options not applied: %+v", o)
	}
}

func TestNewGemini(t *testing.T) {
	if _, err := NewGemini("", "m"); err == nil {
		t.Error("NewGemini without api key = nil error, want error")
	}
	if _, err := NewGemini("k", ""); err == nil {
		t.Error("NewGemini without model = nil error, want error")
	}
	p, err := NewGemini("k", "gemini-2.0-flash")
	if err != nil || p == nil {
		t.Fatalf("NewGemini = (%v, %v), want provider", p, err)
	}
}

func TestNewAgyCLI(t *testing.T) {
	if NewAgyCLI("") == nil {
		t.Fatal("NewAgyCLI() returned nil")
	}
	if NewAgyCLI("gemini-2.5-pro") == nil {
		t.Fatal("NewAgyCLI(model) returned nil")
	}
}
