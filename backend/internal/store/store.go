// Package store holds everything that talks to PostgreSQL: the connection, the schema
// migrations and the queries. Nothing outside this package writes SQL.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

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

// Connect opens a pool of database connections and checks that the database answers.
//
// A pool matters because a web server handles many requests at once. Opening a fresh
// connection for each one is slow, and PostgreSQL limits how many it will accept.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("opening the database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("reaching the database: %w", err)
	}
	return pool, nil
}

// Ping reports whether the database is reachable. The health endpoint uses it.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}
