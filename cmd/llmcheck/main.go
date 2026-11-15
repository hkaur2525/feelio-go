// Command llmcheck sends one small JSON prompt through the configured
// extraction LLM provider (KG_LLM_*) and prints the reply, a quick way to verify
// the Azure OpenAI deployment name, endpoint and key.
//
//	go run ./cmd/llmcheck
//
// With KG_LLM_PROVIDER=mock it echoes a canned reply. It reads .env from the
// working directory if present; real environment variables win. Secrets are
// never printed.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/joho/godotenv"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/memory/llm"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "llmcheck:", err)
		os.Exit(1)
	}
}

func run() error {
	if _, err := os.Stat(".env"); err == nil {
		if err := godotenv.Load(".env"); err != nil {
			return fmt.Errorf("read .env: %w", err)
		}
	}
	kg, err := config.LoadKG(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	c, err := llm.New(kg.LLM)
	if err != nil {
		return err
	}
	if m, ok := c.(*llm.Mock); ok {
		m.ResponseFunc = func(llm.JSONRequest) (string, error) { return `{"reply":"pong (mock)"}`, nil }
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	resp, err := c.CompleteJSON(ctx, llm.JSONRequest{
		Kind:       llm.CallKindClaimLayer,
		Model:      kg.LLM.ClaimModel,
		System:     "You reply with a JSON object only.",
		User:       `Return {"reply":"pong"}.`,
		SchemaName: "ping",
		Schema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"reply": map[string]any{"type": "string"}},
			"required":             []string{"reply"},
			"additionalProperties": false,
		},
		MaxTokens: 200,
	})
	if err != nil {
		return err
	}
	fmt.Printf("provider=%s model=%s\nreply: %s\n", c.Name(), resp.Model, resp.Text)
	if resp.Usage != nil {
		fmt.Printf("tokens: prompt=%d completion=%d\n", resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
	}
	return nil
}
