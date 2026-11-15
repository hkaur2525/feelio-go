package kg

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
	"github.com/hkaur2525/feelio/internal/testdb"
)

var day0 = time.Date(2026, 3, 1, 15, 0, 0, 0, time.UTC)

// session writes one call's worth of data the way the ingest service does:
// clear the call, write nodes/edges/mentions, recompute counters, prune orphans.
type sessionNode struct {
	label, key, name string
	count            int
}
type sessionEdge struct {
	src, tgt int // indexes into the nodes slice
	relation string
	level    string
	count    int
}

func writeSession(t *testing.T, pool *pgxpool.Pool, m kgtest.Member, callID uuid.UUID, at time.Time, nodes []sessionNode, edges []sessionEdge) {
	t.Helper()
	ctx := context.Background()
	runID := kgtest.NewRun(t, pool, m, callID)
	err := InTx(ctx, pool, func(tx pgx.Tx) error {
		oldNodes, oldEdges, err := ClearCall(ctx, tx, m.ID, callID)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(nodes))
		for i, n := range nodes {
			if ids[i], err = UpsertNode(ctx, tx, NodeUpsert{FamilyMemberID: m.ID, Label: n.label, Key: n.key, Name: n.name, SeenAt: at}); err != nil {
				return err
			}
			if err = AddNodeMention(ctx, tx, NodeMention{FamilyMemberID: m.ID, NodeID: ids[i], CallID: callID, RunID: runID, MentionedAt: at, Count: n.count}); err != nil {
				return err
			}
		}
		edgeIDs := make([]uuid.UUID, len(edges))
		for i, e := range edges {
			if edgeIDs[i], err = UpsertEdge(ctx, tx, EdgeUpsert{FamilyMemberID: m.ID, SourceID: ids[e.src], TargetID: ids[e.tgt], Relation: e.relation, InferenceLevel: e.level, Confidence: 0.8, SeenAt: at}); err != nil {
				return err
			}
			if err = AddEdgeMention(ctx, tx, EdgeMention{FamilyMemberID: m.ID, EdgeID: edgeIDs[i], CallID: callID, RunID: runID, MentionedAt: at, Count: e.count, Evidence: "quote", ClaimKeys: []string{"c1"}, InferenceLevel: e.level, Confidence: 0.8}); err != nil {
				return err
			}
		}
		allNodes := append(oldNodes, ids...)
		allEdges := append(oldEdges, edgeIDs...)
		if err = RecomputeNodes(ctx, tx, m.ID, allNodes); err != nil {
			return err
		}
		if err = RecomputeEdges(ctx, tx, m.ID, allEdges); err != nil {
			return err
		}
		return PruneOrphans(ctx, tx, m.ID, allNodes, allEdges)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func nodeByKey(t *testing.T, pool *pgxpool.Pool, m kgtest.Member, label, key string) Node {
	t.Helper()
	n, err := FindNodeByKey(context.Background(), pool, m.ID, label, key)
	if err != nil {
		t.Fatalf("node %s/%s: %v", label, key, err)
	}
	return n
}

var (
	sam   = sessionNode{LabelPerson, "sam", "Sam", 3}
	self  = sessionNode{LabelSelf, SelfKey, "Alex", 1}
	sad   = sessionNode{LabelEmotion, "sad", "sad", 1}
	lunch = sessionNode{LabelSituation, "eating_alone_at_lunch", "eating alone at lunch", 2}
)

func TestCountsAcrossSessionsArePerSession(t *testing.T) {
	pool := testdb.NewKG(t)
	m := kgtest.NewMember(t, pool, "Alex")
	c1 := kgtest.NewCall(t, pool, m, day0, "[]")
	c2 := kgtest.NewCall(t, pool, m, day0.AddDate(0, 0, 7), "[]")

	nodes := []sessionNode{self, sam, sad}
	edges := []sessionEdge{{0, 2, RelExperiences, InferObserved, 1}}
	writeSession(t, pool, m, c1, day0, nodes, edges)
	writeSession(t, pool, m, c2, day0.AddDate(0, 0, 7), nodes, []sessionEdge{{0, 2, RelExperiences, InferStated, 2}})

	n := nodeByKey(t, pool, m, LabelPerson, "sam")
	if n.TotalMentions != 6 || n.DistinctSessions != 2 {
		t.Errorf("Sam: mentions=%d sessions=%d, want 6 and 2 (3 mentions per session)", n.TotalMentions, n.DistinctSessions)
	}
	if !n.FirstSeen.Equal(day0) || !n.LastSeen.Equal(day0.AddDate(0, 0, 7)) {
		t.Errorf("Sam: first=%v last=%v", n.FirstSeen, n.LastSeen)
	}

	top, err := TopEdges(context.Background(), pool, m.ID, RankParams{Now: day0.AddDate(0, 0, 7)})
	if err != nil || len(top) != 1 {
		t.Fatalf("TopEdges: %v %v", top, err)
	}
	e := top[0]
	if e.DistinctSessions != 2 || e.TotalOccurrences != 3 || e.InferenceLevel != InferStated {
		t.Errorf("edge: %+v (want 2 sessions, 3 occurrences, strongest level stated)", e.Edge)
	}
	// Two sessions: one today (weight 1) and one a week ago (exp(-0.03*7)).
	want := 1 + math.Exp(-DefaultLambda*7)
	if math.Abs(e.DecayedWeight-want) > 1e-6 {
		t.Errorf("decayed weight = %v, want %v", e.DecayedWeight, want)
	}
}

func TestReprocessingIsIdempotentAndPrunes(t *testing.T) {
	pool := testdb.NewKG(t)
	m := kgtest.NewMember(t, pool, "Alex")
	c1 := kgtest.NewCall(t, pool, m, day0, "[]")
	nodes := []sessionNode{self, sam, lunch}
	edges := []sessionEdge{{0, 2, RelWorriesAbout, InferStated, 1}, {2, 1, RelInvolves, InferObserved, 1}}
	writeSession(t, pool, m, c1, day0, nodes, edges)
	before := nodeByKey(t, pool, m, LabelPerson, "sam")

	writeSession(t, pool, m, c1, day0, nodes, edges) // same extraction again
	after := nodeByKey(t, pool, m, LabelPerson, "sam")
	if before.TotalMentions != after.TotalMentions || before.DistinctSessions != after.DistinctSessions {
		t.Errorf("re-run changed counters: %+v -> %+v", before, after)
	}

	// A better extraction no longer finds Sam: his node and the edge to him must go.
	writeSession(t, pool, m, c1, day0, []sessionNode{self, lunch}, []sessionEdge{{0, 1, RelWorriesAbout, InferStated, 1}})
	if _, err := FindNodeByKey(context.Background(), pool, m.ID, LabelPerson, "sam"); err != ErrNotFound {
		t.Errorf("orphan node should be pruned, got %v", err)
	}
	edgesLeft, _ := TopEdges(context.Background(), pool, m.ID, RankParams{Now: day0})
	if len(edgesLeft) != 1 || edgesLeft[0].Relation != RelWorriesAbout {
		t.Errorf("edges after re-extraction: %+v", edgesLeft)
	}
}

func TestTenantIsolation(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	a := kgtest.NewMember(t, pool, "Alex")
	b := kgtest.NewMemberFor(t, pool, a.OwnerID, "Bea") // same parent, other child
	ca := kgtest.NewCall(t, pool, a, day0, "[]")
	cb := kgtest.NewCall(t, pool, b, day0, "[]")
	writeSession(t, pool, a, ca, day0, []sessionNode{self, sam}, []sessionEdge{{0, 1, RelSupportedBy, InferStated, 1}})
	writeSession(t, pool, b, cb, day0, []sessionNode{self, {LabelPerson, "sam", "Sam", 1}}, nil)

	na, nb := nodeByKey(t, pool, a, LabelPerson, "sam"), nodeByKey(t, pool, b, LabelPerson, "sam")
	if na.ID == nb.ID {
		t.Fatal("two children must not share a node")
	}
	if na.TotalMentions != 3 || nb.TotalMentions != 1 {
		t.Errorf("counts leaked across children: a=%d b=%d", na.TotalMentions, nb.TotalMentions)
	}
	if edges, _ := TopEdges(ctx, pool, b.ID, RankParams{Now: day0}); len(edges) != 0 {
		t.Errorf("child B sees child A's edges: %+v", edges)
	}
	if _, err := NodeTimeline(ctx, pool, b.ID, na.ID, "day", time.Time{}); err != ErrNotFound {
		t.Errorf("timeline for another child's node = %v, want ErrNotFound", err)
	}
	if _, err := Neighbors(ctx, pool, b.ID, na.ID, RankParams{}); err != ErrNotFound {
		t.Errorf("neighbors for another child's node = %v, want ErrNotFound", err)
	}
}

func TestEdgeCannotSpanTwoChildren(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	a := kgtest.NewMember(t, pool, "Alex")
	b := kgtest.NewMemberFor(t, pool, a.OwnerID, "Bea")
	idA, err := UpsertNode(ctx, pool, NodeUpsert{FamilyMemberID: a.ID, Label: LabelSelf, Key: SelfKey, Name: "Alex", SeenAt: day0})
	if err != nil {
		t.Fatal(err)
	}
	idB, err := UpsertNode(ctx, pool, NodeUpsert{FamilyMemberID: b.ID, Label: LabelPerson, Key: "sam", Name: "Sam", SeenAt: day0})
	if err != nil {
		t.Fatal(err)
	}
	_, err = UpsertEdge(ctx, pool, EdgeUpsert{FamilyMemberID: a.ID, SourceID: idA, TargetID: idB, Relation: RelSupportedBy, InferenceLevel: InferStated, Confidence: 1, SeenAt: day0})
	if err == nil {
		t.Fatal("an edge to another child's node must be rejected by the composite foreign key")
	}
}

func TestDeletingFamilyMemberDeletesTheGraph(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	c := kgtest.NewCall(t, pool, m, day0, "[]")
	writeSession(t, pool, m, c, day0, []sessionNode{self, sam}, []sessionEdge{{0, 1, RelSupportedBy, InferStated, 1}})
	if _, err := pool.Exec(ctx, `INSERT INTO memory_cards (family_member_id, rendered_text) VALUES ($1, 'x')`, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM family_members WHERE id = $1`, m.ID); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"kg_nodes", "kg_edges", "kg_node_mentions_log", "kg_edge_mentions_log", "kg_node_aliases", "extraction_runs", "memory_cards"} {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s still has %d rows after deleting the family member", table, n)
		}
	}
}

func TestTimelinesAndLabelTimeline(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	for i := 0; i < 3; i++ {
		at := day0.AddDate(0, 0, i)
		c := kgtest.NewCall(t, pool, m, at, "[]")
		writeSession(t, pool, m, c, at, []sessionNode{self, sad}, []sessionEdge{{0, 1, RelExperiences, InferObserved, 1}})
	}
	n := nodeByKey(t, pool, m, LabelEmotion, "sad")
	pts, err := NodeTimeline(ctx, pool, m.ID, n.ID, "day", time.Time{})
	if err != nil || len(pts) != 3 || pts[0].Sessions != 1 {
		t.Fatalf("day timeline: %v %v", pts, err)
	}
	if _, err := NodeTimeline(ctx, pool, m.ID, n.ID, "year; DROP TABLE kg_nodes", time.Time{}); err == nil {
		t.Error("invalid bucket must be rejected")
	}
	series, err := LabelTimeline(ctx, pool, m.ID, LabelEmotion, "week", time.Time{}, 5)
	if err != nil || len(series) != 1 || series[0].Key != "sad" {
		t.Fatalf("label timeline: %+v %v", series, err)
	}
	nb, err := Neighbors(ctx, pool, m.ID, n.ID, RankParams{Now: day0.AddDate(0, 0, 3)})
	if err != nil || len(nb) != 1 || nb[0].Direction != "in" {
		t.Fatalf("neighbors: %+v %v", nb, err)
	}
}

func TestSurgeDetectionAndAgentSafeFilter(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	now := day0.AddDate(0, 0, 60)
	// One old session of the worry, then three in the last week.
	times := []time.Time{now.AddDate(0, 0, -40), now.AddDate(0, 0, -5), now.AddDate(0, 0, -3), now.AddDate(0, 0, -1)}
	for _, at := range times {
		c := kgtest.NewCall(t, pool, m, at, "[]")
		writeSession(t, pool, m, c, at, []sessionNode{self, lunch}, []sessionEdge{{0, 1, RelWorriesAbout, InferStated, 1}})
	}
	got, err := Surges(ctx, pool, m.ID, SurgeParams{Now: now, RecentDays: 7, BaselineDays: 60, MinSessions: 2, Factor: 2})
	if err != nil || len(got) != 1 || got[0].RecentSessions != 3 {
		t.Fatalf("surges: %+v %v", got, err)
	}

	// Inferred-only edges are invisible to the agent-safe view.
	c := kgtest.NewCall(t, pool, m, now, "[]")
	writeSession(t, pool, m, c, now, []sessionNode{self, sad}, []sessionEdge{{0, 1, RelExperiences, InferInferred, 1}})
	safe, _ := TopEdges(ctx, pool, m.ID, RankParams{Now: now, AgentSafeOnly: true})
	all, _ := TopEdges(ctx, pool, m.ID, RankParams{Now: now})
	if len(all) != 2 || len(safe) != 1 || safe[0].Relation != RelWorriesAbout {
		t.Errorf("agent-safe filter: safe=%d all=%d", len(safe), len(all))
	}
}
