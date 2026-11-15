-- name: CreateCall :one
INSERT INTO calls (owner_id, family_member_id, model)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetCall :one
SELECT * FROM calls WHERE id = $1 AND owner_id = $2;

-- name: GetCallByID :one
SELECT * FROM calls WHERE id = $1;

-- name: ListCalls :many
-- The list view omits the (large) transcript.
SELECT c.id, c.owner_id, c.family_member_id, m.name AS member_name, c.status, c.started_at,
       c.ended_at, c.duration_seconds, c.summary, c.summary_status
FROM calls c
JOIN family_members m ON m.id = c.family_member_id
WHERE c.owner_id = $1
ORDER BY c.started_at DESC
LIMIT $2 OFFSET $3;

-- name: CountCalls :one
SELECT count(*) FROM calls WHERE owner_id = $1;

-- name: GetCallDetail :one
SELECT c.*, m.name AS member_name
FROM calls c
JOIN family_members m ON m.id = c.family_member_id
WHERE c.id = $1 AND c.owner_id = $2;

-- name: CheckpointCall :exec
-- Only touches calls that are still in progress, so a late checkpoint can't undo a finish.
UPDATE calls
SET transcript = $2, resume_handle = $3, updated_at = now()
WHERE id = $1 AND status = 'in_progress';

-- name: FinishCall :one
UPDATE calls
SET status = $2, ended_at = $3, duration_seconds = $4, transcript = $5,
    summary_status = $6, updated_at = now()
WHERE id = $1 AND status = 'in_progress'
RETURNING *;

-- name: SetCallSummary :exec
UPDATE calls SET summary = $2, summary_status = $3, updated_at = now() WHERE id = $1;

-- name: ClaimStaleCalls :many
-- Atomically claims in-progress calls nobody has checkpointed recently, so exactly
-- one instance finalises each of them (SKIP LOCKED + bumping updated_at).
UPDATE calls
SET updated_at = now()
WHERE id IN (
    SELECT id FROM calls
    WHERE status = 'in_progress' AND updated_at < now() - make_interval(secs => sqlc.arg(stale_secs)::int)
    ORDER BY updated_at
    LIMIT sqlc.arg(max_rows)
    FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: FailStalePendingSummaries :execrows
-- A summary left "pending" this long was lost (for example the instance restarted
-- mid-summary). Mark it failed so the UI offers "Try again" instead of waiting forever.
UPDATE calls
SET summary_status = 'failed', updated_at = now()
WHERE status = 'completed'
  AND summary_status = 'pending'
  AND updated_at < now() - make_interval(secs => sqlc.arg(stale_secs)::int);
