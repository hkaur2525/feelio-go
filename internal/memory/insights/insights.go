// Package insights turns a child's knowledge graph into the views behind the
// parent dashboard: overview, network, trends, people, coping, themes, surges,
// and an "explain this" trail from an edge back to what was said.
//
// Every method takes the family member id and reads only that child's rows. The
// HTTP layer is responsible for checking that the signed-in parent owns the child.
// Results describe what came up in conversations; they are observations, never
// diagnoses, and inferred items are marked as such.
package insights

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/jobs"
	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// ErrNotFound is returned for a missing node, edge or call of the child.
var ErrNotFound = errors.New("insights: not found")

// Service reads the graph for dashboards.
type Service struct {
	pool  *pgxpool.Pool
	queue *jobs.Queue
	now   func() time.Time
}

// New creates a Service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, queue: jobs.NewQueue(pool), now: time.Now}
}

// Item is a node with its counts, for lists and charts.
type Item struct {
	ID        uuid.UUID `json:"id"`
	Label     string    `json:"label"`
	Key       string    `json:"key"`
	Name      string    `json:"name"`
	Sessions  int       `json:"sessions"`
	Mentions  int       `json:"mentions"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	// Weight favours recent and repeated sessions (see kg.NodeStat).
	Weight float64 `json:"weight"`
	// New is true for something first seen within the last two weeks.
	New bool `json:"new"`
}

func itemOf(n kg.NodeStat, now time.Time) Item {
	return Item{
		ID: n.ID, Label: n.Label, Key: n.Key, Name: displayName(n.Node), Sessions: n.DistinctSessions, Mentions: n.TotalMentions,
		FirstSeen: n.FirstSeen, LastSeen: n.LastSeen, Weight: n.DecayedWeight, New: now.Sub(n.FirstSeen) < 14*24*time.Hour,
	}
}

func displayName(n kg.Node) string {
	if kg.TaxonomyFor(n.Label) != nil {
		return kg.DisplayName(n.Key)
	}
	return n.Name
}

// Link is an edge, for lists and the network view.
type Link struct {
	ID         uuid.UUID `json:"id"`
	SourceID   uuid.UUID `json:"source_id"`
	TargetID   uuid.UUID `json:"target_id"`
	Source     string    `json:"source"`
	SourceKind string    `json:"source_label"`
	Target     string    `json:"target"`
	TargetKind string    `json:"target_label"`
	Relation   string    `json:"relation"`
	Sessions   int       `json:"sessions"`
	Mentions   int       `json:"mentions"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	Weight     float64   `json:"weight"`
	// Inference is "stated", "observed" or "inferred": how directly the child said it.
	Inference  string   `json:"inference"`
	Confidence *float64 `json:"confidence,omitempty"`
}

func linkOf(e kg.EdgeStat) Link {
	return Link{
		ID: e.ID, SourceID: e.SourceID, TargetID: e.TargetID, Source: shown(e.SourceLabel, e.SourceKey, e.SourceName),
		SourceKind: e.SourceLabel, Target: shown(e.TargetLabel, e.TargetKey, e.TargetName), TargetKind: e.TargetLabel,
		Relation: e.Relation, Sessions: e.DistinctSessions, Mentions: e.TotalOccurrences, FirstSeen: e.FirstSeen, LastSeen: e.LastSeen,
		Weight: e.DecayedWeight, Inference: e.InferenceLevel, Confidence: e.Confidence,
	}
}

func shown(label, key, name string) string {
	if kg.TaxonomyFor(label) != nil {
		return kg.DisplayName(key)
	}
	return name
}

// SurgeItem is a link that came up much more often recently.
type SurgeItem struct {
	Link
	RecentSessions int     `json:"recent_sessions"`
	WeeklyBaseline float64 `json:"weekly_baseline"`
	Factor         float64 `json:"factor"`
}

// Overview is the dashboard's landing view for one child.
type Overview struct {
	MemberID         uuid.UUID      `json:"member_id"`
	Sessions         int            `json:"sessions"`
	AnalyzedSessions int            `json:"analyzed_sessions"`
	PendingSessions  int            `json:"pending_sessions"`
	LastSessionAt    *time.Time     `json:"last_session_at"`
	NodeCounts       map[string]int `json:"node_counts"`
	Emotions         []Item         `json:"emotions"`
	People           []Item         `json:"people"`
	Themes           []Item         `json:"themes"`
	Coping           []Item         `json:"coping"`
	Needs            []Item         `json:"needs"`
	Surges           []SurgeItem    `json:"surges"`
}

// Window is how far back "recent" looks in the overview.
const Window = 90 * 24 * time.Hour

func (s *Service) items(ctx context.Context, memberID uuid.UUID, now time.Time, limit int, labels ...string) ([]Item, error) {
	top, err := kg.TopNodes(ctx, s.pool, memberID, kg.RankParams{Labels: labels, Now: now, Since: now.Add(-Window), Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(top))
	for _, n := range top {
		out = append(out, itemOf(n, now))
	}
	return out, nil
}

// Overview summarises a child's graph.
func (s *Service) Overview(ctx context.Context, memberID uuid.UUID) (Overview, error) {
	now := s.now().UTC()
	o := Overview{MemberID: memberID}

	if err := s.pool.QueryRow(ctx, `
SELECT count(*)::int,
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM extraction_runs r WHERE r.call_id = c.id AND r.status = 'completed'))::int,
       -- Pending means work is actually queued or running. Calls that were skipped
       -- (nothing to extract) or whose job gave up are not pending: counting them
       -- would keep the dashboard polling forever.
       count(*) FILTER (WHERE EXISTS (SELECT 1 FROM kg_jobs j WHERE j.call_id = c.id
                                      AND j.job_type = 'extract_call' AND j.status IN ('queued', 'running')))::int,
       max(c.started_at)
FROM calls c WHERE c.family_member_id = $1 AND c.status = 'completed'`, memberID).
		Scan(&o.Sessions, &o.AnalyzedSessions, &o.PendingSessions, &o.LastSessionAt); err != nil {
		return o, fmt.Errorf("count sessions: %w", err)
	}

	var err error
	if o.NodeCounts, err = kg.CountNodesByLabel(ctx, s.pool, memberID); err != nil {
		return o, err
	}
	for _, f := range []struct {
		dst    *[]Item
		limit  int
		labels []string
	}{
		{&o.Emotions, 8, []string{kg.LabelEmotion}},
		{&o.People, 8, []string{kg.LabelPerson}},
		{&o.Themes, 8, []string{kg.LabelTheme, kg.LabelSituation, kg.LabelTrigger}},
		{&o.Coping, 6, []string{kg.LabelCoping}},
		{&o.Needs, 6, []string{kg.LabelNeed}},
	} {
		if *f.dst, err = s.items(ctx, memberID, now, f.limit, f.labels...); err != nil {
			return o, err
		}
	}
	surges, err := kg.Surges(ctx, s.pool, memberID, kg.SurgeParams{Now: now, Limit: 5})
	if err != nil {
		return o, err
	}
	o.Surges = make([]SurgeItem, 0, len(surges))
	for _, sg := range surges {
		o.Surges = append(o.Surges, SurgeItem{Link: linkOf(sg.EdgeStat), RecentSessions: sg.RecentSessions, WeeklyBaseline: sg.WeeklyBaseline, Factor: sg.Factor})
	}
	return o, nil
}

// Network is a snapshot of the graph for a force-directed or list view.
type Network struct {
	Nodes []Item `json:"nodes"`
	Links []Link `json:"links"`
}

// Network returns the strongest nodes and the edges between them.
func (s *Service) Network(ctx context.Context, memberID uuid.UUID, nodeLimit, edgeLimit int) (Network, error) {
	now := s.now().UTC()
	nodes, err := kg.TopNodes(ctx, s.pool, memberID, kg.RankParams{Now: now, Limit: clampInt(nodeLimit, 1, 200, 60)})
	if err != nil {
		return Network{}, err
	}
	edges, err := kg.TopEdges(ctx, s.pool, memberID, kg.RankParams{Now: now, Limit: clampInt(edgeLimit, 1, 400, 120)})
	if err != nil {
		return Network{}, err
	}
	n := Network{Nodes: make([]Item, 0, len(nodes)), Links: make([]Link, 0, len(edges))}
	have := map[uuid.UUID]bool{}
	for _, nd := range nodes {
		have[nd.ID] = true
		n.Nodes = append(n.Nodes, itemOf(nd, now))
	}
	for _, e := range edges {
		if have[e.SourceID] && have[e.TargetID] { // only edges whose ends are both shown
			n.Links = append(n.Links, linkOf(e))
		}
	}
	return n, nil
}

// Trend is the history of the nodes of one label over time.
type Trend struct {
	Label  string           `json:"label"`
	Bucket string           `json:"bucket"`
	Series []kg.LabelSeries `json:"series"`
}

// Trend buckets the mention history of every node with a label (for example the
// emotions) over the last `days` days.
func (s *Service) Trend(ctx context.Context, memberID uuid.UUID, label, bucket string, days, limit int) (Trend, error) {
	if label == "" {
		label = kg.LabelEmotion
	}
	if bucket == "" {
		bucket = "week"
	}
	days = clampInt(days, 7, 730, 90)
	series, err := kg.LabelTimeline(ctx, s.pool, memberID, label, bucket, s.now().UTC().AddDate(0, 0, -days), limit)
	if err != nil {
		return Trend{}, err
	}
	if series == nil {
		series = []kg.LabelSeries{}
	}
	return Trend{Label: label, Bucket: bucket, Series: series}, nil
}

// NodeHistory is one node's history with the links around it.
type NodeHistory struct {
	Node     Item             `json:"node"`
	Timeline []kg.SeriesPoint `json:"timeline"`
	Links    []Link           `json:"links"`
}

// Node returns a node's timeline and strongest links.
func (s *Service) Node(ctx context.Context, memberID, nodeID uuid.UUID, bucket string, days int) (NodeHistory, error) {
	n, err := kg.GetNode(ctx, s.pool, memberID, nodeID)
	if err != nil {
		return NodeHistory{}, mapNotFound(err)
	}
	if bucket == "" {
		bucket = "week"
	}
	now := s.now().UTC()
	pts, err := kg.NodeTimeline(ctx, s.pool, memberID, nodeID, bucket, now.AddDate(0, 0, -clampInt(days, 7, 730, 180)))
	if err != nil {
		return NodeHistory{}, mapNotFound(err)
	}
	nb, err := kg.Neighbors(ctx, s.pool, memberID, nodeID, kg.RankParams{Now: now, Limit: 20})
	if err != nil {
		return NodeHistory{}, mapNotFound(err)
	}
	h := NodeHistory{Node: itemOf(kg.NodeStat{Node: n}, now), Timeline: pts, Links: make([]Link, 0, len(nb))}
	if h.Timeline == nil {
		h.Timeline = []kg.SeriesPoint{}
	}
	for _, x := range nb {
		h.Links = append(h.Links, linkOf(x.EdgeStat))
	}
	return h, nil
}

// People lists the people who come up, with how they are connected to the child.
type PersonView struct {
	Item
	Links []Link `json:"links"`
}

// People returns the child's people with their strongest links.
func (s *Service) People(ctx context.Context, memberID uuid.UUID, limit int) ([]PersonView, error) {
	now := s.now().UTC()
	people, err := kg.TopNodes(ctx, s.pool, memberID, kg.RankParams{Labels: []string{kg.LabelPerson}, Now: now, Limit: clampInt(limit, 1, 50, 20)})
	if err != nil {
		return nil, err
	}
	out := make([]PersonView, 0, len(people))
	for _, p := range people {
		nb, err := kg.Neighbors(ctx, s.pool, memberID, p.ID, kg.RankParams{Now: now, Limit: 6})
		if err != nil {
			return nil, err
		}
		v := PersonView{Item: itemOf(p, now), Links: make([]Link, 0, len(nb))}
		for _, x := range nb {
			v.Links = append(v.Links, linkOf(x.EdgeStat))
		}
		out = append(out, v)
	}
	return out, nil
}

// CopingView shows what the child does about hard feelings and what it has been linked to.
type CopingView struct {
	Strategies []Item `json:"strategies"`
	// Helps are links "strategy helps with feeling or situation".
	Helps []Link `json:"helps"`
}

// Coping returns coping strategies and what they were said to help with.
func (s *Service) Coping(ctx context.Context, memberID uuid.UUID) (CopingView, error) {
	now := s.now().UTC()
	strategies, err := s.items(ctx, memberID, now, 15, kg.LabelCoping)
	if err != nil {
		return CopingView{}, err
	}
	edges, err := kg.TopEdges(ctx, s.pool, memberID, kg.RankParams{Relations: []string{kg.RelHelpsWith}, Now: now, Limit: 30})
	if err != nil {
		return CopingView{}, err
	}
	v := CopingView{Strategies: strategies, Helps: make([]Link, 0, len(edges))}
	for _, e := range edges {
		v.Helps = append(v.Helps, linkOf(e))
	}
	return v, nil
}

// ThemesView separates what is new from what keeps coming back.
type ThemesView struct {
	New       []Item `json:"new"`
	Recurring []Item `json:"recurring"`
}

// Themes returns themes, situations and triggers, split into new and recurring.
func (s *Service) Themes(ctx context.Context, memberID uuid.UUID) (ThemesView, error) {
	now := s.now().UTC()
	all, err := s.items(ctx, memberID, now, 40, kg.LabelTheme, kg.LabelSituation, kg.LabelTrigger)
	if err != nil {
		return ThemesView{}, err
	}
	v := ThemesView{New: []Item{}, Recurring: []Item{}}
	for _, it := range all {
		switch {
		case it.Sessions >= 2:
			v.Recurring = append(v.Recurring, it)
		case it.New:
			v.New = append(v.New, it)
		}
	}
	return v, nil
}

// Surges lists links that came up much more often in the last week than before.
func (s *Service) Surges(ctx context.Context, memberID uuid.UUID, recentDays int) ([]SurgeItem, error) {
	sg, err := kg.Surges(ctx, s.pool, memberID, kg.SurgeParams{Now: s.now().UTC(), RecentDays: clampInt(recentDays, 3, 30, 7), Limit: 20})
	if err != nil {
		return nil, err
	}
	out := make([]SurgeItem, 0, len(sg))
	for _, x := range sg {
		out = append(out, SurgeItem{Link: linkOf(x.EdgeStat), RecentSessions: x.RecentSessions, WeeklyBaseline: x.WeeklyBaseline, Factor: x.Factor})
	}
	return out, nil
}

// Occurrence is one session in which an edge came up, with what supports it.
type Occurrence struct {
	CallID     uuid.UUID  `json:"call_id"`
	At         time.Time  `json:"at"`
	Inference  string     `json:"inference"`
	Confidence *float64   `json:"confidence,omitempty"`
	Snippet    string     `json:"snippet,omitempty"`
	Claims     []ClaimRef `json:"claims"`
}

// ClaimRef is a claim behind an occurrence, with its short quotes.
type ClaimRef struct {
	Key       string   `json:"key"`
	Text      string   `json:"text"`
	Inference string   `json:"inference"`
	Quotes    []string `json:"quotes"`
}

// Explanation answers "why does the graph say this?" for one edge.
type Explanation struct {
	Link        Link         `json:"link"`
	Occurrences []Occurrence `json:"occurrences"`
}

// ExplainEdge lists the sessions behind an edge, newest first, with the claims
// and quotes that justified it.
func (s *Service) ExplainEdge(ctx context.Context, memberID, edgeID uuid.UUID) (Explanation, error) {
	e, err := kg.GetEdge(ctx, s.pool, memberID, edgeID)
	if err != nil {
		return Explanation{}, mapNotFound(err)
	}
	rows, err := s.pool.Query(ctx, `
SELECT m.call_id, m.extraction_run_id, m.mentioned_at, m.inference_level, m.confidence::float8, m.evidence_snippet, m.claim_keys
FROM kg_edge_mentions_log m
WHERE m.edge_id = $1 AND m.family_member_id = $2
ORDER BY m.mentioned_at DESC LIMIT 20`, edgeID, memberID)
	if err != nil {
		return Explanation{}, fmt.Errorf("edge mentions: %w", err)
	}
	type row struct {
		o    Occurrence
		run  uuid.UUID
		keys []string
	}
	var found []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.o.CallID, &r.run, &r.o.At, &r.o.Inference, &r.o.Confidence, &r.o.Snippet, &r.keys); err != nil {
			rows.Close()
			return Explanation{}, err
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Explanation{}, err
	}

	out := Explanation{Link: linkOf(e), Occurrences: make([]Occurrence, 0, len(found))}
	for _, r := range found {
		r.o.Claims = []ClaimRef{}
		if len(r.keys) > 0 {
			cr, err := s.pool.Query(ctx, `
SELECT claim_key, claim_text, inference_level, evidence
FROM kg_claims WHERE extraction_run_id = $1 AND family_member_id = $2 AND claim_key = ANY($3::text[])
ORDER BY priority_rank`, r.run, memberID, r.keys)
			if err != nil {
				return Explanation{}, fmt.Errorf("claims: %w", err)
			}
			for cr.Next() {
				var c ClaimRef
				var ev []byte
				if err := cr.Scan(&c.Key, &c.Text, &c.Inference, &ev); err != nil {
					cr.Close()
					return Explanation{}, err
				}
				c.Quotes = quotesOf(ev)
				r.o.Claims = append(r.o.Claims, c)
			}
			cr.Close()
			if err := cr.Err(); err != nil {
				return Explanation{}, err
			}
		}
		out.Occurrences = append(out.Occurrences, r.o)
	}
	return out, nil
}

// RequeueCall asks for a call to be analysed again, after checking the call
// belongs to the child. It reports whether a job was added.
func (s *Service) RequeueCall(ctx context.Context, memberID, callID uuid.UUID) (bool, error) {
	var ok bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM calls WHERE id = $1 AND family_member_id = $2)`, callID, memberID).Scan(&ok); err != nil {
		return false, err
	}
	if !ok {
		return false, ErrNotFound
	}
	return s.queue.EnqueueExtractCall(ctx, callID)
}

func mapNotFound(err error) error {
	if errors.Is(err, kg.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

func clampInt(v, lo, hi, def int) int {
	if v == 0 {
		return def
	}
	return min(max(v, lo), hi)
}
