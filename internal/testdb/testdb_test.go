package testdb

import (
	"context"
	"testing"

	"github.com/hkaur2525/feelio/internal/db"
	"github.com/hkaur2525/feelio/migrations"
)

// Migrations must apply, revert and re-apply cleanly (up -> down -> up). Every
// migration is covered when the database has pgvector; otherwise (the embedded
// PostgreSQL) only the core ones, which is all New applied.
func TestMigrateRoundTrip(t *testing.T) {
	pool := New(t) // already migrated up
	ctx := context.Background()

	var hasVector bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector')`).Scan(&hasVector); err != nil {
		t.Fatal(err)
	}
	up := func(mg *db.Migrator) error {
		if hasVector {
			return mg.Up()
		}
		return mg.UpTo(migrations.CoreVersion)
	}

	mg, err := db.NewMigrator(URL())
	if err != nil {
		t.Fatal(err)
	}
	defer mg.Close()

	v, dirty, err := mg.Version()
	if err != nil || dirty || v == 0 {
		t.Fatalf("after up: v=%d dirty=%v err=%v", v, dirty, err)
	}
	if err := up(mg); err != nil {
		t.Fatalf("second up must be a no-op: %v", err)
	}
	if !hasVector && v != migrations.CoreVersion {
		t.Fatalf("without pgvector the schema should stop at version %d, got %d", migrations.CoreVersion, v)
	}

	// Revert every migration, one at a time, then re-apply all of them.
	for i := v; i > 0; i-- {
		if err := mg.Down(1); err != nil {
			t.Fatalf("down step (version %d): %v", i, err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='public' AND table_name='users'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("users table should be gone after full down: n=%d err=%v", n, err)
	}
	if err := up(mg); err != nil {
		t.Fatalf("re-up: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		t.Fatalf("users table missing after re-up: %v", err)
	}
}
