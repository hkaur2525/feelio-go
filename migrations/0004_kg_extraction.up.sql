-- Knowledge-graph memory, part 1: pgvector and the extraction audit trail.
--
-- On Google Cloud SQL, `CREATE EXTENSION vector` works for the default
-- cloudsqlsuperuser role; the instance must run pgvector >= 0.5 for HNSW
-- (>= 0.8 for iterative index scans, which the entity resolver uses).
CREATE EXTENSION IF NOT EXISTS vector;

-- One row per extraction attempt for a call. A call may be extracted again
-- (new prompt, better model); the graph rows of the latest completed run win.
CREATE TABLE extraction_runs (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    call_id               uuid NOT NULL REFERENCES calls (id) ON DELETE CASCADE,
    family_member_id      uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    pipeline_version      text NOT NULL,
    claim_model           text NOT NULL DEFAULT '',
    graph_model           text NOT NULL DEFAULT '',
    claim_prompt_version  text NOT NULL DEFAULT '',
    graph_prompt_version  text NOT NULL DEFAULT '',
    embedding_model       text NOT NULL DEFAULT '',
    status                text NOT NULL DEFAULT 'running'
                          CHECK (status IN ('running', 'completed', 'failed')),
    -- Short, transcript-free description of why a run failed.
    error                 text,
    claim_count           integer NOT NULL DEFAULT 0,
    entity_count          integer NOT NULL DEFAULT 0,
    edge_count            integer NOT NULL DEFAULT 0,
    prompt_tokens         integer NOT NULL DEFAULT 0,
    completion_tokens     integer NOT NULL DEFAULT 0,
    started_at            timestamptz NOT NULL DEFAULT now(),
    finished_at           timestamptz
);

CREATE INDEX extraction_runs_call_idx ON extraction_runs (call_id, started_at DESC);
CREATE INDEX extraction_runs_member_idx ON extraction_runs (family_member_id, started_at DESC);

-- The analytical claim layer (extraction call 1): what the call said, with short
-- quotes as evidence. The graph is a projection of these claims.
CREATE TABLE kg_claims (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    extraction_run_id uuid NOT NULL REFERENCES extraction_runs (id) ON DELETE CASCADE,
    call_id           uuid NOT NULL REFERENCES calls (id) ON DELETE CASCADE,
    family_member_id  uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    -- Run-local id ("c1", "c2", ...) that graph edges refer to.
    claim_key         text NOT NULL,
    claim_text        text NOT NULL,
    -- stated: the child said it. observed: clear from what they said or did.
    -- inferred: an interpretation. Inferred claims never reach the agent's memory.
    inference_level   text NOT NULL CHECK (inference_level IN ('stated', 'observed', 'inferred')),
    confidence        numeric(4, 3) NOT NULL CHECK (confidence >= 0 AND confidence <= 1),
    priority_rank     integer NOT NULL CHECK (priority_rank >= 1),
    -- [{"quote": "...", "role": "supports|context"}], quotes kept short.
    evidence          jsonb NOT NULL DEFAULT '[]'::jsonb,
    status            text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'superseded')),
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (extraction_run_id, claim_key)
);

CREATE INDEX kg_claims_call_idx ON kg_claims (call_id) WHERE status = 'active';
CREATE INDEX kg_claims_member_idx ON kg_claims (family_member_id, created_at DESC);
