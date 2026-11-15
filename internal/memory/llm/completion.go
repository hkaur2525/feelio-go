// Package llm defines the pluggable single-turn JSON completion seam used by
// knowledge-graph extraction, with an Azure OpenAI provider and a scriptable
// mock. Other providers (OpenAI, Anthropic, Bedrock, Gemini) are future factory
// cases. The live conversation and summaries keep using Gemini directly and do
// not go through this package.
package llm

import "context"

// CallKind identifies which pipeline call a request belongs to. Real providers
// use it only to name the structured-output schema; the mock switches on it.
type CallKind string

const (
	// CallKindClaimLayer is extraction call 1: compress a transcript into claims.
	CallKindClaimLayer CallKind = "claim_layer"
	// CallKindGraphProjection is extraction call 2: project stored claims into a graph.
	CallKindGraphProjection CallKind = "graph_projection"
)

// JSONRequest is one single-turn JSON completion request.
type JSONRequest struct {
	// Kind identifies the pipeline call. Required.
	Kind CallKind
	// Model optionally overrides the provider's default model (Azure deployment name).
	Model string
	// System is the system prompt. Required.
	System string
	// User is the user message. Required.
	User string
	// Schema, when non-nil, is a JSON Schema for the response. Providers with
	// strict structured output enforce it; others rely on the prompt and the
	// caller's tolerant parser.
	Schema map[string]any
	// SchemaName names the schema for providers that require a label.
	SchemaName string
	// MaxTokens optionally caps the response length. Zero means the provider default.
	MaxTokens int
}

// Usage reports the token counts a provider attributed to one call. A nil
// *Usage means "not reported", which differs from zero tokens.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
}

// JSONResponse is the raw result of a JSON completion. Text is returned
// unparsed: each caller owns its response shape and its tolerant decoding.
type JSONResponse struct {
	Text string
	// Model is the model that answered, when the provider reports it.
	Model string
	// Usage is nil when the provider reported no token usage.
	Usage *Usage
}

// JSONCompleter is the single-turn JSON completion seam.
//
// Implementations leave retry and backoff to the caller (see WithRetry) and
// classify failures with a known HTTP status as *HTTPError so Retryable applies.
type JSONCompleter interface {
	// CompleteJSON sends one request and returns the raw response text.
	CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error)

	// Name returns a short provider identifier for logs.
	Name() string
}
