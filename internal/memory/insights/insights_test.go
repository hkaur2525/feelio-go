package insights

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/embedder"
	"github.com/hkaur2525/feelio/internal/memory/extraction/twostep"
	"github.com/hkaur2525/feelio/internal/memory/ingest"
	"github.com/hkaur2525/feelio/internal/memory/kg"
	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
	"github.com/hkaur2525/feelio/internal/testdb"
)

func TestMain(m *testing.M) { os.Exit(testdb.Run(m)) }

var (
	quiet = slog.New(slog.NewTextHandler(io.Discard, nil))
	now   = time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
)

const transcript = `[
 {"role":"member","text":"Not great. Sam didn't let me sit with him at lunch and I felt really left out."},
 {"role":"member","text":"I just ate alone. Sam is my best friend so it was weird."}
]`

func setup(t *testing.T) (*Service, *ingest.Service, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.NewKG(t)
	svc := New(pool)
	svc.now = func() time.Time { return now }
	in := ingest.New(pool, twostep.New(twostep.NewMock(), twostep.Config{Log: quiet}),
		kg.NewResolver(embedder.NewMock(768), func(string) float64 { return 0.95 }, quiet), nil, ingest.Options{Log: quiet})
	return svc, in, pool
}

func ingestAt(t *testing.T, in *ingest.Service, pool *pgxpool.Pool, m kgtest.Member, at time.Time) uuid.UUID {
	t.Helper()
	c := kgtest.NewCall(t, pool, m, at, transcript)
	if _, err := in.IngestCall(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOverviewAndNetwork(t *testing.T) {
	svc, in, pool := setup(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -10))
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -2))

	o, err := svc.Overview(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if o.Sessions != 2 || o.AnalyzedSessions != 2 || o.PendingSessions != 0 || o.LastSessionAt == nil {
		t.Errorf("session counts: %+v", o)
	}
	if len(o.People) != 1 || o.People[0].Name != "Sam" || o.People[0].Sessions != 2 || o.People[0].New {
		t.Errorf("people: %+v", o.People)
	}
	if len(o.Emotions) == 0 || o.Emotions[0].Name != "left out" {
		t.Errorf("emotions should use the taxonomy display name: %+v", o.Emotions)
	}
	if o.NodeCounts[kg.LabelPerson] != 1 || o.NodeCounts[kg.LabelSelf] != 1 {
		t.Errorf("node counts: %v", o.NodeCounts)
	}

	n, err := svc.Network(ctx, m.ID, 0, 0)
	if err != nil || len(n.Nodes) < 3 || len(n.Links) == 0 {
		t.Fatalf("network: %+v %v", n, err)
	}
	have := map[uuid.UUID]bool{}
	for _, nd := range n.Nodes {
		have[nd.ID] = true
	}
	for _, l := range n.Links {
		if !have[l.SourceID] || !have[l.TargetID] {
			t.Errorf("link %s -> %s points outside the returned nodes", l.Source, l.Target)
		}
	}
}

func TestPendingSessionsAreCounted(t *testing.T) {
	svc, in, pool := setup(t)
	m := kgtest.NewMember(t, pool, "Alex")
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -3))
	queued := kgtest.NewCall(t, pool, m, now.AddDate(0, 0, -1), transcript) // waiting in the queue
	failed := kgtest.NewCall(t, pool, m, now.AddDate(0, 0, -1), transcript) // job gave up
	kgtest.NewCall(t, pool, m, now.AddDate(0, 0, -1), transcript)           // never queued (skipped)
	ctx := context.Background()
	for call, status := range map[uuid.UUID]string{queued: "queued", failed: "failed"} {
		if _, err := pool.Exec(ctx, `INSERT INTO kg_jobs (job_type, family_member_id, call_id, status)
VALUES ('extract_call', $1, $2, $3)`, m.ID, call, status); err != nil {
			t.Fatal(err)
		}
	}
	o, err := svc.Overview(ctx, m.ID)
	// Only the queued call is pending; otherwise the dashboard would poll forever.
	if err != nil || o.Sessions != 4 || o.AnalyzedSessions != 1 || o.PendingSessions != 1 {
		t.Errorf("overview: %+v %v", o, err)
	}
}

func TestTrendNodeAndExplain(t *testing.T) {
	svc, in, pool := setup(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	call := ingestAt(t, in, pool, m, now.AddDate(0, 0, -5))

	tr, err := svc.Trend(ctx, m.ID, "", "", 0, 0)
	if err != nil || tr.Label != kg.LabelEmotion || tr.Bucket != "week" || len(tr.Series) == 0 {
		t.Fatalf("trend: %+v %v", tr, err)
	}

	people, err := svc.People(ctx, m.ID, 0)
	if err != nil || len(people) != 1 || len(people[0].Links) == 0 {
		t.Fatalf("people: %+v %v", people, err)
	}
	h, err := svc.Node(ctx, m.ID, people[0].ID, "", 0)
	if err != nil || len(h.Timeline) != 1 || h.Node.Name != "Sam" {
		t.Fatalf("node: %+v %v", h, err)
	}

	exp, err := svc.ExplainEdge(ctx, m.ID, people[0].Links[0].ID)
	if err != nil || len(exp.Occurrences) != 1 {
		t.Fatalf("explain: %+v %v", exp, err)
	}
	occ := exp.Occurrences[0]
	if occ.CallID != call || len(occ.Claims) == 0 || len(occ.Claims[0].Quotes) == 0 {
		t.Errorf("an edge must trace back to the call, its claims and their quotes: %+v", occ)
	}

	// Another child cannot reach any of it.
	other := kgtest.NewMemberFor(t, pool, m.OwnerID, "Bea")
	if _, err := svc.Node(ctx, other.ID, people[0].ID, "", 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("node of another child: %v", err)
	}
	if _, err := svc.ExplainEdge(ctx, other.ID, people[0].Links[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("edge of another child: %v", err)
	}
	if _, err := svc.RequeueCall(ctx, other.ID, call); !errors.Is(err, ErrNotFound) {
		t.Errorf("requeue of another child's call: %v", err)
	}
	if ok, err := svc.RequeueCall(ctx, m.ID, call); err != nil || !ok {
		t.Errorf("requeue own call: %v %v", ok, err)
	}
}

func TestForgetNodeRemovesItAndStopsRelearning(t *testing.T) {
	svc, in, pool := setup(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	ingestAt(t, in, pool, m, now.AddDate(0, 0, -5))
	sam, err := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam")
	if err != nil {
		t.Fatal(err)
	}
	self, _ := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelSelf, kg.SelfKey)
	if err := svc.ForgetNode(ctx, m.ID, self.ID); !errors.Is(err, ErrProtected) {
		t.Errorf("the child's own node must be protected: %v", err)
	}

	if err := svc.ForgetNode(ctx, m.ID, sam.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam"); !errors.Is(err, kg.ErrNotFound) {
		t.Fatalf("Sam should be gone: %v", err)
	}
	var edges int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_edges e JOIN kg_nodes n ON n.id IN (e.source_id, e.target_id) WHERE n.canonical_key = 'sam'`).Scan(&edges)
	if edges != 0 {
		t.Error("edges to the forgotten node must go with it")
	}
	var queued int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_jobs WHERE job_type = 'rebuild_card' AND family_member_id = $1`, m.ID).Scan(&queued)
	if queued != 1 {
		t.Errorf("a briefing rebuild should be queued, got %d", queued)
	}

	// A later conversation mentioning Sam does not bring him back, nor claims about him.
	call := ingestAt(t, in, pool, m, now.AddDate(0, 0, -1))
	if _, err := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam"); !errors.Is(err, kg.ErrNotFound) {
		t.Errorf("Sam was learned again: %v", err)
	}
	var claimsAboutSam int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_claims WHERE call_id = $1 AND status = 'active' AND claim_text ILIKE '%Sam%'`, call).Scan(&claimsAboutSam)
	if claimsAboutSam != 0 {
		t.Errorf("claims about a forgotten person were stored: %d", claimsAboutSam)
	}
}

func TestClearMemoryErasesAndSkipsOldCalls(t *testing.T) {
	svc, in, pool := setup(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	old := ingestAt(t, in, pool, m, now.AddDate(0, 0, -5))
	if _, err := pool.Exec(ctx, `INSERT INTO memory_cards (family_member_id, rendered_text) VALUES ($1, 'x')`, m.ID); err != nil {
		t.Fatal(err)
	}
	other := kgtest.NewMember(t, pool, "Bea")
	ingestAt(t, in, pool, other, now.AddDate(0, 0, -5))

	if err := svc.ClearMemory(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT count(*) FROM kg_nodes WHERE family_member_id = $1`,
		`SELECT count(*) FROM kg_claims WHERE family_member_id = $1`,
		`SELECT count(*) FROM kg_node_mentions_log WHERE family_member_id = $1`,
		`SELECT count(*) FROM memory_cards WHERE family_member_id = $1`,
	} {
		var n int
		_ = pool.QueryRow(ctx, q, m.ID).Scan(&n)
		if n != 0 {
			t.Errorf("%s: %d rows left", q, n)
		}
	}
	var calls int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM calls WHERE family_member_id = $1`, m.ID).Scan(&calls)
	if calls != 1 {
		t.Error("clearing memory must not delete calls")
	}
	var otherNodes int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_nodes WHERE family_member_id = $1`, other.ID).Scan(&otherNodes)
	if otherNodes == 0 {
		t.Error("clearing one child's memory must not touch another's")
	}

	// Analysing an older call again does not refill the memory; a new call does.
	// The cleared marker is "now" in wall-clock time, so the new call starts after it.
	res, err := in.IngestCall(ctx, old)
	if err != nil || res.Skipped != "memory cleared" {
		t.Errorf("re-analysing an old call: %+v %v", res, err)
	}
	fresh := kgtest.NewCall(t, pool, m, time.Now().Add(time.Minute), transcript)
	if res, err := in.IngestCall(ctx, fresh); err != nil || res.Skipped != "" || res.Entities == 0 {
		t.Errorf("a new call after clearing should be analysed: %+v %v", res, err)
	}
}
