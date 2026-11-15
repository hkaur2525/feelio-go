package card

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// Options configure a Builder.
type Options struct {
	// Lookback is how far back the briefing reads (default 180 days): older
	// mentions no longer shape what the companion brings up.
	Lookback time.Duration
	// CharBudget caps the rendered text (default DefaultCharBudget).
	CharBudget int
	// Now overrides the clock in tests.
	Now func() time.Time
}

// Builder maintains memory_cards. It satisfies ingest.CardBuilder.
type Builder struct {
	pool *pgxpool.Pool
	opts Options
	log  *slog.Logger
}

// NewBuilder creates a Builder.
func NewBuilder(pool *pgxpool.Pool, opts Options, log *slog.Logger) *Builder {
	if opts.Lookback <= 0 {
		opts.Lookback = 180 * 24 * time.Hour
	}
	if opts.CharBudget <= 0 {
		opts.CharBudget = DefaultCharBudget
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Builder{pool: pool, opts: opts, log: log}
}

// agentRelations are the relations the briefing draws on.
var agentRelations = []string{
	kg.RelSupportedBy, kg.RelEnjoys, kg.RelCopesWith, kg.RelHelpsWith, kg.RelConflictWith,
	kg.RelWorriesAbout, kg.RelDislikes, kg.RelFeelsAbout, kg.RelTriggeredBy,
}

// Rebuild recomputes a child's briefing from the graph and stores it. sourceRunID
// is the extraction run that triggered it (uuid.Nil if none). When there is
// nothing worth remembering the stored card becomes empty.
func (b *Builder) Rebuild(ctx context.Context, memberID, sourceRunID uuid.UUID) error {
	now := b.opts.Now().UTC()
	in := Input{Now: now}

	err := b.pool.QueryRow(ctx, `
SELECT count(*)::int, COALESCE(max(started_at), 'epoch'::timestamptz)
FROM calls WHERE family_member_id = $1 AND status = 'completed'`, memberID).Scan(&in.Sessions, &in.LastSessionAt)
	if err != nil {
		return fmt.Errorf("count sessions: %w", err)
	}
	if in.Sessions == 0 {
		in.LastSessionAt = time.Time{}
	}

	edges, err := kg.TopEdges(ctx, b.pool, memberID, kg.RankParams{
		Relations: agentRelations, AgentSafeOnly: true, Now: now, Since: now.Add(-b.opts.Lookback), Limit: 60,
	})
	if err != nil {
		return err
	}
	in.Edges = edges

	if in.LastClaims, err = b.lastClaims(ctx, memberID); err != nil {
		return err
	}

	card, text := Render(in, b.opts.CharBudget)
	raw, err := json.Marshal(card)
	if err != nil {
		return err
	}
	var src any
	if sourceRunID != uuid.Nil {
		src = sourceRunID
	}
	_, err = b.pool.Exec(ctx, `
INSERT INTO memory_cards (family_member_id, card, rendered_text, source_run_id, updated_at)
VALUES ($1, $2::jsonb, $3, $4, now())
ON CONFLICT (family_member_id) DO UPDATE SET
    card = EXCLUDED.card, rendered_text = EXCLUDED.rendered_text,
    source_run_id = COALESCE(EXCLUDED.source_run_id, memory_cards.source_run_id), updated_at = now()`,
		memberID, string(raw), text, src)
	if err != nil {
		return fmt.Errorf("store memory card: %w", err)
	}
	b.log.Info("memory card rebuilt", "family_member_id", memberID.String(), "chars", len(text), "sessions", in.Sessions)
	return nil
}

// lastClaims returns the stated or observed claims of the child's most recent
// session that has any, most important first.
func (b *Builder) lastClaims(ctx context.Context, memberID uuid.UUID) ([]string, error) {
	rows, err := b.pool.Query(ctx, `
SELECT k.claim_text
FROM kg_claims k
WHERE k.family_member_id = $1 AND k.status = 'active' AND k.inference_level IN ('stated', 'observed')
  AND k.call_id = (
      SELECT c.id FROM calls c
      WHERE c.family_member_id = $1 AND c.status = 'completed'
        AND EXISTS (SELECT 1 FROM kg_claims k2 WHERE k2.call_id = c.id AND k2.status = 'active'
                    AND k2.inference_level IN ('stated', 'observed'))
      ORDER BY c.started_at DESC LIMIT 1)
ORDER BY k.priority_rank
LIMIT 3`, memberID)
	if err != nil {
		return nil, fmt.Errorf("last claims: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Briefing returns the rendered briefing for a child, or "" when there is none.
// It is one primary-key read.
func (b *Builder) Briefing(ctx context.Context, memberID uuid.UUID) (string, error) {
	var text string
	err := b.pool.QueryRow(ctx, `SELECT rendered_text FROM memory_cards WHERE family_member_id = $1`, memberID).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read memory card: %w", err)
	}
	return text, nil
}
