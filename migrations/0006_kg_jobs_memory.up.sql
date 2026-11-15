-- Knowledge-graph memory, part 3: the durable job queue and the memory briefing.

-- Background jobs claimed with FOR UPDATE SKIP LOCKED. The only job type today is
-- 'extract_call'; the table is generic so later jobs (re-embed, card rebuild) fit.
CREATE TABLE kg_jobs (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_type         text NOT NULL CHECK (job_type IN ('extract_call', 'rebuild_card')),
    family_member_id uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    -- The call to extract; NULL for jobs that are not about one call.
    call_id          uuid REFERENCES calls (id) ON DELETE CASCADE,
    status           text NOT NULL DEFAULT 'queued'
                     CHECK (status IN ('queued', 'running', 'done', 'failed')),
    attempts         integer NOT NULL DEFAULT 0,
    max_attempts     integer NOT NULL DEFAULT 5,
    run_after        timestamptz NOT NULL DEFAULT now(),
    locked_at        timestamptz,
    last_error       text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX kg_jobs_claim_idx ON kg_jobs (run_after) WHERE status = 'queued';
CREATE INDEX kg_jobs_running_idx ON kg_jobs (locked_at) WHERE status = 'running';
CREATE INDEX kg_jobs_call_idx ON kg_jobs (call_id);
-- At most one pending job per (type, call): enqueueing twice is a no-op.
CREATE UNIQUE INDEX kg_jobs_pending_uniq ON kg_jobs (job_type, call_id)
    WHERE status IN ('queued', 'running') AND call_id IS NOT NULL;
-- ...and one pending rebuild per member.
CREATE UNIQUE INDEX kg_jobs_pending_member_uniq ON kg_jobs (job_type, family_member_id)
    WHERE status IN ('queued', 'running') AND call_id IS NULL;

-- The precomputed briefing injected into the agent's system prompt at connect,
-- read by primary key so it adds no latency to starting a call. It only ever
-- contains stated and observed facts.
CREATE TABLE memory_cards (
    family_member_id uuid PRIMARY KEY REFERENCES family_members (id) ON DELETE CASCADE,
    card             jsonb NOT NULL DEFAULT '{}'::jsonb,
    rendered_text    text NOT NULL DEFAULT '',
    source_run_id    uuid REFERENCES extraction_runs (id) ON DELETE SET NULL,
    updated_at       timestamptz NOT NULL DEFAULT now()
);
