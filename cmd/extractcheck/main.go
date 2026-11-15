// Command extractcheck runs the two-step extraction on a transcript and prints
// the claims, entities and relationships. It needs no database.
//
//	go run ./cmd/extractcheck                       # built-in sample, configured provider
//	go run ./cmd/extractcheck -file transcript.json # [{"role":"member","text":"..."}, ...]
//	KG_LLM_PROVIDER=mock go run ./cmd/extractcheck  # offline, deterministic
//
// It reads .env from the working directory if present; real environment
// variables win. Secrets are never printed. Transcripts are sent to the
// configured provider, so use a sample, not a real child's call.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/joho/godotenv"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/memory/extraction"
	"github.com/hkaur2525/feelio/internal/memory/extraction/twostep"
	"github.com/hkaur2525/feelio/internal/memory/llm"
)

var sample = []extraction.Turn{
	{Role: extraction.RoleCompanion, Text: "Hi Alex! What was the best part of your day?"},
	{Role: extraction.RoleMember, Text: "Not great. Sam didn't let me sit with him at lunch and I felt really left out."},
	{Role: extraction.RoleCompanion, Text: "That sounds hard. What did you do then?"},
	{Role: extraction.RoleMember, Text: "I just ate alone. Then I took some deep breaths and it helped a bit. Sam is my best friend so it was weird."},
	{Role: extraction.RoleCompanion, Text: "What do you like to do when you feel better?"},
	{Role: extraction.RoleMember, Text: "I like drawing dragons. I drew one at recess and it made me feel proud."},
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "extractcheck:", err)
		os.Exit(1)
	}
}

func run() error {
	file := flag.String("file", "", "JSON file with the transcript: [{\"role\":\"member|companion\",\"text\":\"...\"}]")
	name := flag.String("name", "Alex", "the speaker's first name")
	age := flag.Int("age", 10, "the speaker's age")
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
	turns := sample
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		var raw []struct{ Role, Text string }
		if err := json.Unmarshal(b, &raw); err != nil {
			return fmt.Errorf("parse %s: %w", *file, err)
		}
		turns = nil
		for _, t := range raw {
			turns = append(turns, extraction.Turn{Role: t.Role, Text: t.Text})
		}
	}

	c, err := llm.New(kg.LLM)
	if err != nil {
		return err
	}
	c = twostep.Scripted(c)
	s := twostep.New(c, twostep.Config{
		ClaimModel: kg.LLM.ClaimModel, GraphModel: kg.LLM.GraphModel,
		ClaimCap: kg.ClaimCap, EntityCap: kg.EntityCap, RelationshipCap: kg.RelationshipCap,
		Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	in := extraction.Input{MemberName: *name, Age: *age, CallDate: time.Now(), Turns: turns}
	claims, graph, err := extraction.Run(ctx, s, in)
	if err != nil {
		return err
	}

	fmt.Printf("provider=%s pipeline=%s\n\nCLAIMS (%d)\n", c.Name(), s.Name(), len(claims.Claims))
	for _, cl := range claims.Claims {
		fmt.Printf("  %s [%s %.2f] %s\n", cl.Key, cl.Inference, cl.Confidence, cl.Text)
		for _, e := range cl.Evidence {
			fmt.Printf("       %s: %q\n", e.Role, e.Quote)
		}
	}
	fmt.Printf("\nENTITIES (%d)\n", len(graph.Entities))
	for _, e := range graph.Entities {
		fmt.Printf("  %-16s %-24s mentions=%d claims=%v\n", e.Label, e.Name, e.Mentions, e.Claims)
	}
	fmt.Printf("\nRELATIONSHIPS (%d)\n", len(graph.Relationships))
	for _, r := range graph.Relationships {
		fmt.Printf("  %s -[%s]-> %s  (%s %.2f) claims=%v\n", r.Source, r.Relation, r.Target, r.Inference, r.Confidence, r.Claims)
	}
	u := claims.Usage.Add(graph.Usage)
	if u.PromptTokens+u.CompletionTokens > 0 {
		fmt.Printf("\ntokens: prompt=%d completion=%d\n", u.PromptTokens, u.CompletionTokens)
	}
	return nil
}
