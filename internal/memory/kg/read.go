package kg

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrNotFound is returned when a node or edge does not exist for the child.
var ErrNotFound = errors.New("kg: not found")

// DefaultLambda is the recency decay rate per day (half-life of about 23 days).
const DefaultLambda = 0.03

const nodeCols = `n.id, n.family_member_id, n.label, n.canonical_key, n.name, n.description,
n.total_mentions, n.distinct_sessions, n.first_seen, n.last_seen`

func scanNode(row pgx.Row) (Node, error) {
	var n Node
	err := row.Scan(&n.ID, &n.FamilyMemberID, &n.Label, &n.Key, &n.Name, &n.Description,
		&n.TotalMentions, &n.DistinctSessions, &n.FirstSeen, &n.LastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return Node{}, ErrNotFound
	}
	return n, err
}

// NodeStat is a node with its recency-weighted score.
type NodeStat struct {
	Node
	// DecayedWeight sums one point per session, each discounted by
	// exp(-lambda * days since that session): recent and repeated sessions score higher.
	DecayedWeight float64 `json:"decayed_weight"`
}

// EdgeStat is an edge with both end nodes and its recency-weighted score.
type EdgeStat struct {
	Edge
	SourceLabel   string  `json:"source_label"`
	SourceKey     string  `json:"source_key"`
	SourceName    string  `json:"source_name"`
	TargetLabel   string  `json:"target_label"`
	TargetKey     string  `json:"target_key"`
	TargetName    string  `json:"target_name"`
	DecayedWeight float64 `json:"decayed_weight"`
}

// RankParams controls TopNodes and TopEdges.
type RankParams struct {
	// Labels restricts nodes (or, for edges, both end nodes) to these labels; empty means all.
	Labels []string
	// Relations restricts edges to these relations; empty means all. Ignored by TopNodes.
	Relations []string
	// Lambda is the daily decay rate; zero means DefaultLambda.
	Lambda float64
	// Now is the reference time; zero means time.Now().
	Now time.Time
	// Since ignores mentions before this time; zero means no lower bound.
	Since time.Time
	// AgentSafeOnly counts only stated and observed mentions of edges, so the
	// result can be given to the agent.
	AgentSafeOnly bool
	Limit         int
}

func (p RankParams) normalized() RankParams {
	if p.Lambda <= 0 {
		p.Lambda = DefaultLambda
	}
	if p.Now.IsZero() {
		p.Now = time.Now().UTC()
	}
	if p.Limit <= 0 || p.Limit > 500 {
		p.Limit = 50
	}
	if p.Labels == nil {
		p.Labels = []string{}
	}
	if p.Relations == nil {
		p.Relations = []string{}
	}
	return p
}

// sinceOrEpoch avoids a NULL parameter for "no lower bound".
func sinceOrEpoch(t time.Time) time.Time {
	if t.IsZero() {
		return time.Unix(0, 0).UTC()
	}
	return t
}

// TopNodes ranks a child's nodes by recency-weighted session count.
func TopNodes(ctx context.Context, q DBTX, memberID uuid.UUID, p RankParams) ([]NodeStat, error) {
	p = p.normalized()
	rows, err := q.Query(ctx, `
SELECT `+nodeCols+`,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($4::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
WHERE n.family_member_id = $1
  AND (cardinality($2::text[]) = 0 OR n.label = ANY($2::text[]))
  AND m.mentioned_at >= $5::timestamptz
GROUP BY n.id
ORDER BY w DESC, n.last_seen DESC
LIMIT $6`, memberID, p.Labels, p.Lambda, p.Now, sinceOrEpoch(p.Since), p.Limit)
	if err != nil {
		return nil, fmt.Errorf("top nodes: %w", err)
	}
	defer rows.Close()
	var out []NodeStat
	for rows.Next() {
		var s NodeStat
		if err := rows.Scan(&s.ID, &s.FamilyMemberID, &s.Label, &s.Key, &s.Name, &s.Description,
			&s.TotalMentions, &s.DistinctSessions, &s.FirstSeen, &s.LastSeen, &s.DecayedWeight); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

const edgeCols = `e.id, e.family_member_id, e.source_id, e.target_id, e.relation, e.total_occurrences,
e.distinct_sessions, e.first_seen, e.last_seen, e.is_active, e.inference_level, e.confidence::float8,
s.label, s.canonical_key, s.name, t.label, t.canonical_key, t.name`

func scanEdgeStat(rows pgx.Rows) (EdgeStat, error) {
	var s EdgeStat
	err := rows.Scan(&s.ID, &s.FamilyMemberID, &s.SourceID, &s.TargetID, &s.Relation, &s.TotalOccurrences,
		&s.DistinctSessions, &s.FirstSeen, &s.LastSeen, &s.IsActive, &s.InferenceLevel, &s.Confidence,
		&s.SourceLabel, &s.SourceKey, &s.SourceName, &s.TargetLabel, &s.TargetKey, &s.TargetName, &s.DecayedWeight)
	return s, err
}

// TopEdges ranks a child's active edges by recency-weighted session count.
func TopEdges(ctx context.Context, q DBTX, memberID uuid.UUID, p RankParams) ([]EdgeStat, error) {
	p = p.normalized()
	rows, err := q.Query(ctx, `
SELECT `+edgeCols+`,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($4::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active
  AND (cardinality($2::text[]) = 0 OR s.label = ANY($2::text[]) OR t.label = ANY($2::text[]))
  AND (cardinality($7::text[]) = 0 OR e.relation = ANY($7::text[]))
  AND m.mentioned_at >= $5::timestamptz
  AND (NOT $8::boolean OR m.inference_level <> 'inferred')
GROUP BY e.id, s.id, t.id
ORDER BY w DESC, e.last_seen DESC
LIMIT $6`, memberID, p.Labels, p.Lambda, p.Now, sinceOrEpoch(p.Since), p.Limit, p.Relations, p.AgentSafeOnly)
	if err != nil {
		return nil, fmt.Errorf("top edges: %w", err)
	}
	defer rows.Close()
	var out []EdgeStat
	for rows.Next() {
		s, err := scanEdgeStat(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Neighbor is an edge seen from one anchor node.
type Neighbor struct {
	EdgeStat
	// Direction is "out" when the anchor is the edge's source, "in" otherwise.
	Direction string `json:"direction"`
}

// Neighbors lists the active edges around a node, strongest first. It returns
// ErrNotFound if the node does not belong to the child.
func Neighbors(ctx context.Context, q DBTX, memberID, nodeID uuid.UUID, p RankParams) ([]Neighbor, error) {
	p = p.normalized()
	var exists bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM kg_nodes WHERE id = $1 AND family_member_id = $2)`, nodeID, memberID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	rows, err := q.Query(ctx, `
SELECT `+edgeCols+`,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($4::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w,
       CASE WHEN e.source_id = $2 THEN 'out' ELSE 'in' END AS dir
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active AND (e.source_id = $2 OR e.target_id = $2)
  AND (NOT $6::boolean OR m.inference_level <> 'inferred')
GROUP BY e.id, s.id, t.id
ORDER BY w DESC, e.last_seen DESC
LIMIT $5`, memberID, nodeID, p.Lambda, p.Now, p.Limit, p.AgentSafeOnly)
	if err != nil {
		return nil, fmt.Errorf("neighbors: %w", err)
	}
	defer rows.Close()
	var out []Neighbor
	for rows.Next() {
		var n Neighbor
		if err := rows.Scan(&n.ID, &n.FamilyMemberID, &n.SourceID, &n.TargetID, &n.Relation, &n.TotalOccurrences,
			&n.DistinctSessions, &n.FirstSeen, &n.LastSeen, &n.IsActive, &n.InferenceLevel, &n.Confidence,
			&n.SourceLabel, &n.SourceKey, &n.SourceName, &n.TargetLabel, &n.TargetKey, &n.TargetName,
			&n.DecayedWeight, &n.Direction); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Buckets accepted by the timeline queries. A fixed allowlist keeps the value
// out of SQL text.
var timelineBuckets = []string{"day", "week", "month"}

// ValidBucket reports whether b is an accepted timeline bucket.
func ValidBucket(b string) bool { return slices.Contains(timelineBuckets, b) }

// SeriesPoint is one bucket of a node's or edge's history.
type SeriesPoint struct {
	Start    time.Time `json:"start"`
	Sessions int       `json:"sessions"`
	Mentions int       `json:"mentions"`
}

// NodeTimeline buckets a node's mention log. ErrNotFound if it is not the child's.
func NodeTimeline(ctx context.Context, q DBTX, memberID, nodeID uuid.UUID, bucket string, since time.Time) ([]SeriesPoint, error) {
	return timeline(ctx, q, "kg_node_mentions_log", "node_id", "kg_nodes", memberID, nodeID, bucket, since)
}

// EdgeTimeline buckets an edge's mention log. ErrNotFound if it is not the child's.
func EdgeTimeline(ctx context.Context, q DBTX, memberID, edgeID uuid.UUID, bucket string, since time.Time) ([]SeriesPoint, error) {
	return timeline(ctx, q, "kg_edge_mentions_log", "edge_id", "kg_edges", memberID, edgeID, bucket, since)
}

// timeline's table and column names come from the two call sites above, never from users.
func timeline(ctx context.Context, q DBTX, logTable, idCol, entityTable string, memberID, id uuid.UUID, bucket string, since time.Time) ([]SeriesPoint, error) {
	if !ValidBucket(bucket) {
		return nil, fmt.Errorf("invalid bucket %q", bucket)
	}
	var exists bool
	if err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+entityTable+` WHERE id = $1 AND family_member_id = $2)`, id, memberID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	rows, err := q.Query(ctx, `
SELECT date_trunc($3, mentioned_at) AS bucket, COUNT(*)::int, SUM(count_in_call)::int
FROM `+logTable+`
WHERE family_member_id = $1 AND `+idCol+` = $2 AND mentioned_at >= $4::timestamptz
GROUP BY 1 ORDER BY 1`, memberID, id, bucket, sinceOrEpoch(since))
	if err != nil {
		return nil, fmt.Errorf("timeline: %w", err)
	}
	defer rows.Close()
	var out []SeriesPoint
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.Start, &p.Sessions, &p.Mentions); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// LabelSeries is the history of every node of one label (for example each
// emotion) in time buckets.
type LabelSeries struct {
	NodeID uuid.UUID     `json:"node_id"`
	Key    string        `json:"key"`
	Name   string        `json:"name"`
	Points []SeriesPoint `json:"points"`
}

// LabelTimeline buckets the mention log of all nodes with a label, so a
// dashboard can draw an emotion trend in one query. Series are ordered by their
// total session count, highest first, and limited to `limit` nodes.
func LabelTimeline(ctx context.Context, q DBTX, memberID uuid.UUID, label, bucket string, since time.Time, limit int) ([]LabelSeries, error) {
	if !ValidBucket(bucket) {
		return nil, fmt.Errorf("invalid bucket %q", bucket)
	}
	if !ValidLabel(label) {
		return nil, fmt.Errorf("unknown label %q", label)
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	rows, err := q.Query(ctx, `
WITH top AS (
    SELECT n.id, n.canonical_key, n.name, COUNT(*) AS sessions
    FROM kg_nodes n
    JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
    WHERE n.family_member_id = $1 AND n.label = $2 AND m.mentioned_at >= $4::timestamptz
    GROUP BY n.id
    ORDER BY sessions DESC, n.name
    LIMIT $5
)
SELECT t.id, t.canonical_key, t.name, date_trunc($3, m.mentioned_at) AS bucket, COUNT(*)::int, SUM(m.count_in_call)::int
FROM top t
JOIN kg_node_mentions_log m ON m.node_id = t.id AND m.family_member_id = $1 AND m.mentioned_at >= $4::timestamptz
GROUP BY t.id, t.canonical_key, t.name, t.sessions, 4
ORDER BY t.sessions DESC, t.name, 4`, memberID, label, bucket, sinceOrEpoch(since), limit)
	if err != nil {
		return nil, fmt.Errorf("label timeline: %w", err)
	}
	defer rows.Close()
	var out []LabelSeries
	for rows.Next() {
		var (
			id        uuid.UUID
			key, name string
			p         SeriesPoint
		)
		if err := rows.Scan(&id, &key, &name, &p.Start, &p.Sessions, &p.Mentions); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].NodeID != id {
			out = append(out, LabelSeries{NodeID: id, Key: key, Name: name})
		}
		out[len(out)-1].Points = append(out[len(out)-1].Points, p)
	}
	return out, rows.Err()
}

// Surge is an edge that came up much more often recently than its baseline.
type Surge struct {
	EdgeStat
	RecentSessions int     `json:"recent_sessions"`
	WeeklyBaseline float64 `json:"weekly_baseline"`
	Factor         float64 `json:"factor"`
}

// SurgeParams controls Surges.
type SurgeParams struct {
	Now time.Time
	// RecentDays is the recent window; BaselineDays the older window it is compared with.
	RecentDays   int
	BaselineDays int
	// MinSessions is the fewest recent sessions worth reporting.
	MinSessions int
	// Factor is how many times the weekly baseline the recent count must exceed.
	Factor float64
	Limit  int
	// AgentSafeOnly counts only stated and observed mentions.
	AgentSafeOnly bool
}

// Surges finds edges whose recent session count exceeds Factor times their
// weekly baseline, strongest first. An edge with no baseline counts as new.
func Surges(ctx context.Context, q DBTX, memberID uuid.UUID, p SurgeParams) ([]Surge, error) {
	if p.Now.IsZero() {
		p.Now = time.Now().UTC()
	}
	if p.RecentDays <= 0 {
		p.RecentDays = 7
	}
	if p.BaselineDays <= p.RecentDays {
		p.BaselineDays = p.RecentDays + 30
	}
	if p.MinSessions <= 0 {
		p.MinSessions = 2
	}
	if p.Factor <= 0 {
		p.Factor = 2
	}
	if p.Limit <= 0 || p.Limit > 100 {
		p.Limit = 20
	}
	recentFrom := p.Now.AddDate(0, 0, -p.RecentDays)
	baseFrom := p.Now.AddDate(0, 0, -p.BaselineDays)
	baselineWeeks := float64(p.BaselineDays-p.RecentDays) / 7.0

	rows, err := q.Query(ctx, `
SELECT `+edgeCols+`, 0::float8,
       COUNT(*) FILTER (WHERE m.mentioned_at >= $2)::int AS recent,
       (COUNT(*) FILTER (WHERE m.mentioned_at < $2 AND m.mentioned_at >= $3))::float8 / $4::float8 AS baseline
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active AND m.mentioned_at >= $3 AND m.mentioned_at <= $7
  AND (NOT $8::boolean OR m.inference_level <> 'inferred')
GROUP BY e.id, s.id, t.id
HAVING COUNT(*) FILTER (WHERE m.mentioned_at >= $2) >= $5
   AND COUNT(*) FILTER (WHERE m.mentioned_at >= $2)::float8
       > $6::float8 * ((COUNT(*) FILTER (WHERE m.mentioned_at < $2 AND m.mentioned_at >= $3))::float8 / $4::float8)
ORDER BY COUNT(*) FILTER (WHERE m.mentioned_at >= $2)::float8
         / GREATEST((COUNT(*) FILTER (WHERE m.mentioned_at < $2 AND m.mentioned_at >= $3))::float8 / $4::float8, 0.25) DESC
LIMIT $9`, memberID, recentFrom, baseFrom, baselineWeeks, p.MinSessions, p.Factor, p.Now, p.AgentSafeOnly, p.Limit)
	if err != nil {
		return nil, fmt.Errorf("surges: %w", err)
	}
	defer rows.Close()
	var out []Surge
	for rows.Next() {
		var s Surge
		if err := rows.Scan(&s.ID, &s.FamilyMemberID, &s.SourceID, &s.TargetID, &s.Relation, &s.TotalOccurrences,
			&s.DistinctSessions, &s.FirstSeen, &s.LastSeen, &s.IsActive, &s.InferenceLevel, &s.Confidence,
			&s.SourceLabel, &s.SourceKey, &s.SourceName, &s.TargetLabel, &s.TargetKey, &s.TargetName,
			&s.DecayedWeight, &s.RecentSessions, &s.WeeklyBaseline); err != nil {
			return nil, err
		}
		s.Factor = s.WeeklyBaseline
		if s.WeeklyBaseline < 0.25 {
			s.Factor = 0.25
		}
		s.Factor = float64(s.RecentSessions) / s.Factor
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetNode returns one of the child's nodes, or ErrNotFound.
func GetNode(ctx context.Context, q DBTX, memberID, nodeID uuid.UUID) (Node, error) {
	return scanNode(q.QueryRow(ctx, `SELECT `+nodeCols+` FROM kg_nodes n WHERE n.id = $1 AND n.family_member_id = $2`, nodeID, memberID))
}

// GetEdge returns one of the child's edges with its end nodes (DecayedWeight is
// not computed), or ErrNotFound.
func GetEdge(ctx context.Context, q DBTX, memberID, edgeID uuid.UUID) (EdgeStat, error) {
	var s EdgeStat
	err := q.QueryRow(ctx, `
SELECT `+edgeCols+`, 0::float8
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
WHERE e.id = $1 AND e.family_member_id = $2`, edgeID, memberID).Scan(
		&s.ID, &s.FamilyMemberID, &s.SourceID, &s.TargetID, &s.Relation, &s.TotalOccurrences,
		&s.DistinctSessions, &s.FirstSeen, &s.LastSeen, &s.IsActive, &s.InferenceLevel, &s.Confidence,
		&s.SourceLabel, &s.SourceKey, &s.SourceName, &s.TargetLabel, &s.TargetKey, &s.TargetName, &s.DecayedWeight)
	if errors.Is(err, pgx.ErrNoRows) {
		return EdgeStat{}, ErrNotFound
	}
	return s, err
}

// CountNodesByLabel returns how many nodes of each label the child has.
func CountNodesByLabel(ctx context.Context, q DBTX, memberID uuid.UUID) (map[string]int, error) {
	rows, err := q.Query(ctx, `SELECT label, count(*)::int FROM kg_nodes WHERE family_member_id = $1 GROUP BY label`, memberID)
	if err != nil {
		return nil, fmt.Errorf("count nodes: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var l string
		var n int
		if err := rows.Scan(&l, &n); err != nil {
			return nil, err
		}
		out[l] = n
	}
	return out, rows.Err()
}
