package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/memory/card"
	"github.com/hkaur2525/feelio/internal/memory/embedder"
	"github.com/hkaur2525/feelio/internal/memory/extraction/twostep"
	"github.com/hkaur2525/feelio/internal/memory/ingest"
	"github.com/hkaur2525/feelio/internal/memory/jobs"
	"github.com/hkaur2525/feelio/internal/memory/kg"
	"github.com/hkaur2525/feelio/internal/memory/llm"
)

// kgRuntime is the knowledge-graph feature wired together. It implements
// live.KnowledgeGraph for the call engine.
type kgRuntime struct {
	Queue  *jobs.Queue
	Cards  *card.Builder
	Ingest *ingest.Service
	Worker *jobs.Worker
}

// EnqueueExtractCall queues extraction of a completed call.
func (k *kgRuntime) EnqueueExtractCall(ctx context.Context, callID uuid.UUID) (bool, error) {
	return k.Queue.EnqueueExtractCall(ctx, callID)
}

// Briefing returns the child's memory briefing for the system prompt.
func (k *kgRuntime) Briefing(ctx context.Context, memberID uuid.UUID) (string, error) {
	return k.Cards.Briefing(ctx, memberID)
}

// buildKG assembles the feature from configuration. It returns (nil, nil) when
// KG_ENABLED is false, so the rest of the server runs exactly as before. The
// admin command passes force to use the configured providers regardless.
func buildKG(cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger, force bool) (*kgRuntime, error) {
	if !cfg.KG.Enabled && !force {
		return nil, nil
	}
	emb, err := embedder.New(cfg.KG.Embedder)
	if err != nil {
		return nil, fmt.Errorf("embedder: %w", err)
	}
	if err := embedder.ValidateDimension(emb, config.EmbeddingDimension); err != nil {
		return nil, err
	}
	completer, err := llm.New(cfg.KG.LLM)
	if err != nil {
		return nil, fmt.Errorf("extraction llm: %w", err)
	}
	completer = twostep.Scripted(completer)

	strategy := twostep.New(completer, twostep.Config{
		ClaimModel: cfg.KG.LLM.ClaimModel, GraphModel: cfg.KG.LLM.GraphModel,
		ClaimCap: cfg.KG.ClaimCap, EntityCap: cfg.KG.EntityCap, RelationshipCap: cfg.KG.RelationshipCap, Log: log,
	})
	resolver := kg.NewResolver(emb, cfg.KG.SimilarityFor, log)
	cards := card.NewBuilder(pool, card.Options{}, log)
	svc := ingest.New(pool, strategy, resolver, cards, ingest.Options{
		Models: ingest.Models{Claim: cfg.KG.LLM.ClaimModel, Graph: cfg.KG.LLM.GraphModel, Embedding: emb.Model()},
		Log:    log,
	})
	queue := jobs.NewQueue(pool)
	return &kgRuntime{
		Queue: queue, Cards: cards, Ingest: svc,
		Worker: &jobs.Worker{Queue: queue, Ingest: svc, Cards: cards, Log: log,
			Opts: jobs.WorkerOptions{EvidenceRetention: cfg.KG.EvidenceRetention}},
	}, nil
}

// runKG implements `server kg <command>`, small operator tools for the feature:
//
//	kg status              job counts per state
//	kg enqueue <call_id>   queue extraction of a call
//	kg ingest <call_id>    extract a call now and print the child's graph
func runKG(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: server kg status | enqueue <call_id> | ingest <call_id>")
	}
	rt, err := buildKG(cfg, pool, log, true)
	if err != nil {
		return err
	}
	callArg := func() (uuid.UUID, error) {
		if len(args) < 2 {
			return uuid.Nil, errors.New("a call id is required")
		}
		return uuid.Parse(args[1])
	}
	switch args[0] {
	case "status":
		counts, err := rt.Queue.Counts(ctx)
		if err != nil {
			return err
		}
		fmt.Println("kg_jobs by status:", counts)
		return nil
	case "enqueue":
		id, err := callArg()
		if err != nil {
			return err
		}
		ok, err := rt.Queue.EnqueueExtractCall(ctx, id)
		if err != nil {
			return err
		}
		fmt.Println("queued:", ok, "(false means the call is not completed or already has a pending job)")
		return nil
	case "ingest":
		id, err := callArg()
		if err != nil {
			return err
		}
		ictx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		res, err := rt.Ingest.IngestCall(ictx, id)
		if err != nil {
			return err
		}
		fmt.Printf("run %s: skipped=%q claims=%d entities=%d edges=%d tokens=%d/%d\n",
			res.RunID, res.Skipped, res.Claims, res.Entities, res.Edges, res.Usage.PromptTokens, res.Usage.CompletionTokens)
		return printGraph(ctx, pool, id)
	default:
		return fmt.Errorf("unknown kg command %q", args[0])
	}
}

// printGraph shows the strongest nodes and edges of the call's child.
func printGraph(ctx context.Context, pool *pgxpool.Pool, callID uuid.UUID) error {
	var memberID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT family_member_id FROM calls WHERE id = $1`, callID).Scan(&memberID); err != nil {
		return err
	}
	nodes, err := kg.TopNodes(ctx, pool, memberID, kg.RankParams{Limit: 25})
	if err != nil {
		return err
	}
	fmt.Println("\nNODES")
	for _, n := range nodes {
		fmt.Printf("  %-16s %-26s sessions=%d mentions=%d weight=%.2f\n", n.Label, n.Name, n.DistinctSessions, n.TotalMentions, n.DecayedWeight)
	}
	edges, err := kg.TopEdges(ctx, pool, memberID, kg.RankParams{Limit: 25})
	if err != nil {
		return err
	}
	fmt.Println("\nEDGES")
	for _, e := range edges {
		fmt.Printf("  %s -[%s]-> %s  sessions=%d level=%s weight=%.2f\n", e.SourceName, e.Relation, e.TargetName, e.DistinctSessions, e.InferenceLevel, e.DecayedWeight)
	}
	return nil
}
