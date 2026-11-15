package main

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/db"
)

// runMigrate implements `server migrate up | down [n] | version | force N`.
// It uses the direct (non-pooled) DSN because migrations rely on advisory locks.
func runMigrate(cfg *config.Config, args []string) error {
	url := cfg.MigrationURL()
	if url == "" {
		return errors.New("DATABASE_URL_DIRECT (or DATABASE_URL) is required for migrations")
	}
	if len(args) == 0 {
		return errors.New("usage: migrate up | down [n] | version | force N")
	}
	mg, err := db.NewMigrator(url)
	if err != nil {
		return err
	}
	defer mg.Close()

	switch args[0] {
	case "up":
		if err := mg.Up(); err != nil {
			return err
		}
	case "down":
		n := 1
		if len(args) > 1 {
			if n, err = strconv.Atoi(args[1]); err != nil {
				return fmt.Errorf("invalid step count %q", args[1])
			}
		}
		if err := mg.Down(n); err != nil {
			return err
		}
	case "force":
		if len(args) < 2 {
			return errors.New("usage: migrate force N")
		}
		v, err := strconv.Atoi(args[1])
		if err != nil {
			return fmt.Errorf("invalid version %q", args[1])
		}
		if err := mg.Force(v); err != nil {
			return err
		}
	case "version":
	default:
		return fmt.Errorf("unknown migrate command %q", args[0])
	}

	v, dirty, err := mg.Version()
	if err != nil {
		return err
	}
	fmt.Printf("migration version: %d (dirty=%v)\n", v, dirty)
	return nil
}
