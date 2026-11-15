// Package jobs is a small durable job queue on PostgreSQL (FOR UPDATE SKIP
// LOCKED) and the worker that runs knowledge-graph jobs. Jobs survive restarts;
// a crashed worker's jobs are returned to the queue by RequeueStale.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/hkaur2525/feelio/internal/memory/kg"
)

// Job types. Keep in sync with the CHECK constraint in migration 0006.
const (
	TypeExtractCall = "extract_call"
	TypeRebuildCard = "rebuild_card"
)

// Job is a claimed unit of work.
type Job struct {
	ID             uuid.UUID
	Type           string
	FamilyMemberID uuid.UUID
	CallID         *uuid.UUID
	// Attempts includes the current one.
	Attempts    int
	MaxAttempts int
}

// Queue reads and writes kg_jobs. Any kg.DBTX works (a pool or a transaction).
type Queue struct{ db kg.DBTX }

// NewQueue wraps a pool or transaction.
func NewQueue(db kg.DBTX) *Queue { return &Queue{db: db} }

// EnqueueExtractCall queues extraction of a finished call. It is a no-op when
// the call is missing, abandoned, or already has a pending job, and reports
// whether a job was added.
func (q *Queue) EnqueueExtractCall(ctx context.Context, callID uuid.UUID) (bool, error) {
	tag, err := q.db.Exec(ctx, `
INSERT INTO kg_jobs (job_type, family_member_id, call_id)
SELECT $1, c.family_member_id, c.id FROM calls c
WHERE c.id = $2 AND c.status = 'completed'
ON CONFLICT DO NOTHING`, TypeExtractCall, callID)
	if err != nil {
		return false, fmt.Errorf("enqueue extract_call: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// EnqueueRebuildCard queues a rebuild of a child's memory briefing (for example
// after the parent removes a memory). One pending rebuild per child.
func (q *Queue) EnqueueRebuildCard(ctx context.Context, memberID uuid.UUID) (bool, error) {
	tag, err := q.db.Exec(ctx, `
INSERT INTO kg_jobs (job_type, family_member_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, TypeRebuildCard, memberID)
	if err != nil {
		return false, fmt.Errorf("enqueue rebuild_card: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Claim takes the next due job, or returns (nil, nil) when there is none. Many
// workers may call it at once: SKIP LOCKED gives each a different job.
func (q *Queue) Claim(ctx context.Context) (*Job, error) {
	var j Job
	err := q.db.QueryRow(ctx, `
UPDATE kg_jobs SET status = 'running', attempts = attempts + 1, locked_at = now(), updated_at = now()
WHERE id = (
    SELECT id FROM kg_jobs WHERE status = 'queued' AND run_after <= now()
    ORDER BY run_after, created_at FOR UPDATE SKIP LOCKED LIMIT 1
)
RETURNING id, job_type, family_member_id, call_id, attempts, max_attempts`).
		Scan(&j.ID, &j.Type, &j.FamilyMemberID, &j.CallID, &j.Attempts, &j.MaxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim job: %w", err)
	}
	return &j, nil
}

// Complete marks a job done.
func (q *Queue) Complete(ctx context.Context, id uuid.UUID) error {
	_, err := q.db.Exec(ctx, `UPDATE kg_jobs SET status = 'done', locked_at = NULL, last_error = NULL, updated_at = now() WHERE id = $1`, id)
	return err
}

// Backoff is the wait before attempt n+1 (30 s, 1 m, 2 m, ... capped at 1 h).
func Backoff(attempts int) time.Duration {
	d := 30 * time.Second
	for i := 1; i < attempts && d < time.Hour; i++ {
		d *= 2
	}
	return min(d, time.Hour)
}

// Fail records a failed attempt. Unless permanent, and while attempts remain,
// the job is queued again after a backoff; otherwise it is marked failed.
// The error text is clipped and single-line; it never carries transcript text.
func (q *Queue) Fail(ctx context.Context, j *Job, cause error, permanent bool) error {
	msg := strings.Join(strings.Fields(cause.Error()), " ")
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "..."
	}
	if permanent || j.Attempts >= j.MaxAttempts {
		_, err := q.db.Exec(ctx, `UPDATE kg_jobs SET status = 'failed', locked_at = NULL, last_error = $2, updated_at = now() WHERE id = $1`, j.ID, msg)
		return err
	}
	_, err := q.db.Exec(ctx, `
UPDATE kg_jobs SET status = 'queued', locked_at = NULL, last_error = $2, updated_at = now(),
    run_after = now() + make_interval(secs => $3)
WHERE id = $1`, j.ID, msg, Backoff(j.Attempts).Seconds())
	return err
}

// RequeueStale returns jobs that have been running longer than staleAfter (their
// worker died) to the queue, or marks them failed when out of attempts. It
// reports how many it touched.
func (q *Queue) RequeueStale(ctx context.Context, staleAfter time.Duration) (int64, error) {
	tag, err := q.db.Exec(ctx, `
UPDATE kg_jobs SET
    status = CASE WHEN attempts >= max_attempts THEN 'failed' ELSE 'queued' END,
    locked_at = NULL, updated_at = now(),
    last_error = COALESCE(last_error, 'worker stopped before finishing'),
    run_after = now()
WHERE status = 'running' AND locked_at < now() - make_interval(secs => $1)`, staleAfter.Seconds())
	if err != nil {
		return 0, fmt.Errorf("requeue stale jobs: %w", err)
	}
	return tag.RowsAffected(), nil
}

// Counts returns the number of jobs per status, for the admin view.
func (q *Queue) Counts(ctx context.Context) (map[string]int, error) {
	rows, err := q.db.Query(ctx, `SELECT status, count(*)::int FROM kg_jobs GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}
