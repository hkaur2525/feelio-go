// Package extraction defines the seam between the ingest service and whatever
// turns a call transcript into graph-ready claims, entities and relationships.
// It imports only the standard library so every other package can depend on it
// without creating an import cycle.
//
// Extraction is two calls with a durable step between them:
//
//  1. ExtractClaims compresses the transcript into a few analytical claims, each
//     backed by short quotes. The ingest service stores them.
//  2. ProjectGraph turns the stored claims (never the raw transcript) into a
//     budgeted set of entities and relationships, each tied to claim keys.
//
// A projection failure therefore never loses the claims.
package extraction

import (
	"context"
	"time"
)

// Version identifiers recorded on every extraction run. Bump a prompt version
// whenever its text changes (a test enforces this), so runs stay attributable.
const (
	PipelineVersion    = "two_step/v1"
	ClaimPromptVersion = "claim_layer/v1"
	GraphPromptVersion = "graph_projection/v1"
)

// Speaker roles in a transcript.
const (
	RoleMember    = "member"
	RoleCompanion = "companion"
)

// Turn is one utterance of the call.
type Turn struct {
	Role string
	Text string
}

// KnownNode is a node the child's graph already has, offered to the model as a
// hint so it reuses the same wording instead of inventing a variant.
type KnownNode struct {
	Label string
	Name  string
}

// Input is one call to extract.
type Input struct {
	MemberName string
	Age        int
	CallDate   time.Time
	Turns      []Turn
	// Known are the child's most relevant existing nodes. Optional.
	Known []KnownNode
}

// Inference levels of a claim or relationship.
const (
	Stated   = "stated"
	Observed = "observed"
	Inferred = "inferred"
)

// Evidence is a short quote from the transcript backing a claim.
type Evidence struct {
	Quote string
	// Role is "supports" or "context".
	Role string
}

// Claim is one analytical statement about the call.
type Claim struct {
	// Key is a run-local id ("c1", "c2", ...), contiguous from 1 in priority order.
	Key        string
	Text       string
	Inference  string
	Confidence float64
	Rank       int
	Evidence   []Evidence
}

// ClaimLayer is the result of the first call.
type ClaimLayer struct {
	Claims []Claim
	Model  string
	Usage  Usage
}

// Entity is a candidate graph node.
type Entity struct {
	Name        string
	Label       string
	Description string
	// Claims are the keys of the claims that justify this entity.
	Claims []string
	// Mentions is how many times the child's own turns name it (at least 1).
	Mentions int
}

// Relationship is a candidate graph edge between two entities of the same call.
type Relationship struct {
	// Source and Target are entity names from the same projection.
	Source     string
	Target     string
	Relation   string
	Inference  string
	Confidence float64
	// Evidence is a short quote taken from the supporting claims.
	Evidence string
	Claims   []string
}

// GraphProjection is the result of the second call.
type GraphProjection struct {
	Entities      []Entity
	Relationships []Relationship
	Model         string
	Usage         Usage
}

// Usage is the token count of one or both calls.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
}

// Add returns the sum of two usages.
func (u Usage) Add(o Usage) Usage {
	return Usage{PromptTokens: u.PromptTokens + o.PromptTokens, CompletionTokens: u.CompletionTokens + o.CompletionTokens}
}

// Strategy extracts a call in two steps.
type Strategy interface {
	// ExtractClaims runs the first call. An empty ClaimLayer (no usable claims)
	// is a valid result, not an error.
	ExtractClaims(ctx context.Context, in Input) (ClaimLayer, error)
	// ProjectGraph runs the second call from stored claims.
	ProjectGraph(ctx context.Context, in Input, claims ClaimLayer) (GraphProjection, error)
	// Name identifies the strategy in logs and in extraction_runs.pipeline_version.
	Name() string
}

// Run executes both steps without persisting in between. Command-line tools and
// tests use it; the ingest service calls the steps separately.
func Run(ctx context.Context, s Strategy, in Input) (ClaimLayer, GraphProjection, error) {
	cl, err := s.ExtractClaims(ctx, in)
	if err != nil || len(cl.Claims) == 0 {
		return cl, GraphProjection{}, err
	}
	gp, err := s.ProjectGraph(ctx, in, cl)
	return cl, gp, err
}
