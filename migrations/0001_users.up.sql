CREATE EXTENSION IF NOT EXISTS citext;

CREATE TABLE users (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email            citext NOT NULL UNIQUE,
    password_hash    text NOT NULL,
    name             text NOT NULL,
    phone            text,
    country          text,
    address          text,
    token_version    integer NOT NULL DEFAULT 0,
    call_consent_at  timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
