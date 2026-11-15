-- name: CreateUser :one
INSERT INTO users (email, password_hash, name)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: UpdateUserProfile :one
UPDATE users
SET name = $2, phone = $3, country = $4, address = $5, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: UpdateUserPassword :exec
-- Changing the password revokes every issued token by bumping token_version.
UPDATE users
SET password_hash = $2, token_version = token_version + 1, updated_at = now()
WHERE id = $1;

-- name: BumpTokenVersion :exec
UPDATE users SET token_version = token_version + 1, updated_at = now() WHERE id = $1;

-- name: SetCallConsent :exec
UPDATE users SET call_consent_at = now(), updated_at = now() WHERE id = $1 AND call_consent_at IS NULL;
