-- name: CreateFamilyMember :one
INSERT INTO family_members (owner_id, name, date_of_birth, profile, interests, psychological_profile, social_needs)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: ListFamilyMembers :many
SELECT * FROM family_members WHERE owner_id = $1 ORDER BY created_at, id;

-- name: GetFamilyMember :one
SELECT * FROM family_members WHERE id = $1 AND owner_id = $2;

-- name: UpdateFamilyMember :one
UPDATE family_members
SET name = $3, date_of_birth = $4, profile = $5, interests = $6,
    psychological_profile = $7, social_needs = $8, updated_at = now()
WHERE id = $1 AND owner_id = $2
RETURNING *;

-- name: DeleteFamilyMember :execrows
DELETE FROM family_members WHERE id = $1 AND owner_id = $2;

-- name: CountFamilyMembers :one
SELECT count(*) FROM family_members WHERE owner_id = $1;
