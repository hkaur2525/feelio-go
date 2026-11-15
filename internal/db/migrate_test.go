package db

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/hkaur2525/feelio/migrations"
)

// Every migration must ship both directions.
func TestMigrationsHaveUpAndDown(t *testing.T) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	ups, downs := map[string]bool{}, map[string]bool{}
	for _, e := range entries {
		switch {
		case strings.HasSuffix(e.Name(), ".up.sql"):
			ups[strings.TrimSuffix(e.Name(), ".up.sql")] = true
		case strings.HasSuffix(e.Name(), ".down.sql"):
			downs[strings.TrimSuffix(e.Name(), ".down.sql")] = true
		}
	}
	if len(ups) == 0 {
		t.Fatal("no migrations found")
	}
	for n := range ups {
		if !downs[n] {
			t.Errorf("migration %s has no down file", n)
		}
	}
	for n := range downs {
		if !ups[n] {
			t.Errorf("migration %s has no up file", n)
		}
	}
}

func TestToPgx5URL(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://u:p@h/db?sslmode=require":   "pgx5://u:p@h/db?sslmode=require",
		"postgresql://u:p@h/db?sslmode=require": "pgx5://u:p@h/db?sslmode=require",
		"pgx5://already":                        "pgx5://already",
	} {
		if got := toPgx5URL(in); got != want {
			t.Errorf("toPgx5URL(%q) = %q, want %q", in, got, want)
		}
	}
}
