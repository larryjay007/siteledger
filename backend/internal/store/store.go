// Package store holds everything that talks to PostgreSQL: the connection, the schema
// migrations and the queries. Nothing outside this package writes SQL.
package store

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound means the requested row does not exist. Callers compare against it with
// errors.Is and turn it into a "404 Not Found".
var ErrNotFound = errors.New("not found")

// Store is the handle the rest of the program uses to read and write data.
type Store struct {
	pool *pgxpool.Pool
}

// New wraps an open connection pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// poolConfig turns a connection URL into pool settings suited to a hosted database.
//
// Two things matter on Supabase's free plan:
//   - Its poolers allow few connections, so the pool is kept small unless the URL says otherwise
//     (pool_max_conns=...).
//   - Its "transaction pooler" (port 6543) shares server connections between clients and does not
//     support prepared statements, which pgx uses by default. On that port the simple protocol is used,
//     which sends each statement whole. The "session pooler" (5432) and a direct connection need no
//     change. This program only uses transaction-scoped advisory locks, which work in both modes.
func poolConfig(databaseURL string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		// The parse error can quote the URL, which holds the password: say only what is wrong.
		return nil, errors.New("DATABASE_URL is not a valid PostgreSQL connection string")
	}
	if !strings.Contains(databaseURL, "pool_max_conns") {
		cfg.MaxConns = 5
	}
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = time.Minute
	if u, err := url.Parse(databaseURL); err == nil && u.Port() == "6543" {
		cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
	return cfg, nil
}

// Connect opens a pool of database connections and checks that the database answers.
//
// A pool matters because a web server handles many requests at once. Opening a fresh
// connection for each one is slow, and PostgreSQL limits how many it will accept.
func Connect(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := poolConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("opening the database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("reaching the database: %w", err)
	}
	return pool, nil
}

// ConnectWithRetry is Connect for starting up on a hosted platform: the database may be waking
// from a pause or still starting, so a few early failures are normal. It gives up when ctx ends or
// after the attempts are used.
func ConnectWithRetry(ctx context.Context, databaseURL string, attempts int, wait time.Duration, logf func(string, ...any)) (*pgxpool.Pool, error) {
	if _, err := poolConfig(databaseURL); err != nil {
		return nil, err // a malformed URL never improves by waiting
	}
	var err error
	for i := 1; i <= attempts; i++ {
		var pool *pgxpool.Pool
		if pool, err = Connect(ctx, databaseURL); err == nil {
			return pool, nil
		}
		if i == attempts || ctx.Err() != nil {
			break
		}
		logf("database not reachable yet (attempt %d of %d): %v; retrying in %s", i, attempts, err, wait)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, err
}

// Ping reports whether the database is reachable. The health endpoint uses it.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}
