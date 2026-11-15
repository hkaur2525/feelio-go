package db

import (
	"errors"
	"fmt"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers the pgx5 driver
	"github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/hkaur2525/feelio/migrations"
)

// Migrator wraps golang-migrate with the embedded migration files.
type Migrator struct{ m *migrate.Migrate }

// NewMigrator opens a migrator. url must be the direct (non-pooled) DSN.
func NewMigrator(url string) (*Migrator, error) {
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("load migrations: %w", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, toPgx5URL(url))
	if err != nil {
		return nil, fmt.Errorf("open migrator: %w", err)
	}
	return &Migrator{m: m}, nil
}

// Close releases the source and database connections.
func (mg *Migrator) Close() error {
	srcErr, dbErr := mg.m.Close()
	return errors.Join(srcErr, dbErr)
}

// Up applies all pending migrations. It is not an error if there are none.
func (mg *Migrator) Up() error { return ignoreNoChange(mg.m.Up()) }

// UpTo applies pending migrations up to and including version v. It is not an
// error if the database is already at or past v.
func (mg *Migrator) UpTo(v uint) error { return ignoreNoChange(mg.m.Migrate(v)) }

// Down reverts the last n migrations.
func (mg *Migrator) Down(n int) error {
	if n < 1 {
		return errors.New("down requires n >= 1")
	}
	return ignoreNoChange(mg.m.Steps(-n))
}

// Version returns the current version and dirty flag (0, false when none applied).
func (mg *Migrator) Version() (uint, bool, error) {
	v, dirty, err := mg.m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return 0, false, nil
	}
	return v, dirty, err
}

// Force sets the version without running migrations (to recover from a dirty state).
func (mg *Migrator) Force(v int) error { return mg.m.Force(v) }

func ignoreNoChange(err error) error {
	if errors.Is(err, migrate.ErrNoChange) {
		return nil
	}
	return err
}

// toPgx5URL rewrites postgres:// and postgresql:// to the pgx5:// scheme used by
// golang-migrate's pgx v5 driver.
func toPgx5URL(url string) string {
	for _, p := range []string{"postgresql://", "postgres://"} {
		if strings.HasPrefix(url, p) {
			return "pgx5://" + strings.TrimPrefix(url, p)
		}
	}
	return url
}
