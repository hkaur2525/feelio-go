package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// PruneEvidence erases the verbatim quotes the graph keeps as evidence once they
// are older than maxAge: the snippet on edge mentions and the quotes inside
// claims. The graph itself (nodes, edges, counts, claim wording) stays; only the
// child's own words are removed. A zero or negative maxAge does nothing. It
// returns the number of rows changed.
func PruneEvidence(ctx context.Context, db kg.DBTX, maxAge time.Duration) (int64, error) {
	if maxAge <= 0 {
		return 0, nil
	}
	secs := maxAge.Seconds()
	var total int64
	tag, err := db.Exec(ctx, `
UPDATE kg_edge_mentions_log SET evidence_snippet = ''
WHERE evidence_snippet <> '' AND mentioned_at < now() - make_interval(secs => $1)`, secs)
	if err != nil {
		return total, fmt.Errorf("prune edge evidence: %w", err)
	}
	total += tag.RowsAffected()
	tag, err = db.Exec(ctx, `
UPDATE kg_claims SET evidence = '[]'::jsonb
WHERE evidence <> '[]'::jsonb AND created_at < now() - make_interval(secs => $1)`, secs)
	if err != nil {
		return total, fmt.Errorf("prune claim evidence: %w", err)
	}
	return total + tag.RowsAffected(), nil
}
