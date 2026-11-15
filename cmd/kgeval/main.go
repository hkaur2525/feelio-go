// Command kgeval scores the extraction pipeline on the golden transcripts in
// internal/memory/eval/testdata/golden.json (synthetic, no real children). Use it to
// compare a prompt or model change before enabling it.
//
//	KG_LLM_PROVIDER=mock go run ./cmd/kgeval                 # offline smoke run
//	go run ./cmd/kgeval -golden my_cases.json                # your own cases, configured provider
//
// It reads .env from the working directory if present. The golden transcripts
// are sent to the configured provider.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/joho/godotenv"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/memory/eval"
	"github.com/hkaur2525/feelio/internal/memory/extraction/twostep"
	"github.com/hkaur2525/feelio/internal/memory/llm"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "kgeval:", err)
		os.Exit(1)
	}
}

func run() error {
	path := flag.String("golden", "internal/memory/eval/testdata/golden.json", "golden cases (JSON)")
	flag.Parse()

	if _, err := os.Stat(".env"); err == nil {
		if err := godotenv.Load(".env"); err != nil {
			return fmt.Errorf("read .env: %w", err)
		}
	}
	kg, err := config.LoadKG(os.Getenv)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	b, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	var cases []eval.Case
	if err := json.Unmarshal(b, &cases); err != nil {
		return fmt.Errorf("parse %s: %w", *path, err)
	}

	c, err := llm.New(kg.LLM)
	if err != nil {
		return err
	}
	s := twostep.New(twostep.Scripted(c), twostep.Config{
		ClaimModel: kg.LLM.ClaimModel, GraphModel: kg.LLM.GraphModel,
		ClaimCap: kg.ClaimCap, EntityCap: kg.EntityCap, RelationshipCap: kg.RelationshipCap,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	fmt.Printf("provider=%s claim_model=%q graph_model=%q\n", c.Name(), kg.LLM.ClaimModel, kg.LLM.GraphModel)
	fmt.Print(eval.Run(ctx, s, cases).Format())
	return nil
}
