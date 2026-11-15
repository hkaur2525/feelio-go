-- Knowledge-graph memory, part 2: the multi-tenant temporal graph.
--
-- Every row carries family_member_id. Edges reference nodes through a composite
-- foreign key that includes family_member_id, so an edge can never join two
-- different children's nodes. Deleting a family member deletes their whole graph.
--
-- The label and relation lists below mirror internal/memory/kg/ontology.go; a test keeps
-- them in sync.

-- Current state of each entity. Counters are derived from the mention log.
CREATE TABLE kg_nodes (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    family_member_id  uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    label             text NOT NULL
                      CHECK (label IN ('SELF', 'PERSON', 'PLACE', 'ACTIVITY', 'EMOTION', 'SITUATION',
                                       'TRIGGER', 'COPING_STRATEGY', 'NEED', 'THEME')),
    -- Normalised identity within (member, label), for example "sam" or "lunch_room".
    canonical_key     text NOT NULL,
    name              text NOT NULL,
    description       text NOT NULL DEFAULT '',
    -- 768 dimensions: fixed here, changing it needs a migration and a re-embed.
    -- NULL for closed-taxonomy labels, which are resolved by key only.
    embedding         vector(768),
    -- Vectors from different models are not comparable; the resolver filters on this.
    embedding_model   text,
    total_mentions    integer NOT NULL DEFAULT 0,
    distinct_sessions integer NOT NULL DEFAULT 0,
    first_seen        timestamptz NOT NULL,
    last_seen         timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (family_member_id, label, canonical_key),
    -- Target of the tenant-safe composite foreign keys below.
    UNIQUE (id, family_member_id),
    CHECK ((embedding IS NULL) = (embedding_model IS NULL))
);

CREATE INDEX kg_nodes_member_label_idx ON kg_nodes (family_member_id, label);
CREATE INDEX kg_nodes_member_last_seen_idx ON kg_nodes (family_member_id, last_seen DESC);
-- Approximate nearest-neighbour search for entity resolution. The resolver also
-- filters by member, label and model, so it enables pgvector's iterative scan
-- (SET LOCAL hnsw.iterative_scan = relaxed_order) to avoid a filtered scan
-- returning too few rows.
CREATE INDEX kg_nodes_embedding_hnsw ON kg_nodes
    USING hnsw (embedding vector_cosine_ops) WITH (m = 16, ef_construction = 64);

-- Names a node has been seen under ("Sammy" -> Sam). Resolves repeat mentions
-- by exact match without another embedding lookup.
CREATE TABLE kg_node_aliases (
    family_member_id uuid NOT NULL,
    label            text NOT NULL,
    alias_key        text NOT NULL,
    node_id          uuid NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (family_member_id, label, alias_key),
    FOREIGN KEY (node_id, family_member_id) REFERENCES kg_nodes (id, family_member_id) ON DELETE CASCADE
);

CREATE INDEX kg_node_aliases_node_idx ON kg_node_aliases (node_id);

-- Current state of each relationship.
CREATE TABLE kg_edges (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    family_member_id   uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    source_id          uuid NOT NULL,
    target_id          uuid NOT NULL,
    relation           text NOT NULL
                       CHECK (relation IN ('FEELS_ABOUT', 'EXPERIENCES', 'TRIGGERED_BY', 'CONFLICT_WITH',
                                           'ENJOYS', 'DISLIKES', 'COPES_WITH', 'WORRIES_ABOUT', 'SUPPORTED_BY',
                                           'HAS_NEED', 'INVOLVES', 'HAPPENED_AT', 'HELPS_WITH')),
    total_occurrences  integer NOT NULL DEFAULT 0,
    distinct_sessions  integer NOT NULL DEFAULT 0,
    first_seen         timestamptz NOT NULL,
    last_seen          timestamptz NOT NULL,
    is_active          boolean NOT NULL DEFAULT true,
    -- The strongest framing seen across sessions: stated > observed > inferred.
    inference_level    text NOT NULL CHECK (inference_level IN ('stated', 'observed', 'inferred')),
    confidence         numeric(4, 3) CHECK (confidence >= 0 AND confidence <= 1),
    properties         jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (family_member_id, source_id, target_id, relation),
    UNIQUE (id, family_member_id),
    FOREIGN KEY (source_id, family_member_id) REFERENCES kg_nodes (id, family_member_id) ON DELETE CASCADE,
    FOREIGN KEY (target_id, family_member_id) REFERENCES kg_nodes (id, family_member_id) ON DELETE CASCADE,
    CHECK (source_id <> target_id)
);

CREATE INDEX kg_edges_source_idx ON kg_edges (family_member_id, source_id) WHERE is_active;
CREATE INDEX kg_edges_target_idx ON kg_edges (family_member_id, target_id) WHERE is_active;
CREATE INDEX kg_edges_member_last_seen_idx ON kg_edges (family_member_id, last_seen DESC);

-- Append-only history, one row per entity per call. The unique (entity, call)
-- constraint makes distinct_sessions exact and re-extraction idempotent: a re-run
-- deletes the call's rows and writes them again. mentioned_at is the call's start.
CREATE TABLE kg_node_mentions_log (
    id                bigserial PRIMARY KEY,
    family_member_id  uuid NOT NULL,
    node_id           uuid NOT NULL,
    call_id           uuid NOT NULL REFERENCES calls (id) ON DELETE CASCADE,
    extraction_run_id uuid NOT NULL REFERENCES extraction_runs (id) ON DELETE CASCADE,
    mentioned_at      timestamptz NOT NULL,
    count_in_call     integer NOT NULL DEFAULT 1 CHECK (count_in_call >= 1),
    FOREIGN KEY (node_id, family_member_id) REFERENCES kg_nodes (id, family_member_id) ON DELETE CASCADE,
    UNIQUE (node_id, call_id)
);

CREATE INDEX kg_node_mentions_member_time_idx ON kg_node_mentions_log (family_member_id, mentioned_at DESC);
CREATE INDEX kg_node_mentions_node_time_idx ON kg_node_mentions_log (node_id, mentioned_at DESC);
CREATE INDEX kg_node_mentions_call_idx ON kg_node_mentions_log (call_id);

CREATE TABLE kg_edge_mentions_log (
    id                bigserial PRIMARY KEY,
    family_member_id  uuid NOT NULL,
    edge_id           uuid NOT NULL,
    call_id           uuid NOT NULL REFERENCES calls (id) ON DELETE CASCADE,
    extraction_run_id uuid NOT NULL REFERENCES extraction_runs (id) ON DELETE CASCADE,
    mentioned_at      timestamptz NOT NULL,
    count_in_call     integer NOT NULL DEFAULT 1 CHECK (count_in_call >= 1),
    -- A short quote supporting the edge. Cleared by the retention setting.
    evidence_snippet  text NOT NULL DEFAULT '',
    -- Run-local claim keys (kg_claims.claim_key) that justify this edge.
    claim_keys        text[] NOT NULL DEFAULT '{}',
    inference_level   text NOT NULL CHECK (inference_level IN ('stated', 'observed', 'inferred')),
    confidence        numeric(4, 3) CHECK (confidence >= 0 AND confidence <= 1),
    FOREIGN KEY (edge_id, family_member_id) REFERENCES kg_edges (id, family_member_id) ON DELETE CASCADE,
    UNIQUE (edge_id, call_id)
);

CREATE INDEX kg_edge_mentions_member_time_idx ON kg_edge_mentions_log (family_member_id, mentioned_at DESC);
CREATE INDEX kg_edge_mentions_edge_time_idx ON kg_edge_mentions_log (edge_id, mentioned_at DESC);
CREATE INDEX kg_edge_mentions_call_idx ON kg_edge_mentions_log (call_id);
