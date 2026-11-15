// Package kgtest has helpers for tests that need rows in users, family_members,
// calls and extraction_runs. It is imported only from tests.
package kgtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Member is a seeded parent account and child.
type Member struct {
	OwnerID uuid.UUID
	ID      uuid.UUID
	Name    string
}

// NewMember inserts a user and one family member (a 10-year-old) and returns them.
func NewMember(t testing.TB, pool *pgxpool.Pool, name string) Member {
	t.Helper()
	ctx := context.Background()
	m := Member{Name: name}
	email := fmt.Sprintf("parent-%s@example.test", uuid.NewString())
	if err := pool.QueryRow(ctx,
		`INSERT INTO users (email, password_hash, name) VALUES ($1, 'x', 'Parent') RETURNING id`, email).Scan(&m.OwnerID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	dob := time.Now().AddDate(-10, 0, 0)
	if err := pool.QueryRow(ctx,
		`INSERT INTO family_members (owner_id, name, date_of_birth) VALUES ($1, $2, $3) RETURNING id`,
		m.OwnerID, name, dob).Scan(&m.ID); err != nil {
		t.Fatalf("seed family member: %v", err)
	}
	return m
}

// NewMemberFor adds another child under an existing owner.
func NewMemberFor(t testing.TB, pool *pgxpool.Pool, ownerID uuid.UUID, name string) Member {
	t.Helper()
	m := Member{OwnerID: ownerID, Name: name}
	if err := pool.QueryRow(context.Background(),
		`INSERT INTO family_members (owner_id, name, date_of_birth) VALUES ($1, $2, $3) RETURNING id`,
		ownerID, name, time.Now().AddDate(-9, 0, 0)).Scan(&m.ID); err != nil {
		t.Fatalf("seed family member: %v", err)
	}
	return m
}

// NewCall inserts a completed call that started at startedAt with the given
// transcript JSON (use "[]" for none).
func NewCall(t testing.TB, pool *pgxpool.Pool, m Member, startedAt time.Time, transcriptJSON string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(context.Background(), `
INSERT INTO calls (owner_id, family_member_id, status, started_at, ended_at, duration_seconds, transcript, summary_status, model)
VALUES ($1, $2, 'completed', $3, $3 + interval '5 minutes', 300, $4::jsonb, 'ready', 'test-model')
RETURNING id`, m.OwnerID, m.ID, startedAt, transcriptJSON).Scan(&id)
	if err != nil {
		t.Fatalf("seed call: %v", err)
	}
	return id
}

// NewRun inserts a completed extraction run for a call.
func NewRun(t testing.TB, pool *pgxpool.Pool, m Member, callID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := pool.QueryRow(context.Background(), `
INSERT INTO extraction_runs (call_id, family_member_id, pipeline_version, status, finished_at)
VALUES ($1, $2, 'test/v1', 'completed', now()) RETURNING id`, callID, m.ID).Scan(&id)
	if err != nil {
		t.Fatalf("seed run: %v", err)
	}
	return id
}
