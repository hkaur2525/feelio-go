package twostep

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/hkaur2525/feelio/internal/memory/extraction"
	"github.com/hkaur2525/feelio/internal/memory/llm"
)

// Config sets the models and budgets of the strategy.
type Config struct {
	// ClaimModel and GraphModel override the provider's default model per call
	// (for Azure OpenAI, deployment names). Empty uses the provider default.
	ClaimModel string
	GraphModel string

	ClaimCap        int
	EntityCap       int
	RelationshipCap int

	Log *slog.Logger
}

func (c Config) withDefaults() Config {
	if c.ClaimCap <= 0 {
		c.ClaimCap = 8
	}
	if c.EntityCap <= 0 {
		c.EntityCap = 12
	}
	if c.RelationshipCap <= 0 {
		c.RelationshipCap = 18
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	return c
}

// Strategy is the two-call extraction pipeline.
type Strategy struct {
	llm llm.JSONCompleter
	cfg Config
}

// New builds the strategy on a JSONCompleter.
func New(c llm.JSONCompleter, cfg Config) *Strategy {
	return &Strategy{llm: c, cfg: cfg.withDefaults()}
}

var _ extraction.Strategy = (*Strategy)(nil)

// Name implements extraction.Strategy.
func (s *Strategy) Name() string { return extraction.PipelineVersion }

func usageOf(r llm.JSONResponse) extraction.Usage {
	if r.Usage == nil {
		return extraction.Usage{}
	}
	return extraction.Usage{PromptTokens: r.Usage.PromptTokens, CompletionTokens: r.Usage.CompletionTokens}
}

// ExtractClaims implements extraction.Strategy (call 1). A call in which the
// Speaker said nothing returns an empty layer without contacting the model.
func (s *Strategy) ExtractClaims(ctx context.Context, in extraction.Input) (extraction.ClaimLayer, error) {
	if !hasSpeakerText(in.Turns) {
		return extraction.ClaimLayer{}, nil
	}
	resp, err := s.llm.CompleteJSON(ctx, llm.JSONRequest{
		Kind:       llm.CallKindClaimLayer,
		Model:      s.cfg.ClaimModel,
		System:     claimPrompt,
		User:       claimUserMessage(in, s.cfg.ClaimCap),
		Schema:     claimSchema(),
		SchemaName: "claim_layer",
	})
	if err != nil {
		return extraction.ClaimLayer{}, fmt.Errorf("claim layer call: %w", err)
	}
	var raw rawClaims
	if err := decodeJSON(resp.Text, &raw); err != nil {
		return extraction.ClaimLayer{}, fmt.Errorf("claim layer call: %w", &llm.ParseError{Err: err})
	}
	claims, dropped := normalizeClaims(raw.Claims, in.Turns, s.cfg.ClaimCap)
	s.cfg.Log.Debug("claim layer normalised", "received", len(raw.Claims), "kept", len(claims), "discards", dropped.String())
	return extraction.ClaimLayer{Claims: claims, Model: resp.Model, Usage: usageOf(resp)}, nil
}

// ProjectGraph implements extraction.Strategy (call 2). It sees the claims only,
// never the transcript.
func (s *Strategy) ProjectGraph(ctx context.Context, in extraction.Input, cl extraction.ClaimLayer) (extraction.GraphProjection, error) {
	if len(cl.Claims) == 0 {
		return extraction.GraphProjection{}, nil
	}
	resp, err := s.llm.CompleteJSON(ctx, llm.JSONRequest{
		Kind:       llm.CallKindGraphProjection,
		Model:      s.cfg.GraphModel,
		System:     graphPrompt,
		User:       graphUserMessage(in, cl.Claims, s.cfg.EntityCap, s.cfg.RelationshipCap),
		Schema:     graphSchema(),
		SchemaName: "graph_projection",
	})
	if err != nil {
		return extraction.GraphProjection{}, fmt.Errorf("graph projection call: %w", err)
	}
	var raw rawGraph
	if err := decodeJSON(resp.Text, &raw); err != nil {
		return extraction.GraphProjection{}, fmt.Errorf("graph projection call: %w", &llm.ParseError{Err: err})
	}
	ents, rels, dropped := normalizeGraph(raw, cl.Claims, in, s.cfg.EntityCap, s.cfg.RelationshipCap)
	s.cfg.Log.Debug("graph projection normalised",
		"entities_received", len(raw.Entities), "entities_kept", len(ents),
		"relationships_received", len(raw.Relationships), "relationships_kept", len(rels), "discards", dropped.String())
	return extraction.GraphProjection{Entities: ents, Relationships: rels, Model: resp.Model, Usage: usageOf(resp)}, nil
}

func hasSpeakerText(turns []extraction.Turn) bool {
	for _, t := range turns {
		if t.Role == extraction.RoleMember && normText(t.Text) != "" {
			return true
		}
	}
	return false
}
