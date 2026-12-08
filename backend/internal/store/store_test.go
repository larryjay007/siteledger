package store

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// testPool connects to the TEST database and wipes it. These tests need a real
// PostgreSQL: mocking SQL would prove nothing about the SQL.
//
// They are skipped when DATABASE_URL_TEST is not set, and they refuse to run against any
// database whose name does not end in "_test", because they delete data.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("DATABASE_URL_TEST")
	if raw == "" {
		// GitHub Actions (and most CI systems) set CI=true. There, a missing database means
		// the workflow is misconfigured, and skipping would let the tests "pass" while
		// proving nothing: Go reports a package whose tests were all skipped as "ok".
		if os.Getenv("CI") != "" {
			t.Fatal("DATABASE_URL_TEST is not set in CI: the database tests must run there, not be skipped")
		}
		t.Skip("DATABASE_URL_TEST is not set; skipping the database tests")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("DATABASE_URL_TEST is not a valid URL")
	}
	if !strings.HasSuffix(strings.TrimPrefix(parsed.Path, "/"), "_test") {
		t.Fatalf("refusing to run: the database name must end in _test, because these tests delete data")
	}

	ctx := context.Background()
	pool, err := Connect(ctx, raw)
	if err != nil {
		t.Fatalf("connecting to the test database: %v", err)
	}
	t.Cleanup(pool.Close)

	// Start from nothing: drop everything, then migrate from scratch. This also proves the
	// migrations build the schema from an empty database.
	if _, err := pool.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatalf("resetting the test schema: %v", err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("migrating: %v", err)
	}
	return pool
}

func TestMigrateIsRepeatable(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	// testPool already migrated once. Running again must change nothing and not fail.
	if err := Migrate(ctx, pool); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	var applied int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM schema_migrations").Scan(&applied); err != nil {
		t.Fatal(err)
	}
	files, err := listMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if applied != len(files) {
		t.Errorf("schema_migrations has %d rows, want one per migration file (%d)", applied, len(files))
	}
}

func TestCreateAndGetProject(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()

	created, err := s.CreateProject(ctx, "Lekki Phase 2", "Four blocks of flats")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if created.ID == "" || created.Name != "Lekki Phase 2" || created.Description != "Four blocks of flats" {
		t.Errorf("unexpected project: %+v", created)
	}
	if created.CreatedAt.IsZero() {
		t.Error("CreatedAt was not set by the database")
	}

	got, err := s.GetProject(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.ID != created.ID || got.Name != created.Name {
		t.Errorf("got %+v, want %+v", got, created)
	}
}

func TestListProjectsNewestFirstAndNeverNil(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()

	empty, err := s.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("an empty list must be a non-nil empty slice (so JSON is []), got %#v", empty)
	}

	for _, name := range []string{"First", "Second", "Third"} {
		if _, err := s.CreateProject(ctx, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.ListProjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(list))
	for i, p := range list {
		names[i] = p.Name
	}
	if strings.Join(names, ",") != "Third,Second,First" {
		t.Errorf("order = %v, want newest first (Third, Second, First)", names)
	}
}

func TestGetProjectMissingOrMalformedIDIsNotFound(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()

	for _, id := range []string{
		"00000000-0000-0000-0000-000000000000", // valid UUID, no such row
		"not-a-uuid",                           // malformed
		"",                                     // empty
		"1; DROP TABLE projects",               // hostile text must be treated as data
	} {
		if _, err := s.GetProject(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("GetProject(%q) error = %v, want ErrNotFound", id, err)
		}
	}

	// The hostile id above must not have dropped anything.
	if _, err := s.CreateProject(ctx, "Still here", ""); err != nil {
		t.Errorf("the projects table should still work: %v", err)
	}
}

func TestDatabaseRefusesWhatTheAPIShouldHaveCaught(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()

	// The database is the last line of defence. Blank and oversized names must be refused
	// even when something skips the API's own checks.
	if _, err := s.CreateProject(ctx, "   ", ""); err == nil {
		t.Error("a blank name was accepted by the database")
	}
	if _, err := s.CreateProject(ctx, strings.Repeat("x", 121), ""); err == nil {
		t.Error("a 121-character name was accepted by the database")
	}
	if _, err := s.CreateProject(ctx, "ok", strings.Repeat("y", 2001)); err == nil {
		t.Error("a 2001-character description was accepted by the database")
	}
}
