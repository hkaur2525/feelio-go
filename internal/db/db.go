// Package db provides the pgx connection pool and migration runner.
package db

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options configure Connect.
type Options struct {
	URL string
	// SimpleProtocol must be true for pgbouncer/Neon pooled endpoints, which
	// do not support prepared statements in transaction pooling mode.
	SimpleProtocol bool
	MaxConns       int32
	// ConnectTimeout bounds the total time spent retrying (Neon autosuspend cold starts).
	ConnectTimeout time.Duration
}

// Connect creates a pool and verifies connectivity, retrying with backoff so a
// suspended Neon compute has time to wake up.
func Connect(ctx context.Context, log *slog.Logger, o Options) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(o.URL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	if o.SimpleProtocol {
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
	if o.MaxConns > 0 {
		cfg.MaxConns = o.MaxConns
	} else {
		cfg.MaxConns = 10
	}
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.HealthCheckPeriod = time.Minute

	timeout := o.ConnectTimeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)

	var lastErr error
	for attempt, backoff := 1, 500*time.Millisecond; ; attempt++ {
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err == nil {
			pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err = pool.Ping(pingCtx)
			cancel()
			if err == nil {
				return pool, nil
			}
			pool.Close()
		}
		lastErr = err
		if time.Now().Add(backoff).After(deadline) || ctx.Err() != nil {
			return nil, fmt.Errorf("connect to database after %d attempts: %w", attempt, lastErr)
		}
		log.Warn("database not ready, retrying", "attempt", attempt, "error", err)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if backoff < 4*time.Second {
			backoff *= 2
		}
	}
}
