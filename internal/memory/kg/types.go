package kg

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DBTX is the subset of pgx implemented by both *pgxpool.Pool and pgx.Tx, so
// repository functions run inside or outside a transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Node is a canonical entity in one child's graph.
type Node struct {
	ID               uuid.UUID `json:"id"`
	FamilyMemberID   uuid.UUID `json:"family_member_id"`
	Label            string    `json:"label"`
	Key              string    `json:"key"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	TotalMentions    int       `json:"total_mentions"`
	DistinctSessions int       `json:"distinct_sessions"`
	FirstSeen        time.Time `json:"first_seen"`
	LastSeen         time.Time `json:"last_seen"`
}

// Edge is a directed relationship between two nodes of the same child.
type Edge struct {
	ID               uuid.UUID `json:"id"`
	FamilyMemberID   uuid.UUID `json:"family_member_id"`
	SourceID         uuid.UUID `json:"source_id"`
	TargetID         uuid.UUID `json:"target_id"`
	Relation         string    `json:"relation"`
	TotalOccurrences int       `json:"total_occurrences"`
	DistinctSessions int       `json:"distinct_sessions"`
	FirstSeen        time.Time `json:"first_seen"`
	LastSeen         time.Time `json:"last_seen"`
	IsActive         bool      `json:"is_active"`
	InferenceLevel   string    `json:"inference_level"`
	Confidence       *float64  `json:"confidence,omitempty"`
}

// NodeUpsert describes a node to create or refresh.
type NodeUpsert struct {
	FamilyMemberID uuid.UUID
	Label          string
	Key            string
	Name           string
	Description    string
	// Embedding is optional (closed-taxonomy labels have none). When set,
	// EmbeddingModel must name the model that produced it.
	Embedding      []float32
	EmbeddingModel string
	SeenAt         time.Time
}

// EdgeUpsert describes an edge to create or refresh.
type EdgeUpsert struct {
	FamilyMemberID uuid.UUID
	SourceID       uuid.UUID
	TargetID       uuid.UUID
	Relation       string
	InferenceLevel string
	Confidence     float64
	SeenAt         time.Time
}

// NodeMention records that a node came up in a call.
type NodeMention struct {
	FamilyMemberID uuid.UUID
	NodeID         uuid.UUID
	CallID         uuid.UUID
	RunID          uuid.UUID
	MentionedAt    time.Time
	Count          int
}

// EdgeMention records that an edge came up in a call.
type EdgeMention struct {
	FamilyMemberID uuid.UUID
	EdgeID         uuid.UUID
	CallID         uuid.UUID
	RunID          uuid.UUID
	MentionedAt    time.Time
	Count          int
	Evidence       string
	ClaimKeys      []string
	InferenceLevel string
	Confidence     float64
}

// vectorLiteral renders a vector in pgvector's text form, "[0.1,0.2,...]". It is
// passed as text and cast with ::vector in SQL, so no pgx type registration is
// needed (which would fail on connections opened before the extension exists).
func vectorLiteral(v []float32) string {
	var b strings.Builder
	b.Grow(len(v) * 10)
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// idStrings converts ids to strings for ::uuid[] parameters, which encode the
// same way under both pgx protocols (including pgbouncer's simple protocol).
func idStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func parseIDs(ss []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(ss))
	for _, s := range ss {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fmt.Errorf("parse id %q: %w", s, err)
		}
		out = append(out, id)
	}
	return out, nil
}
