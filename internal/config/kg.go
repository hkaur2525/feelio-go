package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// EmbeddingDimension is the width of kg_nodes.embedding (vector(768)). It is
// fixed in migration 0004 and cannot change without a re-embed, so the embedder
// must be configured to produce exactly this many dimensions.
const EmbeddingDimension = 768

// Provider names accepted by EMBEDDING_PROVIDER and KG_LLM_PROVIDER.
const (
	ProviderMock        = "mock"
	ProviderAzureOpenAI = "azure_openai"
)

// knownProviders lists every provider name the factories recognise. Providers
// other than mock and azure_openai are reserved: selecting one fails with an
// explicit "not implemented" error from the factory.
var knownProviders = map[string]bool{
	ProviderMock: true, ProviderAzureOpenAI: true,
	"openai": true, "anthropic": true, "bedrock": true, "gemini": true,
}

// EmbedderConfig selects and configures the embedding backend.
type EmbedderConfig struct {
	Provider string // mock | azure_openai
	// Model is the provider's model name; for azure_openai it is the deployment name.
	Model  string
	APIKey string
	// BaseURL is the Azure OpenAI v1 endpoint: https://<resource>.openai.azure.com/openai/v1/
	BaseURL   string
	Dimension int
}

// LLMConfig selects and configures the extraction LLM.
type LLMConfig struct {
	Provider string // mock | azure_openai
	// Model is the default model (Azure deployment name) for both extraction calls.
	Model string
	// ClaimModel and GraphModel optionally override Model per call; they default to Model.
	ClaimModel string
	GraphModel string
	APIKey     string
	BaseURL    string
	Timeout    time.Duration
	MaxRetries int
}

// KGConfig configures the knowledge-graph memory feature.
type KGConfig struct {
	// Enabled gates extraction, the worker and the memory briefing. Default false:
	// transcripts of children are only sent to a third-party LLM when an operator
	// has deliberately turned this on.
	Enabled  bool
	Embedder EmbedderConfig
	LLM      LLMConfig

	// SimilarityThreshold is the default minimum cosine similarity (0..1) to merge
	// an extracted entity into an existing node. LabelThresholds overrides it per label.
	SimilarityThreshold float64
	LabelThresholds     map[string]float64

	// Extraction budgets. The prompts ask for these numbers; the normalizer enforces them.
	ClaimCap        int
	EntityCap       int
	RelationshipCap int

	// EvidenceRetention is how long verbatim quotes are kept as evidence behind
	// claims and edges. Older quotes are erased; the graph itself stays. Zero keeps them.
	EvidenceRetention time.Duration
}

// SimilarityFor returns the merge threshold for a node label.
func (k KGConfig) SimilarityFor(label string) float64 {
	if t, ok := k.LabelThresholds[strings.ToUpper(label)]; ok {
		return t
	}
	return k.SimilarityThreshold
}

// LoadKG reads only the knowledge-graph settings, for command-line tools that
// should not need the JWT secret and other server settings. KG_ENABLED is not
// required: the tools exercise the configured providers regardless.
func LoadKG(getenv Getenv) (KGConfig, error) {
	var errs []error
	k := loadKG(getenv, false, &errs)
	return k, errors.Join(errs...)
}

// loadKG reads the knowledge-graph settings and appends every problem it finds
// to errs, so Load reports them all at once.
func loadKG(getenv Getenv, production bool, errs *[]error) KGConfig {
	k := KGConfig{
		Enabled: getenv("KG_ENABLED") == "true",
		Embedder: EmbedderConfig{
			Provider:  strings.ToLower(orDefault(getenv("EMBEDDING_PROVIDER"), ProviderMock)),
			Model:     getenv("EMBEDDING_MODEL"),
			APIKey:    getenv("EMBEDDING_API_KEY"),
			BaseURL:   getenv("EMBEDDING_BASE_URL"),
			Dimension: EmbeddingDimension,
		},
		LLM: LLMConfig{
			Provider:   strings.ToLower(orDefault(getenv("KG_LLM_PROVIDER"), ProviderMock)),
			Model:      getenv("KG_LLM_MODEL"),
			APIKey:     getenv("KG_LLM_API_KEY"),
			BaseURL:    getenv("KG_LLM_BASE_URL"),
			Timeout:    60 * time.Second,
			MaxRetries: 2,
		},
		SimilarityThreshold: 0.85,
		LabelThresholds:     map[string]float64{},
		ClaimCap:            8,
		EntityCap:           12,
		RelationshipCap:     18,
		EvidenceRetention:   365 * 24 * time.Hour,
	}
	k.LLM.ClaimModel = orDefault(getenv("KG_CLAIM_MODEL"), k.LLM.Model)
	k.LLM.GraphModel = orDefault(getenv("KG_GRAPH_MODEL"), k.LLM.Model)

	if v := getenv("EMBEDDING_DIMENSION"); v != "" {
		n, err := strconv.Atoi(v)
		switch {
		case err != nil:
			*errs = append(*errs, fmt.Errorf("EMBEDDING_DIMENSION must be an integer, got %q", v))
		case n != EmbeddingDimension:
			*errs = append(*errs, fmt.Errorf("EMBEDDING_DIMENSION %d does not match the database column vector(%d); changing it needs a migration and a re-embed", n, EmbeddingDimension))
		}
	}
	if v := getenv("KG_LLM_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > 10*time.Minute {
			*errs = append(*errs, fmt.Errorf("KG_LLM_TIMEOUT must be a duration above 0 and at most 10m, got %q", v))
		} else {
			k.LLM.Timeout = d
		}
	}
	if v := getenv("KG_LLM_MAX_RETRIES"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 5 {
			*errs = append(*errs, fmt.Errorf("KG_LLM_MAX_RETRIES must be 0-5, got %q", v))
		} else {
			k.LLM.MaxRetries = n
		}
	}
	if v := getenv("KG_SIMILARITY_THRESHOLD"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 || f > 1 {
			*errs = append(*errs, fmt.Errorf("KG_SIMILARITY_THRESHOLD must be in (0, 1], got %q", v))
		} else {
			k.SimilarityThreshold = f
		}
	}
	if v := getenv("KG_SIMILARITY_THRESHOLDS"); v != "" {
		for _, pair := range splitCSV(v) {
			label, val, ok := strings.Cut(pair, "=")
			f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			if !ok || err != nil || f <= 0 || f > 1 || strings.TrimSpace(label) == "" {
				*errs = append(*errs, fmt.Errorf("KG_SIMILARITY_THRESHOLDS entry %q must look like LABEL=0.9", pair))
				continue
			}
			k.LabelThresholds[strings.ToUpper(strings.TrimSpace(label))] = f
		}
	}
	k.ClaimCap = capVar(getenv, "KG_CLAIM_CAP", k.ClaimCap, 1, 8, errs)
	k.EntityCap = capVar(getenv, "KG_ENTITY_CAP", k.EntityCap, 1, 25, errs)
	k.RelationshipCap = capVar(getenv, "KG_RELATIONSHIP_CAP", k.RelationshipCap, 1, 50, errs)

	if v := getenv("KG_EVIDENCE_RETENTION_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 3650 {
			*errs = append(*errs, fmt.Errorf("KG_EVIDENCE_RETENTION_DAYS must be 0-3650 (0 keeps quotes), got %q", v))
		} else {
			k.EvidenceRetention = time.Duration(n) * 24 * time.Hour
		}
	}

	// Provider names are always checked, so a typo is caught even while disabled.
	for name, p := range map[string]string{"EMBEDDING_PROVIDER": k.Embedder.Provider, "KG_LLM_PROVIDER": k.LLM.Provider} {
		if !knownProviders[p] {
			*errs = append(*errs, fmt.Errorf("%s %q is not a known provider", name, p))
		}
	}

	if k.Enabled {
		k.validateEnabled(production, errs)
	}
	return k
}

func (k KGConfig) validateEnabled(production bool, errs *[]error) {
	if production {
		if k.Embedder.Provider == ProviderMock {
			*errs = append(*errs, errors.New("EMBEDDING_PROVIDER=mock is not allowed in production when KG_ENABLED=true"))
		}
		if k.LLM.Provider == ProviderMock {
			*errs = append(*errs, errors.New("KG_LLM_PROVIDER=mock is not allowed in production when KG_ENABLED=true"))
		}
	}
	if k.Embedder.Provider == ProviderAzureOpenAI {
		for name, v := range map[string]string{"EMBEDDING_MODEL": k.Embedder.Model, "EMBEDDING_API_KEY": k.Embedder.APIKey, "EMBEDDING_BASE_URL": k.Embedder.BaseURL} {
			if v == "" {
				*errs = append(*errs, fmt.Errorf("%s is required when EMBEDDING_PROVIDER=azure_openai", name))
			}
		}
	}
	if k.LLM.Provider == ProviderAzureOpenAI {
		for name, v := range map[string]string{"KG_LLM_API_KEY": k.LLM.APIKey, "KG_LLM_BASE_URL": k.LLM.BaseURL} {
			if v == "" {
				*errs = append(*errs, fmt.Errorf("%s is required when KG_LLM_PROVIDER=azure_openai", name))
			}
		}
		if k.LLM.ClaimModel == "" || k.LLM.GraphModel == "" {
			*errs = append(*errs, errors.New("KG_LLM_MODEL (or both KG_CLAIM_MODEL and KG_GRAPH_MODEL) is required when KG_LLM_PROVIDER=azure_openai"))
		}
	}
}

func capVar(getenv Getenv, name string, def, lo, hi int, errs *[]error) int {
	v := getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		*errs = append(*errs, fmt.Errorf("%s must be %d-%d, got %q", name, lo, hi, v))
		return def
	}
	return n
}
