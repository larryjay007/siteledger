package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// The SQL files are compiled into the program, so the server carries its own schema and
// needs no files on disk when it is deployed.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationLockID is an arbitrary number that identifies "someone is migrating" to
// PostgreSQL's advisory lock. Two servers starting at once take turns instead of both
// trying to create the same table.
const migrationLockID = 7243001

// Migrate brings the database schema up to date.
//
// Each file in migrations/ is named NNNN_description.sql. A file runs once, inside a
// transaction, and its number is recorded in schema_migrations. If a file fails, nothing
// from it is kept. Files that already ran are skipped, so Migrate is safe to call on every
// start. Never edit a file that has been applied: add a new one.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	if _, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    integer     PRIMARY KEY,
			name       text        NOT NULL,
			applied_at timestamptz NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("creating schema_migrations: %w", err)
	}

	files, err := listMigrations()
	if err != nil {
		return err
	}
	for _, m := range files {
		if err := applyMigration(ctx, pool, m); err != nil {
			return fmt.Errorf("migration %s: %w", m.name, err)
		}
	}
	return nil
}

type migration struct {
	version int
	name    string // the file name, for example 0001_projects.sql
}

// listMigrations returns the embedded files in numeric order and rejects any file whose
// name does not start with a number.
func listMigrations() ([]migration, error) {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("reading embedded migrations: %w", err)
	}
	var list []migration
	for _, entry := range entries {
		prefix, _, _ := strings.Cut(entry.Name(), "_")
		version, err := strconv.Atoi(prefix)
		if err != nil {
			return nil, fmt.Errorf("migration file %q must start with a number and an underscore", entry.Name())
		}
		list = append(list, migration{version: version, name: entry.Name()})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].version < list[j].version })
	return list, nil
}

func applyMigration(ctx context.Context, pool *pgxpool.Pool, m migration) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	// Rollback after a successful Commit does nothing, so this is a safe way to guarantee
	// the transaction is closed on every path out of the function.
	defer tx.Rollback(ctx)

	// Held until this transaction ends. Blocks a second migrator until we are done.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLockID); err != nil {
		return err
	}

	var applied bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", m.version).Scan(&applied); err != nil {
		return err
	}
	if applied {
		return nil
	}

	sql, err := migrationFiles.ReadFile("migrations/" + m.name)
	if err != nil {
		return err
	}
	// With no arguments, pgx sends the text as-is, so a file may hold several statements.
	if _, err := tx.Exec(ctx, string(sql)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)", m.version, m.name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
