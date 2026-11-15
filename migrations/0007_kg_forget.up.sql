-- Knowledge-graph memory, part 4: letting a parent make the app forget.

-- Things a parent asked to forget. Extraction skips an entity whose (label, key)
-- is listed, so it is not learned again from later conversations. A forgotten
-- node's aliases are listed too, so its known variants do not come back as new nodes.
CREATE TABLE kg_suppressions (
    family_member_id uuid NOT NULL REFERENCES family_members (id) ON DELETE CASCADE,
    label            text NOT NULL,
    canonical_key    text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (family_member_id, label, canonical_key)
);

-- When a parent cleared a child's whole memory. Calls that started before this
-- are not analysed (again), so clearing does not just refill from old calls.
CREATE TABLE kg_memory_state (
    family_member_id uuid PRIMARY KEY REFERENCES family_members (id) ON DELETE CASCADE,
    cleared_at       timestamptz,
    updated_at       timestamptz NOT NULL DEFAULT now()
);
