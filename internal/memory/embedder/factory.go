package embedder

import (
	"fmt"

	"github.com/hkaur2525/feelio/internal/config"
)

// New constructs an Embedder for the configured provider. Credential presence is
// validated earlier by config.Load. Providers that are recognised but not yet
// built return an explicit error so the gap is obvious rather than silent.
func New(cfg config.EmbedderConfig) (Embedder, error) {
	switch cfg.Provider {
	case config.ProviderAzureOpenAI:
		return NewAzureOpenAI(cfg.APIKey, cfg.Model, cfg.BaseURL, cfg.Dimension), nil
	case config.ProviderMock:
		return NewMock(cfg.Dimension), nil
	case "openai", "gemini", "bedrock", "anthropic":
		return nil, fmt.Errorf("embedder provider %q is not implemented yet", cfg.Provider)
	default:
		return nil, fmt.Errorf("unknown embedder provider %q", cfg.Provider)
	}
}
