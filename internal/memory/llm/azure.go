package llm

import (
	"context"
	"errors"
	"fmt"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// AzureOpenAI implements JSONCompleter against an Azure OpenAI chat deployment
// through its OpenAI-compatible v1 endpoint, using the official openai-go SDK
// and strict JSON-schema structured outputs.
type AzureOpenAI struct {
	client openai.Client
	model  string
}

// NewAzureOpenAI constructs the provider. baseURL is the resource's v1 endpoint
// (https://<resource>.openai.azure.com/openai/v1/) and model is the default
// deployment name (JSONRequest.Model overrides it per call). SDK-internal
// retries are disabled: wrap the result with WithRetry.
//
// No temperature is sent: reasoning-model deployments reject non-default values,
// and the strict schema already constrains the output shape.
func NewAzureOpenAI(apiKey, model, baseURL string) *AzureOpenAI {
	opts := []option.RequestOption{
		option.WithAPIKey(apiKey),
		// Azure accepts the key either as a Bearer token or in the api-key header.
		option.WithHeader("api-key", apiKey),
		option.WithMaxRetries(0),
	}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &AzureOpenAI{client: openai.NewClient(opts...), model: model}
}

func (a *AzureOpenAI) Name() string { return "azure_openai" }

// CompleteJSON performs one chat completion. With req.Schema it uses strict
// json_schema output; otherwise json_object mode.
func (a *AzureOpenAI) CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error) {
	model := req.Model
	if model == "" {
		model = a.model
	}
	if model == "" {
		return JSONResponse{}, errors.New("azure_openai: no model (deployment name) configured")
	}
	params := openai.ChatCompletionNewParams{
		Model: openai.ChatModel(model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(req.System),
			openai.UserMessage(req.User),
		},
	}
	if req.MaxTokens > 0 {
		params.MaxCompletionTokens = openai.Int(int64(req.MaxTokens))
	}
	if req.Schema != nil {
		name := req.SchemaName
		if name == "" {
			name = string(req.Kind)
		}
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONSchema: &openai.ResponseFormatJSONSchemaParam{
				JSONSchema: openai.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:        name,
					Description: openai.String("structured output for " + string(req.Kind)),
					Schema:      req.Schema,
					Strict:      openai.Bool(true),
				},
			},
		}
	} else {
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONObject: &openai.ResponseFormatJSONObjectParam{},
		}
	}

	chat, err := a.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return JSONResponse{}, classifyAPIError(err)
	}
	if len(chat.Choices) == 0 {
		return JSONResponse{}, fmt.Errorf("azure_openai: empty choices in response")
	}
	choice := chat.Choices[0]
	if choice.Message.Refusal != "" {
		return JSONResponse{}, &ParseError{Err: fmt.Errorf("model refused: %s", truncate(choice.Message.Refusal, 200))}
	}
	if choice.FinishReason == "length" {
		return JSONResponse{}, &ParseError{Err: errors.New("response truncated at the token limit")}
	}

	out := JSONResponse{Text: choice.Message.Content, Model: chat.Model}
	if chat.Usage.PromptTokens != 0 || chat.Usage.CompletionTokens != 0 {
		out.Usage = &Usage{PromptTokens: int(chat.Usage.PromptTokens), CompletionTokens: int(chat.Usage.CompletionTokens)}
	}
	return out, nil
}

// classifyAPIError turns an SDK API error into an *HTTPError so IsRetryable
// applies; other errors pass through (treated as transient network faults).
func classifyAPIError(err error) error {
	var apiErr *openai.Error
	if errors.As(err, &apiErr) {
		return &HTTPError{StatusCode: apiErr.StatusCode, Body: apiErr.Error()}
	}
	return err
}

var _ JSONCompleter = (*AzureOpenAI)(nil)
