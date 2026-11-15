// Command embedcheck embeds a string with the configured embedding provider and
// prints the vector size, a quick way to verify EMBEDDING_* settings.
//
//	go run ./cmd/embedcheck "my friend Sam"
//	EMBEDDING_PROVIDER=mock go run ./cmd/embedcheck
//
// It reads .env from the working directory if present; real environment
// variables win. Secrets are never printed.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/memory/embedder"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "embedcheck:", err)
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
	e, err := embedder.New(kg.Embedder)
	if err != nil {
		return err
	}
	if err := embedder.ValidateDimension(e, config.EmbeddingDimension); err != nil {
		return err
	}
	text := "my friend Sam"
	if len(os.Args) > 1 {
		text = strings.Join(os.Args[1:], " ")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	v, err := embedder.EmbedOne(ctx, e, text)
	if err != nil {
		return err
	}
	fmt.Printf("provider=%s model=%s dimension=%d\n", e.Name(), e.Model(), len(v))
	fmt.Printf("first values: %v\n", v[:min(4, len(v))])
	return nil
}
