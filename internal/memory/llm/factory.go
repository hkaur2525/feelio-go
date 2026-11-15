package llm

import (
	"fmt"

	"github.com/hkaur2525/feelio/internal/config"
)

// New constructs a JSONCompleter for the configured provider, wrapped with the
// configured retry and timeout policy. Credential presence is validated earlier
// by config.Load. Recognised-but-unbuilt providers return an explicit error.
//
// The mock provider returned here has no scripted responses; the extraction
// package supplies a deterministic mock for offline runs (see extraction.NewMock).
func New(cfg config.LLMConfig) (JSONCompleter, error) {
	switch cfg.Provider {
	case config.ProviderAzureOpenAI:
		return WithRetry(NewAzureOpenAI(cfg.APIKey, cfg.Model, cfg.BaseURL), cfg.MaxRetries, cfg.Timeout), nil
	case config.ProviderMock:
		return NewMock(nil), nil
	case "openai", "anthropic", "bedrock", "gemini":
		return nil, fmt.Errorf("llm provider %q is not implemented yet", cfg.Provider)
	default:
		return nil, fmt.Errorf("unknown llm provider %q", cfg.Provider)
	}
}
