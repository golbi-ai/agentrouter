package llm

import (
	"fmt"
	"os"
)

// ProviderConfig holds the parameters NewProvider uses to construct a
// Provider. Loading these values (from config files, env vars, or flags)
// is the consumer's responsibility — this package deliberately does not
// read config files, to stay free of app-specific conventions and extra
// dependencies.
type ProviderConfig struct {
	// Provider selects the implementation: "claude-cli" (default),
	// "anthropic", or "openai".
	Provider string

	// Model is the provider-specific model identifier. One Provider
	// instance targets one model; for multiple models, construct multiple
	// providers.
	Model string

	// BaseURL overrides the default API endpoint. Required for the openai
	// provider (e.g. https://api.openai.com/v1, http://localhost:11434/v1).
	BaseURL string

	// APIKey authenticates API providers. If empty, NewProvider falls back
	// to ANTHROPIC_API_KEY / OPENAI_API_KEY. Unused by claude-cli.
	APIKey string

	// RouteProvider is OpenRouter-specific: force a single upstream
	// provider (e.g. "DeepSeek"). Empty disables routing constraints.
	RouteProvider string

	// ReasoningEffort sets the reasoning budget on supporting OpenAI-style
	// endpoints ("high", "medium", "low", ...). Empty omits it.
	ReasoningEffort string
}

// NewProvider constructs a Provider from cfg. With no Provider set it
// returns the ClaudeCLI provider, which needs no API key.
func NewProvider(cfg ProviderConfig) (Provider, error) {
	switch cfg.Provider {
	case "", "claude-cli":
		return NewClaudeCLI(cfg.Model), nil
	case "anthropic":
		key := cfg.APIKey
		if key == "" {
			key = os.Getenv("ANTHROPIC_API_KEY")
		}
		if key == "" {
			return nil, fmt.Errorf("anthropic provider requires an API key (ProviderConfig.APIKey or ANTHROPIC_API_KEY)")
		}
		return &Anthropic{APIKey: key, BaseURL: cfg.BaseURL, Model: cfg.Model}, nil
	case "openai":
		if cfg.BaseURL == "" {
			return nil, fmt.Errorf("openai provider requires ProviderConfig.BaseURL (e.g. https://api.openai.com/v1)")
		}
		key := cfg.APIKey
		if key == "" {
			key = os.Getenv("OPENAI_API_KEY")
		}
		return &OpenAI{
			APIKey:          key,
			BaseURL:         cfg.BaseURL,
			Model:           cfg.Model,
			RouteProvider:   cfg.RouteProvider,
			ReasoningEffort: cfg.ReasoningEffort,
		}, nil
	default:
		return nil, fmt.Errorf("unknown provider %q (valid: claude-cli, anthropic, openai)", cfg.Provider)
	}
}
