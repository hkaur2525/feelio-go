// Package config loads and validates Feelio's runtime configuration from the
// environment. Secrets are never logged; use Config.LogValue for safe logging.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings.
type Config struct {
	Env  string // "development" or "production"
	Port string

	// DatabaseURL is the runtime DSN (may be a Neon pooled endpoint).
	DatabaseURL string
	// DatabaseURLDirect is the non-pooled DSN used for migrations (advisory locks).
	// Falls back to DatabaseURL when unset.
	DatabaseURLDirect string
	// DatabaseSimpleProtocol forces pgx simple protocol (needed for pgbouncer pooled endpoints).
	DatabaseSimpleProtocol bool

	// LiveProvider selects the voice engine: gemini (default), openai or azure_openai.
	LiveProvider string
	// Realtime configures the openai / azure_openai WebRTC providers.
	Realtime RealtimeConfig

	GeminiAPIKey string
	LiveModel    string
	LiveVoice    string // prebuilt Gemini voice name
	SummaryModel string
	// SummaryFallbackModels are tried in order when SummaryModel is overloaded or failing.
	SummaryFallbackModels []string

	JWTSecret string

	// AllowedOrigins is the WebSocket/CORS origin allowlist (exact match). Same-origin is always allowed.
	AllowedOrigins []string

	// CSPMode: enforce | report-only | off. Default: enforce in production, report-only otherwise.
	CSPMode string

	MaxConcurrentCalls int
	MaxCallDuration    time.Duration
	LogLevel           slog.Level

	// KG configures the knowledge-graph memory feature (off unless KG_ENABLED=true).
	KG KGConfig
}

// Getenv abstracts os.Getenv for tests.
type Getenv func(string) string

// Load reads configuration using getenv and validates it.
func Load(getenv Getenv) (*Config, error) {
	c := &Config{
		Env:                    orDefault(getenv("APP_ENV"), "development"),
		Port:                   orDefault(getenv("PORT"), "8080"),
		DatabaseURL:            getenv("DATABASE_URL"),
		DatabaseURLDirect:      getenv("DATABASE_URL_DIRECT"),
		DatabaseSimpleProtocol: getenv("DATABASE_SIMPLE_PROTOCOL") == "true",
		GeminiAPIKey:           firstNonEmpty(getenv("GEMINI_API_KEY"), getenv("GOOGLE_API_KEY")),
		LiveModel:              orDefault(getenv("LIVE_MODEL"), "models/gemini-3.8-live"),
		LiveVoice:              orDefault(getenv("LIVE_VOICE"), "Aoede"),
		SummaryModel:           orDefault(getenv("SUMMARY_MODEL"), "gemini-3.6-flash"),
		SummaryFallbackModels:  splitCSV(orDefault(getenv("SUMMARY_FALLBACK_MODELS"), "gemini-2.5-flash")),
		JWTSecret:              getenv("JWT_SECRET"),
		AllowedOrigins:         splitCSV(getenv("ALLOWED_ORIGINS")),
		MaxConcurrentCalls:     50,
		MaxCallDuration:        30 * time.Minute,
	}

	var errs []error

	if v := getenv("MAX_CONCURRENT_CALLS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("MAX_CONCURRENT_CALLS must be a positive integer, got %q", v))
		} else {
			c.MaxConcurrentCalls = n
		}
	}

	c.CSPMode = orDefault(getenv("CSP_MODE"), map[bool]string{true: "enforce", false: "report-only"}[c.Env == "production"])
	if c.CSPMode != "enforce" && c.CSPMode != "report-only" && c.CSPMode != "off" {
		errs = append(errs, fmt.Errorf("CSP_MODE must be enforce, report-only or off, got %q", c.CSPMode))
	}

	if v := getenv("MAX_CALL_MINUTES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 55 {
			errs = append(errs, fmt.Errorf("MAX_CALL_MINUTES must be 1-55 (Cloud Run's request timeout is 60), got %q", v))
		} else {
			c.MaxCallDuration = time.Duration(n) * time.Minute
		}
	}

	if err := c.LogLevel.UnmarshalText([]byte(orDefault(getenv("LOG_LEVEL"), "info"))); err != nil {
		errs = append(errs, fmt.Errorf("invalid LOG_LEVEL: %w", err))
	}

	if c.Env != "development" && c.Env != "production" {
		errs = append(errs, fmt.Errorf("APP_ENV must be development or production, got %q", c.Env))
	}
	if n, err := strconv.Atoi(c.Port); err != nil || n < 1 || n > 65535 {
		errs = append(errs, fmt.Errorf("PORT must be 1-65535, got %q", c.Port))
	}
	if len(c.JWTSecret) < 32 {
		errs = append(errs, errors.New("JWT_SECRET must be at least 32 characters"))
	}
	if c.IsProduction() {
		if c.DatabaseURL == "" {
			errs = append(errs, errors.New("DATABASE_URL is required in production"))
		}
		if c.GeminiAPIKey == "" {
			errs = append(errs, errors.New("GEMINI_API_KEY is required in production"))
		}
	}

	c.LiveProvider = orDefault(strings.ToLower(strings.TrimSpace(getenv("LIVE_PROVIDER"))), ProviderGemini)
	switch c.LiveProvider {
	case ProviderGemini, ProviderOpenAI, ProviderAzureOpenAI:
	default:
		errs = append(errs, fmt.Errorf("LIVE_PROVIDER must be gemini, openai or azure_openai, got %q", c.LiveProvider))
	}
	c.Realtime = loadRealtime(getenv, c.LiveProvider, &errs)

	c.KG = loadKG(getenv, c.IsProduction(), &errs)

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// LoadMigration returns a Config containing only the database settings, for the
// `migrate` command, which must not require unrelated secrets.
func LoadMigration(getenv Getenv) *Config {
	return &Config{
		DatabaseURL:       getenv("DATABASE_URL"),
		DatabaseURLDirect: getenv("DATABASE_URL_DIRECT"),
	}
}

// IsProduction reports whether APP_ENV=production.
func (c *Config) IsProduction() bool { return c.Env == "production" }

// MigrationURL returns the DSN to use for migrations.
func (c *Config) MigrationURL() string {
	return firstNonEmpty(c.DatabaseURLDirect, c.DatabaseURL)
}

// LogValue implements slog.LogValuer and redacts every secret.
func (c *Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("env", c.Env),
		slog.String("port", c.Port),
		slog.Bool("database_configured", c.DatabaseURL != ""),
		slog.Bool("gemini_key_configured", c.GeminiAPIKey != ""),
		slog.String("live_provider", c.LiveProvider),
		slog.String("realtime_model", c.Realtime.Model),
		slog.String("realtime_transcribe_model", c.Realtime.TranscribeModel),
		slog.Bool("realtime_key_configured", c.Realtime.OpenAIAPIKey != "" || c.Realtime.AzureAPIKey != ""),
		slog.String("live_model", c.LiveModel),
		slog.String("max_call_duration", c.MaxCallDuration.String()),
		slog.String("summary_model", c.SummaryModel),
		slog.Any("summary_fallbacks", c.SummaryFallbackModels),
		slog.Int("max_concurrent_calls", c.MaxConcurrentCalls),
		slog.Group("kg",
			slog.Bool("enabled", c.KG.Enabled),
			slog.String("embedding_provider", c.KG.Embedder.Provider),
			slog.String("llm_provider", c.KG.LLM.Provider),
		),
	)
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
