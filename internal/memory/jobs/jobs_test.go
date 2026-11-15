package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/memory/ingest"
	"github.com/hkaur2525/feelio/internal/memory/kg/kgtest"
	"github.com/hkaur2525/feelio/internal/testdb"
)

func TestMain(m *testing.M) { os.Exit(testdb.Run(m)) }

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func status(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) (st string, attempts int, lastErr string) {
	t.Helper()
	if err := pool.QueryRow(context.Background(),
		`SELECT status, attempts, COALESCE(last_error, '') FROM kg_jobs WHERE id = $1`, id).Scan(&st, &attempts, &lastErr); err != nil {
		t.Fatal(err)
	}
	return
}

func TestBackoffGrowsAndCaps(t *testing.T) {
	if Backoff(1) != 30*time.Second || Backoff(2) != time.Minute || Backoff(3) != 2*time.Minute {
		t.Errorf("backoff: %v %v %v", Backoff(1), Backoff(2), Backoff(3))
	}
	if Backoff(50) != time.Hour {
		t.Errorf("backoff must cap at an hour, got %v", Backoff(50))
	}
}

func TestEnqueueRules(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	q := NewQueue(pool)
	m := kgtest.NewMember(t, pool, "Alex")
	call := kgtest.NewCall(t, pool, m, time.Now(), "[]")

	if ok, err := q.EnqueueExtractCall(ctx, call); err != nil || !ok {
		t.Fatalf("first enqueue: %v %v", ok, err)
	}
	if ok, err := q.EnqueueExtractCall(ctx, call); err != nil || ok {
		t.Errorf("a second pending job for the same call must be a no-op: %v %v", ok, err)
	}
	if ok, _ := q.EnqueueExtractCall(ctx, uuid.New()); ok {
		t.Error("an unknown call must not be queued")
	}
	if _, err := pool.Exec(ctx, `UPDATE calls SET status = 'abandoned' WHERE id = $1`, call); err != nil {
		t.Fatal(err)
	}
	other := kgtest.NewCall(t, pool, m, time.Now(), "[]")
	if _, err := pool.Exec(ctx, `UPDATE calls SET status = 'abandoned' WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}
	if ok, _ := q.EnqueueExtractCall(ctx, other); ok {
		t.Error("an abandoned call must not be queued")
	}
	if ok, _ := q.EnqueueRebuildCard(ctx, m.ID); !ok {
		t.Error("rebuild should queue")
	}
	if ok, _ := q.EnqueueRebuildCard(ctx, m.ID); ok {
		t.Error("only one pending rebuild per child")
	}
}

func TestConcurrentClaimsNeverShareAJob(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	q := NewQueue(pool)
	m := kgtest.NewMember(t, pool, "Alex")
	const n = 12
	for i := 0; i < n; i++ {
		c := kgtest.NewCall(t, pool, m, time.Now(), "[]")
		if _, err := q.EnqueueExtractCall(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	var (
		mu   sync.Mutex
		seen = map[uuid.UUID]int{}
		wg   sync.WaitGroup
	)
	for w := 0; w < 6; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				j, err := q.Claim(ctx)
				if err != nil {
					t.Error(err)
					return
				}
				if j == nil {
					return
				}
				mu.Lock()
				seen[j.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != n {
		t.Fatalf("claimed %d distinct jobs, want %d", len(seen), n)
	}
	for id, c := range seen {
		if c != 1 {
			t.Errorf("job %s claimed %d times", id, c)
		}
	}
}

func TestFailRetriesThenGivesUp(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	q := NewQueue(pool)
	m := kgtest.NewMember(t, pool, "Alex")
	call := kgtest.NewCall(t, pool, m, time.Now(), "[]")
	if _, err := q.EnqueueExtractCall(ctx, call); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE kg_jobs SET max_attempts = 2`); err != nil {
		t.Fatal(err)
	}

	j, _ := q.Claim(ctx)
	if err := q.Fail(ctx, j, errors.New("temporary\nglitch"), false); err != nil {
		t.Fatal(err)
	}
	st, attempts, msg := status(t, pool, j.ID)
	if st != "queued" || attempts != 1 || msg != "temporary glitch" {
		t.Errorf("after first failure: %s attempts=%d msg=%q", st, attempts, msg)
	}
	if again, _ := q.Claim(ctx); again != nil {
		t.Error("a backed-off job must not be claimable immediately")
	}

	if _, err := pool.Exec(ctx, `UPDATE kg_jobs SET run_after = now() WHERE id = $1`, j.ID); err != nil {
		t.Fatal(err)
	}
	j, _ = q.Claim(ctx)
	if j == nil || j.Attempts != 2 {
		t.Fatalf("second claim: %+v", j)
	}
	if err := q.Fail(ctx, j, errors.New("still broken"), false); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := status(t, pool, j.ID); st != "failed" {
		t.Errorf("out of attempts should be failed, got %s", st)
	}

	// A failed job no longer blocks queueing the call again.
	if ok, err := q.EnqueueExtractCall(ctx, call); err != nil || !ok {
		t.Errorf("re-enqueue after failure: %v %v", ok, err)
	}
}

func TestRequeueStale(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	q := NewQueue(pool)
	m := kgtest.NewMember(t, pool, "Alex")
	call := kgtest.NewCall(t, pool, m, time.Now(), "[]")
	_, _ = q.EnqueueExtractCall(ctx, call)
	j, _ := q.Claim(ctx)

	if n, _ := q.RequeueStale(ctx, time.Hour); n != 0 {
		t.Error("a fresh running job is not stale")
	}
	if _, err := pool.Exec(ctx, `UPDATE kg_jobs SET locked_at = now() - interval '2 hours' WHERE id = $1`, j.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := q.RequeueStale(ctx, time.Hour); err != nil || n != 1 {
		t.Fatalf("requeue: %d %v", n, err)
	}
	if again, _ := q.Claim(ctx); again == nil || again.ID != j.ID {
		t.Error("the recovered job should be claimable again")
	}
}

type fakeIngester struct {
	err   error
	calls []uuid.UUID
}

func (f *fakeIngester) IngestCall(_ context.Context, id uuid.UUID) (ingest.Result, error) {
	f.calls = append(f.calls, id)
	return ingest.Result{}, f.err
}

func TestWorkerRunJobOutcomes(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	q := NewQueue(pool)
	m := kgtest.NewMember(t, pool, "Alex")

	run := func(ing *fakeIngester) (string, int) {
		call := kgtest.NewCall(t, pool, m, time.Now(), "[]")
		_, _ = q.EnqueueExtractCall(ctx, call)
		j, _ := q.Claim(ctx)
		(&Worker{Queue: q, Ingest: ing, Log: quiet}).RunJob(ctx, j)
		st, attempts, _ := status(t, pool, j.ID)
		return st, attempts
	}

	ok := &fakeIngester{}
	if st, _ := run(ok); st != "done" || len(ok.calls) != 1 {
		t.Errorf("success: status=%s calls=%d", st, len(ok.calls))
	}
	if st, _ := run(&fakeIngester{err: errors.New("model down")}); st != "queued" {
		t.Errorf("transient failure should be retried, got %s", st)
	}
	if st, _ := run(&fakeIngester{err: ingest.ErrCallNotFound}); st != "failed" {
		t.Errorf("a missing call is permanent, got %s", st)
	}
}

func TestWorkerInterruptedByShutdownLeavesJobRunning(t *testing.T) {
	pool := testdb.NewKG(t)
	q := NewQueue(pool)
	m := kgtest.NewMember(t, pool, "Alex")
	call := kgtest.NewCall(t, pool, m, time.Now(), "[]")
	_, _ = q.EnqueueExtractCall(context.Background(), call)
	j, _ := q.Claim(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	(&Worker{Queue: q, Ingest: &fakeIngester{err: context.Canceled}, Log: quiet}).RunJob(ctx, j)
	if st, _, _ := status(t, pool, j.ID); st != "running" {
		t.Errorf("an interrupted job should stay running for RequeueStale, got %s", st)
	}
}

func TestPruneEvidenceErasesOnlyOldQuotes(t *testing.T) {
	pool := testdb.NewKG(t)
	ctx := context.Background()
	m := kgtest.NewMember(t, pool, "Alex")
	oldCall := kgtest.NewCall(t, pool, m, time.Now().AddDate(0, 0, -400), "[]")
	newCall := kgtest.NewCall(t, pool, m, time.Now().AddDate(0, 0, -2), "[]")

	var self, sam uuid.UUID
	for key, dst := range map[string]*uuid.UUID{"self": &self, "sam": &sam} {
		label := "PERSON"
		if key == "self" {
			label = "SELF"
		}
		if err := pool.QueryRow(ctx, `INSERT INTO kg_nodes (family_member_id, label, canonical_key, name, first_seen, last_seen)
			VALUES ($1, $2, $3, $3, now(), now()) RETURNING id`, m.ID, label, key).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	var edge uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO kg_edges (family_member_id, source_id, target_id, relation, inference_level, first_seen, last_seen)
		VALUES ($1, $2, $3, 'SUPPORTED_BY', 'stated', now(), now()) RETURNING id`, m.ID, self, sam).Scan(&edge); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		call uuid.UUID
		at   time.Time
	}{{oldCall, time.Now().AddDate(0, 0, -400)}, {newCall, time.Now().AddDate(0, 0, -2)}} {
		run := kgtest.NewRun(t, pool, m, c.call)
		if _, err := pool.Exec(ctx, `INSERT INTO kg_edge_mentions_log (family_member_id, edge_id, call_id, extraction_run_id, mentioned_at, evidence_snippet, inference_level)
			VALUES ($1, $2, $3, $4, $5, 'a quote', 'stated')`, m.ID, edge, c.call, run, c.at); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO kg_claims (extraction_run_id, call_id, family_member_id, claim_key, claim_text, inference_level, confidence, priority_rank, evidence, created_at)
			VALUES ($1, $2, $3, 'c1', 'claim', 'stated', 0.9, 1, '[{"quote":"q","role":"supports"}]', $4)`, run, c.call, m.ID, c.at); err != nil {
			t.Fatal(err)
		}
	}

	if n, err := PruneEvidence(ctx, pool, 0); err != nil || n != 0 {
		t.Fatalf("a zero age keeps everything: %d %v", n, err)
	}
	n, err := PruneEvidence(ctx, pool, 365*24*time.Hour)
	if err != nil || n != 2 {
		t.Fatalf("pruned %d rows (%v), want 2 (one snippet, one claim)", n, err)
	}
	var snippets, quotes int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_edge_mentions_log WHERE evidence_snippet <> ''`).Scan(&snippets)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_claims WHERE evidence <> '[]'::jsonb`).Scan(&quotes)
	if snippets != 1 || quotes != 1 {
		t.Errorf("the recent quotes must survive: snippets=%d claims with quotes=%d", snippets, quotes)
	}
	var claims, mentions int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_claims`).Scan(&claims)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM kg_edge_mentions_log`).Scan(&mentions)
	if claims != 2 || mentions != 2 {
		t.Errorf("only quotes are erased, not rows: claims=%d mentions=%d", claims, mentions)
	}
}
