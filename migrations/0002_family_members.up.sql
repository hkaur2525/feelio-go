CREATE TABLE family_members (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id              uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name                  text NOT NULL,
    date_of_birth         date NOT NULL,
    -- Each JSONB section carries a "schema_version" and is validated against
    -- frontend/lib/profile-questions.json by the API.
    profile               jsonb NOT NULL DEFAULT '{}'::jsonb,
    interests             jsonb NOT NULL DEFAULT '{}'::jsonb,
    psychological_profile jsonb NOT NULL DEFAULT '{}'::jsonb,
    social_needs          jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX family_members_owner_idx ON family_members (owner_id, created_at);
