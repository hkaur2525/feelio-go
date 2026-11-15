package insights

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// ErrProtected is returned when asked to forget something that cannot be
// forgotten on its own (the child's own node).
var ErrProtected = errors.New("insights: this cannot be removed on its own")

// ForgetNode removes one remembered thing from the child's memory, together with
// everything linked to it, and stops it being learned again. Calls, transcripts
// and summaries are not touched. The memory briefing is rebuilt in the background.
func (s *Service) ForgetNode(ctx context.Context, memberID, nodeID uuid.UUID) error {
	err := kg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := kg.GetNode(ctx, tx, memberID, nodeID)
		if err != nil {
			return mapNotFound(err)
		}
		if n.Label == kg.LabelSelf {
			return ErrProtected
		}
		// Suppress the node's own key and every alias that points at it.
		if _, err := tx.Exec(ctx, `
INSERT INTO kg_suppressions (family_member_id, label, canonical_key)
SELECT $1::uuid, $2::text, $3::text
UNION
SELECT family_member_id, label, alias_key FROM kg_node_aliases WHERE node_id = $4 AND family_member_id = $1
ON CONFLICT DO NOTHING`, memberID, n.Label, n.Key, n.ID); err != nil {
			return fmt.Errorf("suppress node: %w", err)
		}
		// Claims that mention it would otherwise resurface in "last time" notes.
		if _, err := tx.Exec(ctx, `
UPDATE kg_claims SET status = 'superseded'
WHERE family_member_id = $1 AND status = 'active' AND position(lower($2::text) in lower(claim_text)) > 0`,
			memberID, n.Name); err != nil {
			return fmt.Errorf("retire claims: %w", err)
		}
		// Cascades remove its edges, aliases and both mention logs.
		if _, err := tx.Exec(ctx, `DELETE FROM kg_nodes WHERE id = $1 AND family_member_id = $2`, n.ID, memberID); err != nil {
			return fmt.Errorf("delete node: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.requestCardRebuild(ctx, memberID)
}

// ClearMemory erases everything remembered about the child: the graph, the
// analysed claims and the memory briefing. Calls, transcripts and summaries are
// kept. Calls that started before now will not be analysed again, so the memory
// starts afresh with the next conversation. Pending extraction jobs for the
// child are cancelled.
func (s *Service) ClearMemory(ctx context.Context, memberID uuid.UUID) error {
	return kg.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		stmts := []struct{ what, sql string }{
			{"graph", `DELETE FROM kg_nodes WHERE family_member_id = $1`}, // cascades edges, aliases and mention logs
			{"claims", `DELETE FROM kg_claims WHERE family_member_id = $1`},
			{"card", `DELETE FROM memory_cards WHERE family_member_id = $1`},
			{"jobs", `UPDATE kg_jobs SET status = 'failed', locked_at = NULL, last_error = 'memory cleared', updated_at = now()
			          WHERE family_member_id = $1 AND status IN ('queued', 'running')`},
			{"state", `INSERT INTO kg_memory_state (family_member_id, cleared_at) VALUES ($1, now())
			           ON CONFLICT (family_member_id) DO UPDATE SET cleared_at = now(), updated_at = now()`},
		}
		for _, st := range stmts {
			if _, err := tx.Exec(ctx, st.sql, memberID); err != nil {
				return fmt.Errorf("clear %s: %w", st.what, err)
			}
		}
		return nil
	})
}

func (s *Service) requestCardRebuild(ctx context.Context, memberID uuid.UUID) error {
	if _, err := s.queue.EnqueueRebuildCard(ctx, memberID); err != nil {
		return fmt.Errorf("queue memory rebuild: %w", err)
	}
	return nil
}
