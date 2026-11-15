package embedder

import (
	"context"
	"fmt"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// maxBatch bounds inputs per request (Azure allows up to 2048 inputs).
const maxBatch = 256

// AzureOpenAI implements Embedder against an Azure OpenAI embeddings deployment
// through its OpenAI-compatible v1 endpoint, using the official openai-go SDK.
type AzureOpenAI struct {
	client openai.Client
	model  string
	dim    int
}

// NewAzureOpenAI constructs an Azure OpenAI embedder. baseURL is the resource's
// v1 endpoint (https://<resource>.openai.azure.com/openai/v1/) and model is the
// deployment name. dim is requested as the output dimension (text-embedding-3
// models support shortening) and must equal the database column width.
//
// SDK retries stay on (there is no other retry layer around embedding calls),
// so the SDK's exponential backoff handles 429s and transient 5xx errors.
func NewAzureOpenAI(apiKey, model, baseURL string, dim int) *AzureOpenAI {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		// Azure accepts the key either as a Bearer token or in the api-key header.
		option.WithHeader("api-key", apiKey),
	}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &AzureOpenAI{client: openai.NewClient(opts...), model: model, dim: dim}
}

func (a *AzureOpenAI) Name() string   { return "azure_openai" }
func (a *AzureOpenAI) Model() string  { return a.model }
func (a *AzureOpenAI) Dimension() int { return a.dim }

// Embed returns embeddings for texts in input order. An empty input returns an
// empty result without a network call.
func (a *AzureOpenAI) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for start := 0; start < len(texts); start += maxBatch {
		end := min(start+maxBatch, len(texts))
		part, err := a.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

func (a *AzureOpenAI) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	params := openai.EmbeddingNewParams{
		Model: openai.EmbeddingModel(a.model),
		Input: openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: texts},
	}
	if a.dim > 0 {
		params.Dimensions = openai.Int(int64(a.dim))
	}
	resp, err := a.client.Embeddings.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("azure_openai embeddings: %w", err)
	}
	if len(resp.Data) != len(texts) {
		return nil, fmt.Errorf("azure_openai returned %d embeddings for %d inputs", len(resp.Data), len(texts))
	}
	out := make([][]float32, len(texts))
	for _, d := range resp.Data {
		idx := int(d.Index)
		if idx < 0 || idx >= len(out) {
			return nil, fmt.Errorf("azure_openai returned out-of-range index %d", idx)
		}
		if a.dim > 0 && len(d.Embedding) != a.dim {
			return nil, fmt.Errorf("azure_openai embedding dimension %d does not match configured %d", len(d.Embedding), a.dim)
		}
		v := make([]float32, len(d.Embedding))
		for i, x := range d.Embedding {
			v[i] = float32(x)
		}
		out[idx] = v
	}
	for i, v := range out {
		if v == nil {
			return nil, fmt.Errorf("azure_openai missing embedding for index %d", i)
		}
	}
	return out, nil
}
