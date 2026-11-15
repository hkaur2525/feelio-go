CREATE TABLE calls (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Deleting a family member deletes their call history (confirmed product decision).
    family_member_id uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    status           text NOT NULL DEFAULT 'in_progress'
                     CHECK (status IN ('in_progress', 'completed', 'failed', 'abandoned')),
    started_at       timestamptz NOT NULL DEFAULT now(),
    ended_at         timestamptz,
    duration_seconds integer,
    -- [{"role": "member"|"companion", "text": "...", "ts": "RFC3339"}]  (text only, never audio)
    transcript       jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- {"summary", "mood_observed", "topics", "concerns", "risk_flags", "suggested_followups"}
    summary          jsonb,
    summary_status   text NOT NULL DEFAULT 'pending'
                     CHECK (summary_status IN ('pending', 'ready', 'failed', 'skipped')),
    -- Latest Gemini session-resumption handle, so another instance can continue the call.
    resume_handle    text,
    model            text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX calls_owner_started_idx ON calls (owner_id, started_at DESC);
CREATE INDEX calls_member_idx ON calls (family_member_id);
CREATE INDEX calls_in_progress_idx ON calls (updated_at) WHERE status = 'in_progress';
