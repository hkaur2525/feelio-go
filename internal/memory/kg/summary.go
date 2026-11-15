package kg

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Queries behind the chart-based insights summary. Unlike read.go, these count
// sessions inside a time window, so a chart that says "last 90 days" never shows
// all-time numbers. Every window is half-open: [From, To).

// Window is a half-open time range [From, To).
type Window struct {
	From time.Time
	To   time.Time
}

// GroupCount is how often an emotion group came up in a window.
type GroupCount struct {
	Group string `json:"group"`
	// Sessions is the number of distinct calls in which any emotion of the group came up.
	Sessions int `json:"sessions"`
	// Mentions is the sum of in-call counts of those emotions.
	Mentions int `json:"mentions"`
}

// EmotionGroupCounts counts, per emotion group, the distinct calls in the window
// in which one of the group's emotions came up. Two feelings of the same group in
// one call count as one session.
func EmotionGroupCounts(ctx context.Context, q DBTX, memberID uuid.UUID, w Window) ([]GroupCount, error) {
	keys, groups := EmotionGroupKeys()
	rows, err := q.Query(ctx, `
SELECT g.grp, COUNT(DISTINCT m.call_id)::int, COALESCE(SUM(m.count_in_call), 0)::int
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
JOIN unnest($4::text[], $5::text[]) AS g(key, grp) ON g.key = n.canonical_key
WHERE n.family_member_id = $1 AND n.label = 'EMOTION'
  AND m.mentioned_at >= $2::timestamptz AND m.mentioned_at < $3::timestamptz
GROUP BY g.grp
ORDER BY g.grp`, memberID, w.From, w.To, keys, groups)
	if err != nil {
		return nil, fmt.Errorf("emotion group counts: %w", err)
	}
	defer rows.Close()
	out := []GroupCount{}
	for rows.Next() {
		var c GroupCount
		if err := rows.Scan(&c.Group, &c.Sessions, &c.Mentions); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GroupWeekCount is one emotion group in one week.
type GroupWeekCount struct {
	WeekStart time.Time `json:"week_start"`
	Group     string    `json:"group"`
	Sessions  int       `json:"sessions"`
}

// EmotionGroupWeekly buckets EmotionGroupCounts by week. Weeks with no data are
// not returned.
func EmotionGroupWeekly(ctx context.Context, q DBTX, memberID uuid.UUID, w Window) ([]GroupWeekCount, error) {
	keys, groups := EmotionGroupKeys()
	rows, err := q.Query(ctx, `
SELECT date_trunc('week', m.mentioned_at) AS wk, g.grp, COUNT(DISTINCT m.call_id)::int
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
JOIN unnest($4::text[], $5::text[]) AS g(key, grp) ON g.key = n.canonical_key
WHERE n.family_member_id = $1 AND n.label = 'EMOTION'
  AND m.mentioned_at >= $2::timestamptz AND m.mentioned_at < $3::timestamptz
GROUP BY 1, 2
ORDER BY 1, 2`, memberID, w.From, w.To, keys, groups)
	if err != nil {
		return nil, fmt.Errorf("emotion group weekly: %w", err)
	}
	defer rows.Close()
	out := []GroupWeekCount{}
	for rows.Next() {
		var c GroupWeekCount
		if err := rows.Scan(&c.WeekStart, &c.Group, &c.Sessions); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// WeekCount is a number of completed calls in one week.
type WeekCount struct {
	WeekStart time.Time `json:"week_start"`
	Count     int       `json:"count"`
}

// CompletedCallsWeekly counts the child's completed calls per week.
func CompletedCallsWeekly(ctx context.Context, q DBTX, memberID uuid.UUID, w Window) ([]WeekCount, error) {
	rows, err := q.Query(ctx, `
SELECT date_trunc('week', started_at) AS wk, COUNT(*)::int
FROM calls
WHERE family_member_id = $1 AND status = 'completed' AND started_at >= $2::timestamptz AND started_at < $3::timestamptz
GROUP BY 1
ORDER BY 1`, memberID, w.From, w.To)
	if err != nil {
		return nil, fmt.Errorf("calls weekly: %w", err)
	}
	defer rows.Close()
	out := []WeekCount{}
	for rows.Next() {
		var c WeekCount
		if err := rows.Scan(&c.WeekStart, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CallCounts is how many completed calls a window has and how many of them have
// a completed analysis.
type CallCounts struct {
	Completed int
	Analyzed  int
}

// CountCalls counts the child's completed calls in the window.
func CountCalls(ctx context.Context, q DBTX, memberID uuid.UUID, w Window) (CallCounts, error) {
	var c CallCounts
	err := q.QueryRow(ctx, `
SELECT count(*)::int,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM extraction_runs r WHERE r.call_id = c.id AND r.status = 'completed'))::int
FROM calls c
WHERE c.family_member_id = $1 AND c.status = 'completed' AND c.started_at >= $2::timestamptz AND c.started_at < $3::timestamptz`,
		memberID, w.From, w.To).Scan(&c.Completed, &c.Analyzed)
	if err != nil {
		return CallCounts{}, fmt.Errorf("count calls: %w", err)
	}
	return c, nil
}

// WindowNodeStat is a node with its session count inside a window and a
// recency-weighted score measured at the window's end.
type WindowNodeStat struct {
	Node
	WindowSessions int     `json:"window_sessions"`
	DecayedWeight  float64 `json:"decayed_weight"`
}

func clampWindowLimit(limit int) int {
	if limit <= 0 || limit > 200 {
		return 50
	}
	return limit
}

// WindowNodes ranks the child's nodes of the given labels by recency-weighted
// sessions inside the window. Empty labels means all labels.
func WindowNodes(ctx context.Context, q DBTX, memberID uuid.UUID, labels []string, w Window, limit int) ([]WindowNodeStat, error) {
	if labels == nil {
		labels = []string{}
	}
	rows, err := q.Query(ctx, `
SELECT `+nodeCols+`,
       COUNT(*)::int AS ws,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($5::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w
FROM kg_nodes n
JOIN kg_node_mentions_log m ON m.node_id = n.id AND m.family_member_id = n.family_member_id
WHERE n.family_member_id = $1
  AND (cardinality($2::text[]) = 0 OR n.label = ANY($2::text[]))
  AND m.mentioned_at >= $4::timestamptz AND m.mentioned_at < $5::timestamptz
GROUP BY n.id
ORDER BY w DESC, n.last_seen DESC
LIMIT $6`, memberID, labels, DefaultLambda, w.From, w.To, clampWindowLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("window nodes: %w", err)
	}
	defer rows.Close()
	out := []WindowNodeStat{}
	for rows.Next() {
		var s WindowNodeStat
		if err := rows.Scan(&s.ID, &s.FamilyMemberID, &s.Label, &s.Key, &s.Name, &s.Description,
			&s.TotalMentions, &s.DistinctSessions, &s.FirstSeen, &s.LastSeen, &s.WindowSessions, &s.DecayedWeight); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// WindowEdgeStat is an active edge with both end nodes, its session count inside
// a window and a recency-weighted score measured at the window's end.
type WindowEdgeStat struct {
	EdgeStat
	WindowSessions int `json:"window_sessions"`
}

// WindowEdges ranks the child's active edges of the given relations by
// recency-weighted sessions inside the window. Empty relations means all.
func WindowEdges(ctx context.Context, q DBTX, memberID uuid.UUID, relations []string, w Window, limit int) ([]WindowEdgeStat, error) {
	if relations == nil {
		relations = []string{}
	}
	rows, err := q.Query(ctx, `
SELECT `+edgeCols+`,
       SUM(exp(-$3::float8 * GREATEST(EXTRACT(EPOCH FROM ($5::timestamptz - m.mentioned_at)) / 86400.0, 0)))::float8 AS w,
       COUNT(*)::int AS ws
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
WHERE e.family_member_id = $1 AND e.is_active
  AND (cardinality($2::text[]) = 0 OR e.relation = ANY($2::text[]))
  AND m.mentioned_at >= $4::timestamptz AND m.mentioned_at < $5::timestamptz
GROUP BY e.id, s.id, t.id
ORDER BY w DESC, e.last_seen DESC
LIMIT $6`, memberID, relations, DefaultLambda, w.From, w.To, clampWindowLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("window edges: %w", err)
	}
	defer rows.Close()
	out := []WindowEdgeStat{}
	for rows.Next() {
		var s WindowEdgeStat
		if err := rows.Scan(&s.ID, &s.FamilyMemberID, &s.SourceID, &s.TargetID, &s.Relation, &s.TotalOccurrences,
			&s.DistinctSessions, &s.FirstSeen, &s.LastSeen, &s.IsActive, &s.InferenceLevel, &s.Confidence,
			&s.SourceLabel, &s.SourceKey, &s.SourceName, &s.TargetLabel, &s.TargetKey, &s.TargetName,
			&s.DecayedWeight, &s.WindowSessions); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// PersonGroupCount is how often a person was felt about, per emotion group.
type PersonGroupCount struct {
	PersonID uuid.UUID
	Key      string
	Name     string
	Group    string
	// Sessions is the number of distinct calls with a FEELS_ABOUT edge from an
	// emotion of the group to the person.
	Sessions int
	LastAt   time.Time
}

// PersonEmotionGroups counts, per person and emotion group, the distinct calls
// in the window in which the child felt that kind of emotion about the person.
func PersonEmotionGroups(ctx context.Context, q DBTX, memberID uuid.UUID, w Window) ([]PersonGroupCount, error) {
	keys, groups := EmotionGroupKeys()
	rows, err := q.Query(ctx, `
SELECT t.id, t.canonical_key, t.name, g.grp, COUNT(DISTINCT m.call_id)::int, MAX(m.mentioned_at)
FROM kg_edges e
JOIN kg_nodes s ON s.id = e.source_id AND s.family_member_id = e.family_member_id AND s.label = 'EMOTION'
JOIN kg_nodes t ON t.id = e.target_id AND t.family_member_id = e.family_member_id AND t.label = 'PERSON'
JOIN kg_edge_mentions_log m ON m.edge_id = e.id AND m.family_member_id = e.family_member_id
JOIN unnest($4::text[], $5::text[]) AS g(key, grp) ON g.key = s.canonical_key
WHERE e.family_member_id = $1 AND e.is_active AND e.relation = 'FEELS_ABOUT'
  AND m.mentioned_at >= $2::timestamptz AND m.mentioned_at < $3::timestamptz
GROUP BY t.id, t.canonical_key, t.name, g.grp
ORDER BY t.name, g.grp`, memberID, w.From, w.To, keys, groups)
	if err != nil {
		return nil, fmt.Errorf("person emotion groups: %w", err)
	}
	defer rows.Close()
	out := []PersonGroupCount{}
	for rows.Next() {
		var c PersonGroupCount
		if err := rows.Scan(&c.PersonID, &c.Key, &c.Name, &c.Group, &c.Sessions, &c.LastAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
