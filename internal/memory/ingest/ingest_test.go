package ingest

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/embedder"
	"github.com/hkaur2525/feelio/internal/memory/extraction/twostep"
	"github.com/hkaur2525/feelio/internal/memory/kg"
	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
	"github.com/hkaur2525/feelio/internal/memory/llm"
	"github.com/hkaur2525/feelio/internal/testdb"
)

var (
	callTime = time.Date(2026, 3, 2, 16, 0, 0, 0, time.UTC)
	quiet    = slog.New(slog.NewTextHandler(io.Discard, nil))
)

const sampleTranscript = `[
 {"role":"companion","text":"Hi Alex! What was the best part of your day?"},
 {"role":"member","text":"Not great. Sam didn't let me sit with him at lunch and I felt really left out."},
 {"role":"companion","text":"That sounds hard. What did you do then?"},
 {"role":"member","text":"I just ate alone. Then I took some deep breaths and it helped a bit. Sam is my best friend so it was weird."}
]`

func newService(pool *pgxpool.Pool, mock *llm.Mock) *Service {
	e := embedder.NewMock(768)
	r := kg.NewResolver(e, func(string) float64 { return 0.95 }, quiet)
	return New(pool, twostep.New(mock, twostep.Config{Log: quiet}), r, nil,
		Options{Models: Models{Claim: "claim-model", Graph: "graph-model", Embedding: e.Model()}, Log: quiet})
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIngestEndToEnd(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex Smith")
	callID := kgtest.NewCall(t, pool, m, callTime, sampleTranscript)
	svc := newService(pool, twostep.NewMock())

	res, err := svc.IngestCall(ctx, callID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != "" || res.Claims == 0 || res.Entities < 2 || res.Edges == 0 {
		t.Fatalf("result: %+v", res)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM extraction_runs WHERE id = $1`, res.RunID).Scan(&status); err != nil || status != "completed" {
		t.Fatalf("run status = %q (%v)", status, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM kg_claims WHERE call_id = $1 AND status = 'active'`, callID); n != res.Claims {
		t.Errorf("stored %d active claims, want %d", n, res.Claims)
	}

	sam, err := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam")
	if err != nil {
		t.Fatalf("Sam should be in the graph: %v", err)
	}
	if sam.DistinctSessions != 1 || sam.TotalMentions != 2 || !sam.FirstSeen.Equal(callTime) {
		t.Errorf("Sam: %+v", sam)
	}
	self, err := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelSelf, kg.SelfKey)
	if err != nil || self.Name != "Alex" {
		t.Errorf("SELF node should carry the child's first name: %+v %v", self, err)
	}
}

func TestIngestTwiceReplacesTheCallsContribution(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	callID := kgtest.NewCall(t, pool, m, callTime, sampleTranscript)
	svc := newService(pool, twostep.NewMock())

	first, err := svc.IngestCall(ctx, callID)
	if err != nil {
		t.Fatal(err)
	}
	nodesBefore := count(t, pool, `SELECT count(*) FROM kg_nodes WHERE family_member_id = $1`, m.ID)
	edgesBefore := count(t, pool, `SELECT count(*) FROM kg_edges WHERE family_member_id = $1`, m.ID)
	samBefore, _ := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam")

	second, err := svc.IngestCall(ctx, callID)
	if err != nil {
		t.Fatal(err)
	}
	if first.RunID == second.RunID {
		t.Fatal("a re-run is a new run")
	}
	if n := count(t, pool, `SELECT count(*) FROM kg_nodes WHERE family_member_id = $1`, m.ID); n != nodesBefore {
		t.Errorf("nodes %d -> %d", nodesBefore, n)
	}
	if n := count(t, pool, `SELECT count(*) FROM kg_edges WHERE family_member_id = $1`, m.ID); n != edgesBefore {
		t.Errorf("edges %d -> %d", edgesBefore, n)
	}
	samAfter, _ := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam")
	if samAfter.TotalMentions != samBefore.TotalMentions || samAfter.DistinctSessions != 1 {
		t.Errorf("Sam counters changed on re-run: %+v -> %+v", samBefore, samAfter)
	}
	if n := count(t, pool, `SELECT count(*) FROM kg_claims WHERE call_id = $1 AND status = 'active'`, callID); n != second.Claims {
		t.Errorf("active claims = %d, want only the latest run's %d", n, second.Claims)
	}
	if n := count(t, pool, `SELECT count(*) FROM kg_claims WHERE extraction_run_id = $1 AND status = 'superseded'`, first.RunID); n != first.Claims {
		t.Errorf("first run's claims should be superseded, got %d", n)
	}
}

func TestIngestTwoSessionsAccumulate(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	svc := newService(pool, twostep.NewMock())
	for i := 0; i < 2; i++ {
		c := kgtest.NewCall(t, pool, m, callTime.AddDate(0, 0, 7*i), sampleTranscript)
		if _, err := svc.IngestCall(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	sam, _ := kg.FindNodeByKey(ctx, pool, m.ID, kg.LabelPerson, "sam")
	if sam.DistinctSessions != 2 || sam.TotalMentions != 4 {
		t.Errorf("Sam after two sessions: %+v", sam)
	}
	edges, err := kg.TopEdges(ctx, pool, m.ID, kg.RankParams{Now: callTime.AddDate(0, 0, 7)})
	if err != nil || len(edges) == 0 {
		t.Fatalf("edges: %v %v", edges, err)
	}
	for _, e := range edges {
		if e.DistinctSessions != 2 {
			t.Errorf("edge %s %s->%s seen in %d sessions, want 2", e.Relation, e.SourceName, e.TargetName, e.DistinctSessions)
		}
	}
}

func TestIngestSkipsCallsWithoutSpeech(t *testing.T) {
	pool := testdb.NewKG(t)
	m := kgtest.NewMember(t, pool, "Alex")
	mock := twostep.NewMock()
	svc := newService(pool, mock)
	for _, transcript := range []string{`[]`, `[{"role":"companion","text":"Hello? Are you there?"}]`} {
		callID := kgtest.NewCall(t, pool, m, callTime, transcript)
		res, err := svc.IngestCall(context.Background(), callID)
		if err != nil || res.Skipped == "" {
			t.Errorf("transcript %s: res=%+v err=%v", transcript, res, err)
		}
		if n := count(t, pool, `SELECT count(*) FROM extraction_runs WHERE call_id = $1`, callID); n != 0 {
			t.Errorf("a skipped call must not create a run, got %d", n)
		}
	}
	if len(mock.Calls()) != 0 {
		t.Error("the model must not be called for a call with no speech")
	}
}

func TestIngestCallStates(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	svc := newService(pool, twostep.NewMock())
	if _, err := svc.IngestCall(ctx, uuid.New()); !errors.Is(err, ErrCallNotFound) {
		t.Errorf("unknown call: %v", err)
	}
	callID := kgtest.NewCall(t, pool, m, callTime, sampleTranscript)
	if _, err := pool.Exec(ctx, `UPDATE calls SET status = 'in_progress' WHERE id = $1`, callID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IngestCall(ctx, callID); !errors.Is(err, ErrCallActive) {
		t.Errorf("active call: %v", err)
	}
}

// The failure matrix: what is committed at each stage.
func TestIngestFailureStages(t *testing.T) {
	boom := errors.New("model is down")
	cases := []struct {
		name       string
		failKind   llm.CallKind
		wantClaims int // active-or-not claim rows kept for inspection: 0 when call 1 fails
		wantStage  string
	}{
		{"call 1 fails", llm.CallKindClaimLayer, 0, "extract_claims"},
		{"call 2 fails", llm.CallKindGraphProjection, -1, "project_graph"}, // -1: claims were stored
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pool := testdb.NewKG(t)
			ctx := context.Background()
			m := kgtest.NewMember(t, pool, "Alex")
			callID := kgtest.NewCall(t, pool, m, callTime, sampleTranscript)
			mock := twostep.NewMock()
			inner := mock.ResponseFunc
			mock.ResponseFunc = func(r llm.JSONRequest) (string, error) {
				if r.Kind == c.failKind {
					return "", boom
				}
				return inner(r)
			}
			res, err := newService(pool, mock).IngestCall(ctx, callID)
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v", err)
			}
			var status, msg string
			if err := pool.QueryRow(ctx, `SELECT status, COALESCE(error, '') FROM extraction_runs WHERE id = $1`, res.RunID).Scan(&status, &msg); err != nil {
				t.Fatal(err)
			}
			if status != "failed" || msg == "" || len(msg) > 300 {
				t.Errorf("run: status=%q error=%q", status, msg)
			}
			claims := count(t, pool, `SELECT count(*) FROM kg_claims WHERE extraction_run_id = $1`, res.RunID)
			if (c.wantClaims == 0 && claims != 0) || (c.wantClaims == -1 && claims == 0) {
				t.Errorf("claims kept = %d", claims)
			}
			if n := count(t, pool, `SELECT count(*) FROM kg_nodes WHERE family_member_id = $1`, m.ID); n != 0 {
				t.Errorf("a failed run must not write graph rows, found %d nodes", n)
			}
			if n := count(t, pool, `SELECT count(*) FROM kg_claims WHERE extraction_run_id = $1 AND status = 'active'`, res.RunID); n != 0 {
				t.Errorf("a failed run's claims must not stay active, found %d", n)
			}
		})
	}
}

// A failed re-run leaves the earlier successful graph untouched.
func TestFailedRerunKeepsEarlierGraph(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	callID := kgtest.NewCall(t, pool, m, callTime, sampleTranscript)
	if _, err := newService(pool, twostep.NewMock()).IngestCall(ctx, callID); err != nil {
		t.Fatal(err)
	}
	before := count(t, pool, `SELECT count(*) FROM kg_edge_mentions_log WHERE call_id = $1`, callID)

	down := llm.NewMock(func(llm.JSONRequest) (string, error) { return "", errors.New("down") })
	if _, err := newService(pool, down).IngestCall(ctx, callID); err == nil {
		t.Fatal("expected failure")
	}
	if after := count(t, pool, `SELECT count(*) FROM kg_edge_mentions_log WHERE call_id = $1`, callID); after != before || before == 0 {
		t.Errorf("edge mentions %d -> %d", before, after)
	}
	if n := count(t, pool, `SELECT count(*) FROM kg_claims WHERE call_id = $1 AND status = 'active'`, callID); n == 0 {
		t.Error("the earlier run's claims must stay active")
	}
}

// Two children never share nodes, even with the same names in their calls.
func TestIngestIsolatesChildren(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	a := kgtest.NewMember(t, pool, "Alex")
	b := kgtest.NewMemberFor(t, pool, a.OwnerID, "Bea")
	svc := newService(pool, twostep.NewMock())
	for _, m := range []kgtest.Member{a, b} {
		if _, err := svc.IngestCall(ctx, kgtest.NewCall(t, pool, m, callTime, sampleTranscript)); err != nil {
			t.Fatal(err)
		}
	}
	na, _ := kg.FindNodeByKey(ctx, pool, a.ID, kg.LabelPerson, "sam")
	nb, _ := kg.FindNodeByKey(ctx, pool, b.ID, kg.LabelPerson, "sam")
	if na.ID == nb.ID || na.DistinctSessions != 1 || nb.DistinctSessions != 1 {
		t.Errorf("children share state: %+v / %+v", na, nb)
	}
}
