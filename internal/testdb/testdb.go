// Package testdb provides a real PostgreSQL for integration tests.
//
// Resolution order:
//  1. TEST_DATABASE_URL: use that database (e.g. a disposable Neon branch). Its
//     public schema is wiped and re-migrated for each test that calls New.
//  2. Otherwise a local embedded PostgreSQL is downloaded once (cached under
//     ~/.embedded-postgres-go) and started for the test binary.
//
// Set FEELIO_SKIP_DB_TESTS=1 to skip database tests entirely.
package testdb

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"testing"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hkaur2525/feelio/internal/db"
	"github.com/hkaur2525/feelio/migrations"
)

var (
	once    sync.Once
	baseURL string
	initErr error

	pgMu  sync.Mutex
	pg    *embeddedpostgres.EmbeddedPostgres
	pgDir string
)

// Run is for TestMain in every package that uses this package. It runs the
// tests, then stops the embedded PostgreSQL and removes its files. Without it the
// database process would outlive the test binary.
//
//	func TestMain(m *testing.M) { os.Exit(testdb.Run(m)) }
func Run(m *testing.M) int {
	code := m.Run()
	pgMu.Lock()
	defer pgMu.Unlock()
	if pg != nil {
		_ = pg.Stop()
		_ = os.RemoveAll(pgDir)
		_ = os.RemoveAll(pgDir + "-run")
	}
	return code
}

func freePort() (uint32, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return uint32(l.Addr().(*net.TCPAddr).Port), nil
}

func start() (string, error) {
	if u := os.Getenv("TEST_DATABASE_URL"); u != "" {
		return u, nil
	}
	port, err := freePort()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "feelio-pg-*")
	if err != nil {
		return "", err
	}
	db := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Port(port).
		DataPath(dir).
		RuntimePath(dir + "-run").
		Logger(io.Discard))
	if err := db.Start(); err != nil {
		return "", fmt.Errorf("start embedded postgres: %w", err)
	}
	pgMu.Lock()
	pg, pgDir = db, dir
	pgMu.Unlock()
	return fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:%d/postgres?sslmode=disable", port), nil
}

// New returns a pool to a freshly migrated database. It resets the public schema
// first, so tests using it must not run in parallel with each other (package-level
// tests run sequentially by default).
//
// All migrations are applied when the database offers the pgvector extension;
// otherwise (the embedded PostgreSQL has none) only the core ones up to
// migrations.CoreVersion, which is all the non-graph tests need. Tests that need
// the knowledge-graph tables must call NewKG instead.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, _ := open(t, false)
	return pool
}

// NewKG is like New but always applies every migration. It skips the test when
// the database has no pgvector extension. Point TEST_DATABASE_URL at a Postgres
// with pgvector (for example the pgvector/pgvector Docker image) to run these.
func NewKG(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, ok := open(t, true)
	if !ok {
		t.Skip("knowledge-graph tests need pgvector: set TEST_DATABASE_URL to a Postgres with the vector extension")
	}
	return pool
}

// open resets the schema and migrates. ok reports whether the full schema was applied.
func open(t *testing.T, needVector bool) (pool *pgxpool.Pool, ok bool) {
	t.Helper()
	if os.Getenv("FEELIO_SKIP_DB_TESTS") == "1" {
		t.Skip("FEELIO_SKIP_DB_TESTS=1")
	}
	once.Do(func() { baseURL, initErr = start() })
	if initErr != nil {
		t.Skipf("no test database available: %v", initErr)
	}
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool, err := db.Connect(ctx, log, db.Options{URL: baseURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var hasVector bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector')`).Scan(&hasVector); err != nil {
		t.Fatalf("check pgvector: %v", err)
	}
	if needVector && !hasVector {
		return pool, false
	}

	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("reset schema: %v", err)
	}
	mg, err := db.NewMigrator(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer mg.Close()
	if hasVector {
		err = mg.Up()
	} else {
		err = mg.UpTo(migrations.CoreVersion)
	}
	if err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	return pool, hasVector
}

// URL returns the base DSN (valid after New has been called).
func URL() string { return baseURL }
