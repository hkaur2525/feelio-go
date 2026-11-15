package kg

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TxBeginner starts transactions; *pgxpool.Pool satisfies it.
type TxBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// InTx runs fn in a transaction on db, committing on success and rolling back
// (even if ctx was cancelled) on error.
func InTx(ctx context.Context, db TxBeginner, fn func(tx pgx.Tx) error) (err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpsertNode creates the node (member, label, key) or refreshes it, returning
// its id. An existing node keeps its name and description (the first wording
// wins, so labels do not flicker between sessions) and gains an embedding only
// if it had none. Counters are not touched here: call RecomputeNodes after the
// mentions are written.
func UpsertNode(ctx context.Context, q DBTX, n NodeUpsert) (uuid.UUID, error) {
	if !ValidLabel(n.Label) {
		return uuid.Nil, fmt.Errorf("unknown node label %q", n.Label)
	}
	if n.Key == "" || n.Name == "" {
		return uuid.Nil, errors.New("node needs a key and a name")
	}
	if len(n.Embedding) > 0 && n.EmbeddingModel == "" {
		return uuid.Nil, errors.New("node embedding needs an embedding model")
	}
	var emb, model string
	if len(n.Embedding) > 0 {
		emb, model = vectorLiteral(n.Embedding), n.EmbeddingModel
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `
INSERT INTO kg_nodes (family_member_id, label, canonical_key, name, description, embedding, embedding_model, first_seen, last_seen)
VALUES ($1, $2, $3, $4, $5, NULLIF($6::text, '')::vector, NULLIF($7::text, ''), $8, $8)
ON CONFLICT (family_member_id, label, canonical_key) DO UPDATE SET
    description     = CASE WHEN kg_nodes.description = '' THEN EXCLUDED.description ELSE kg_nodes.description END,
    embedding       = COALESCE(kg_nodes.embedding, EXCLUDED.embedding),
    embedding_model = CASE WHEN kg_nodes.embedding IS NULL THEN EXCLUDED.embedding_model ELSE kg_nodes.embedding_model END,
    updated_at      = now()
RETURNING id`,
		n.FamilyMemberID, n.Label, n.Key, n.Name, n.Description, emb, model, n.SeenAt).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("upsert node %s/%s: %w", n.Label, n.Key, err)
	}
	return id, nil
}

// AddAlias records that aliasKey resolves to nodeID for this child and label.
// An existing alias is left alone.
func AddAlias(ctx context.Context, q DBTX, memberID uuid.UUID, label, aliasKey string, nodeID uuid.UUID) error {
	if aliasKey == "" {
		return nil
	}
	_, err := q.Exec(ctx, `
INSERT INTO kg_node_aliases (family_member_id, label, alias_key, node_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (family_member_id, label, alias_key) DO NOTHING`, memberID, label, aliasKey, nodeID)
	if err != nil {
		return fmt.Errorf("add alias %q: %w", aliasKey, err)
	}
	return nil
}

// UpsertEdge creates the edge (member, source, relation, target) or reactivates
// it, returning its id. Counters are derived later by RecomputeEdges.
func UpsertEdge(ctx context.Context, q DBTX, e EdgeUpsert) (uuid.UUID, error) {
	if !ValidRelation(e.Relation) {
		return uuid.Nil, fmt.Errorf("unknown relation %q", e.Relation)
	}
	if !ValidInference(e.InferenceLevel) {
		return uuid.Nil, fmt.Errorf("unknown inference level %q", e.InferenceLevel)
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `
INSERT INTO kg_edges (family_member_id, source_id, target_id, relation, inference_level, confidence, first_seen, last_seen)
VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
ON CONFLICT (family_member_id, source_id, target_id, relation) DO UPDATE SET
    is_active  = true,
    updated_at = now()
RETURNING id`,
		e.FamilyMemberID, e.SourceID, e.TargetID, e.Relation, e.InferenceLevel, e.Confidence, e.SeenAt).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("upsert edge %s: %w", e.Relation, err)
	}
	return id, nil
}

// AddNodeMention writes the node's row for a call. If two extracted entities
// resolved to the same node in one call, their counts add up.
func AddNodeMention(ctx context.Context, q DBTX, m NodeMention) error {
	_, err := q.Exec(ctx, `
INSERT INTO kg_node_mentions_log (family_member_id, node_id, call_id, extraction_run_id, mentioned_at, count_in_call)
VALUES ($1, $2, $3, $4, $5, GREATEST($6, 1))
ON CONFLICT (node_id, call_id) DO UPDATE SET
    count_in_call     = kg_node_mentions_log.count_in_call + EXCLUDED.count_in_call,
    extraction_run_id = EXCLUDED.extraction_run_id`,
		m.FamilyMemberID, m.NodeID, m.CallID, m.RunID, m.MentionedAt, m.Count)
	if err != nil {
		return fmt.Errorf("add node mention: %w", err)
	}
	return nil
}

// AddEdgeMention writes the edge's row for a call. Duplicates within a call merge:
// counts add, claim keys union, the stronger inference level and higher confidence win.
func AddEdgeMention(ctx context.Context, q DBTX, m EdgeMention) error {
	if !ValidInference(m.InferenceLevel) {
		return fmt.Errorf("unknown inference level %q", m.InferenceLevel)
	}
	keys := m.ClaimKeys
	if keys == nil {
		keys = []string{}
	}
	_, err := q.Exec(ctx, `
INSERT INTO kg_edge_mentions_log
    (family_member_id, edge_id, call_id, extraction_run_id, mentioned_at, count_in_call,
     evidence_snippet, claim_keys, inference_level, confidence)
VALUES ($1, $2, $3, $4, $5, GREATEST($6, 1), $7, $8::text[], $9, $10)
ON CONFLICT (edge_id, call_id) DO UPDATE SET
    count_in_call     = kg_edge_mentions_log.count_in_call + EXCLUDED.count_in_call,
    extraction_run_id = EXCLUDED.extraction_run_id,
    evidence_snippet  = CASE WHEN kg_edge_mentions_log.evidence_snippet = '' THEN EXCLUDED.evidence_snippet
                             ELSE kg_edge_mentions_log.evidence_snippet END,
    claim_keys        = ARRAY(SELECT DISTINCT k FROM unnest(kg_edge_mentions_log.claim_keys || EXCLUDED.claim_keys) AS k ORDER BY k),
    inference_level   = CASE WHEN 'stated'   IN (kg_edge_mentions_log.inference_level, EXCLUDED.inference_level) THEN 'stated'
                             WHEN 'observed' IN (kg_edge_mentions_log.inference_level, EXCLUDED.inference_level) THEN 'observed'
                             ELSE 'inferred' END,
    confidence        = GREATEST(kg_edge_mentions_log.confidence, EXCLUDED.confidence)`,
		m.FamilyMemberID, m.EdgeID, m.CallID, m.RunID, m.MentionedAt, m.Count,
		m.Evidence, keys, m.InferenceLevel, m.Confidence)
	if err != nil {
		return fmt.Errorf("add edge mention: %w", err)
	}
	return nil
}

// ClearCall deletes every mention row a call wrote, returning the node and edge
// ids whose counters are now stale. It is the first step of re-extracting a call.
func ClearCall(ctx context.Context, q DBTX, memberID, callID uuid.UUID) (nodes, edges []uuid.UUID, err error) {
	var nodeStrs, edgeStrs []string
	if err = q.QueryRow(ctx, `
WITH d AS (DELETE FROM kg_node_mentions_log WHERE call_id = $1 AND family_member_id = $2 RETURNING node_id)
SELECT COALESCE(array_agg(DISTINCT node_id::text), '{}') FROM d`, callID, memberID).Scan(&nodeStrs); err != nil {
		return nil, nil, fmt.Errorf("clear node mentions: %w", err)
	}
	if err = q.QueryRow(ctx, `
WITH d AS (DELETE FROM kg_edge_mentions_log WHERE call_id = $1 AND family_member_id = $2 RETURNING edge_id)
SELECT COALESCE(array_agg(DISTINCT edge_id::text), '{}') FROM d`, callID, memberID).Scan(&edgeStrs); err != nil {
		return nil, nil, fmt.Errorf("clear edge mentions: %w", err)
	}
	if nodes, err = parseIDs(nodeStrs); err != nil {
		return nil, nil, err
	}
	if edges, err = parseIDs(edgeStrs); err != nil {
		return nil, nil, err
	}
	return nodes, edges, nil
}

// RecomputeNodes rebuilds the counters of the given nodes from the mention log:
// total_mentions is the sum of in-call counts, distinct_sessions the number of
// calls, first_seen/last_seen the earliest and latest call.
func RecomputeNodes(ctx context.Context, q DBTX, memberID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := q.Exec(ctx, `
UPDATE kg_nodes n SET
    total_mentions    = s.total,
    distinct_sessions = s.sessions,
    first_seen        = s.first_at,
    last_seen         = s.last_at,
    updated_at        = now()
FROM (
    SELECT node_id, SUM(count_in_call)::int AS total, COUNT(*)::int AS sessions,
           MIN(mentioned_at) AS first_at, MAX(mentioned_at) AS last_at
    FROM kg_node_mentions_log
    WHERE family_member_id = $1 AND node_id = ANY($2::uuid[])
    GROUP BY node_id
) s
WHERE n.id = s.node_id AND n.family_member_id = $1`, memberID, idStrings(ids))
	if err != nil {
		return fmt.Errorf("recompute nodes: %w", err)
	}
	return nil
}

// RecomputeEdges rebuilds the counters of the given edges from the mention log,
// including the strongest inference level seen and the mean confidence.
func RecomputeEdges(ctx context.Context, q DBTX, memberID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := q.Exec(ctx, `
UPDATE kg_edges e SET
    total_occurrences = s.total,
    distinct_sessions = s.sessions,
    first_seen        = s.first_at,
    last_seen         = s.last_at,
    inference_level   = s.level,
    confidence        = s.conf,
    updated_at        = now()
FROM (
    SELECT edge_id, SUM(count_in_call)::int AS total, COUNT(*)::int AS sessions,
           MIN(mentioned_at) AS first_at, MAX(mentioned_at) AS last_at,
           CASE WHEN bool_or(inference_level = 'stated') THEN 'stated'
                WHEN bool_or(inference_level = 'observed') THEN 'observed'
                ELSE 'inferred' END AS level,
           ROUND(AVG(confidence)::numeric, 3) AS conf
    FROM kg_edge_mentions_log
    WHERE family_member_id = $1 AND edge_id = ANY($2::uuid[])
    GROUP BY edge_id
) s
WHERE e.id = s.edge_id AND e.family_member_id = $1`, memberID, idStrings(ids))
	if err != nil {
		return fmt.Errorf("recompute edges: %w", err)
	}
	return nil
}

// PruneOrphans deletes the given edges and nodes that no longer have any
// mention row (for example after a re-extraction stopped finding them). Edges go
// first; deleting a node also removes its aliases and any edges left on it.
func PruneOrphans(ctx context.Context, q DBTX, memberID uuid.UUID, nodes, edges []uuid.UUID) error {
	if len(edges) > 0 {
		if _, err := q.Exec(ctx, `
DELETE FROM kg_edges e
WHERE e.family_member_id = $1 AND e.id = ANY($2::uuid[])
  AND NOT EXISTS (SELECT 1 FROM kg_edge_mentions_log m WHERE m.edge_id = e.id)`, memberID, idStrings(edges)); err != nil {
			return fmt.Errorf("prune edges: %w", err)
		}
	}
	if len(nodes) > 0 {
		if _, err := q.Exec(ctx, `
DELETE FROM kg_nodes n
WHERE n.family_member_id = $1 AND n.id = ANY($2::uuid[])
  AND NOT EXISTS (SELECT 1 FROM kg_node_mentions_log m WHERE m.node_id = n.id)`, memberID, idStrings(nodes)); err != nil {
			return fmt.Errorf("prune nodes: %w", err)
		}
	}
	return nil
}

// FindNodeByKey returns the node (member, label, key), or ErrNotFound.
func FindNodeByKey(ctx context.Context, q DBTX, memberID uuid.UUID, label, key string) (Node, error) {
	return scanNode(q.QueryRow(ctx, `SELECT `+nodeCols+` FROM kg_nodes n
WHERE n.family_member_id = $1 AND n.label = $2 AND n.canonical_key = $3`, memberID, label, key))
}

// FindNodeByAlias returns the node an alias points to, or ErrNotFound.
func FindNodeByAlias(ctx context.Context, q DBTX, memberID uuid.UUID, label, aliasKey string) (Node, error) {
	return scanNode(q.QueryRow(ctx, `SELECT `+nodeCols+` FROM kg_node_aliases a
JOIN kg_nodes n ON n.id = a.node_id AND n.family_member_id = a.family_member_id
WHERE a.family_member_id = $1 AND a.label = $2 AND a.alias_key = $3`, memberID, label, aliasKey))
}
