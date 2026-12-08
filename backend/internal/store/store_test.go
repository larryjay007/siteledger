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

func newDoc(projectID, stored, hash string) NewDocument {
	return NewDocument{
		ProjectID: projectID, OriginalFilename: "Invoice 3340.pdf", StoredName: stored,
		SHA256: hash, SizeBytes: 1234, MimeType: "application/pdf",
	}
}

func TestAddAndListDocuments(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "Lekki Phase 2", "")

	empty, err := s.ListDocuments(ctx, p.ID)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list = %#v, %v; want a non-nil empty slice", empty, err)
	}

	hashA := strings.Repeat("a", 64)
	d, err := s.AddDocument(ctx, newDoc(p.ID, "aaaaaaaaaaaaaaaa.pdf", hashA))
	if err != nil {
		t.Fatalf("AddDocument: %v", err)
	}
	if d.Status != "uploaded" || d.DocType != nil || d.PageCount != nil || d.DuplicateOf != nil {
		t.Errorf("a new document should be 'uploaded' with nothing filled in yet: %+v", d)
	}
	if d.UploadedAt.IsZero() || d.ID == "" {
		t.Errorf("id/time not set by the database: %+v", d)
	}

	got, err := s.GetDocument(ctx, p.ID, d.ID)
	if err != nil || got.ID != d.ID || got.StoredName != "aaaaaaaaaaaaaaaa.pdf" {
		t.Errorf("GetDocument = %+v, %v", got, err)
	}
	list, _ := s.ListDocuments(ctx, p.ID)
	if len(list) != 1 {
		t.Errorf("list has %d documents, want 1", len(list))
	}
}

func TestIdenticalFileIsFlaggedAsDuplicateNotRejected(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	other, _ := s.CreateProject(ctx, "Other", "")
	hash := strings.Repeat("b", 64)

	first, _ := s.AddDocument(ctx, newDoc(p.ID, "bbbbbbbbbbbbbbb1.pdf", hash))
	second, err := s.AddDocument(ctx, newDoc(p.ID, "bbbbbbbbbbbbbbb2.pdf", hash))
	if err != nil {
		t.Fatalf("a duplicate must be stored, not rejected: %v", err)
	}
	if second.DuplicateOf == nil || *second.DuplicateOf != first.ID {
		t.Errorf("DuplicateOf = %v, want %s", second.DuplicateOf, first.ID)
	}
	third, _ := s.AddDocument(ctx, newDoc(p.ID, "bbbbbbbbbbbbbbb3.pdf", hash))
	if third.DuplicateOf == nil || *third.DuplicateOf != first.ID {
		t.Errorf("a third copy should point at the first, got %v", third.DuplicateOf)
	}

	// The same file in a different project is not a duplicate: projects are separate.
	elsewhere, _ := s.AddDocument(ctx, newDoc(other.ID, "bbbbbbbbbbbbbbb4.pdf", hash))
	if elsewhere.DuplicateOf != nil {
		t.Errorf("a file in another project was flagged as a duplicate")
	}
}

func TestDocumentsAreScopedToTheirProject(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	a, _ := s.CreateProject(ctx, "A", "")
	b, _ := s.CreateProject(ctx, "B", "")
	d, _ := s.AddDocument(ctx, newDoc(a.ID, "cccccccccccccccc.pdf", strings.Repeat("c", 64)))

	if _, err := s.GetDocument(ctx, b.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a document was reachable through another project: %v", err)
	}
	for _, id := range []string{"not-a-uuid", "", "00000000-0000-0000-0000-000000000000"} {
		if _, err := s.GetDocument(ctx, a.ID, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("GetDocument(%q) = %v, want ErrNotFound", id, err)
		}
	}
	if _, err := s.AddDocument(ctx, newDoc("00000000-0000-0000-0000-000000000000", "dddddddddddddddd.pdf", strings.Repeat("d", 64))); !errors.Is(err, ErrNotFound) {
		t.Errorf("a document for a missing project: %v, want ErrNotFound", err)
	}
}

func TestDatabaseRefusesBadDocuments(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")

	bad := newDoc(p.ID, "eeeeeeeeeeeeeeee.pdf", "not-a-hash")
	if _, err := s.AddDocument(ctx, bad); err == nil {
		t.Error("a malformed hash was accepted")
	}
	zero := newDoc(p.ID, "eeeeeeeeeeeeeee2.pdf", strings.Repeat("e", 64))
	zero.SizeBytes = 0
	if _, err := s.AddDocument(ctx, zero); err == nil {
		t.Error("an empty file was accepted")
	}
	if _, err := pool.Exec(ctx, "UPDATE documents SET status = 'nonsense'"); err == nil {
		// no rows to update is also fine; add one and try again
		d, _ := s.AddDocument(ctx, newDoc(p.ID, "eeeeeeeeeeeeeee3.pdf", strings.Repeat("f", 64)))
		if _, err := pool.Exec(ctx, "UPDATE documents SET status = 'nonsense' WHERE id = $1::uuid", d.ID); err == nil {
			t.Error("an invalid status was accepted")
		}
	}
}

func TestDeletingAProjectDeletesItsDocuments(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	s.AddDocument(ctx, newDoc(p.ID, "9999999999999999.pdf", strings.Repeat("9", 64)))
	if _, err := pool.Exec(ctx, "DELETE FROM projects WHERE id = $1::uuid", p.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	pool.QueryRow(ctx, "SELECT count(*) FROM documents").Scan(&n)
	if n != 0 {
		t.Errorf("%d documents survived their project", n)
	}
}

func TestSaveAndReadPageText(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "1111111111111111.pdf", strings.Repeat("1", 64)))

	got, err := s.SaveDocumentText(ctx, d.ID, []string{"first page", "", "third — Ọlá"})
	if err != nil {
		t.Fatalf("SaveDocumentText: %v", err)
	}
	if got.PageCount == nil || *got.PageCount != 3 {
		t.Errorf("page count = %v, want 3", got.PageCount)
	}
	pages, err := s.ListPages(ctx, p.ID, d.ID)
	if err != nil || len(pages) != 3 {
		t.Fatalf("ListPages = %v, %v", pages, err)
	}
	if pages[0].PageNumber != 1 || pages[0].Text != "first page" || pages[1].Text != "" || pages[2].Text != "third — Ọlá" {
		t.Errorf("unexpected pages: %+v", pages)
	}

	// Reading again replaces the earlier text; it does not add to it.
	if _, err := s.SaveDocumentText(ctx, d.ID, []string{"only page"}); err != nil {
		t.Fatal(err)
	}
	pages, _ = s.ListPages(ctx, p.ID, d.ID)
	if len(pages) != 1 || pages[0].Text != "only page" {
		t.Errorf("a second reading should replace the first: %+v", pages)
	}
}

func TestPageTextIsScopedAndRefusesBadInput(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	a, _ := s.CreateProject(ctx, "A", "")
	b, _ := s.CreateProject(ctx, "B", "")
	d, _ := s.AddDocument(ctx, newDoc(a.ID, "2222222222222222.pdf", strings.Repeat("2", 64)))
	s.SaveDocumentText(ctx, d.ID, []string{"secret"})

	if pages, _ := s.ListPages(ctx, b.ID, d.ID); len(pages) != 0 {
		t.Error("page text was readable through another project")
	}
	if pages, err := s.ListPages(ctx, a.ID, "not-a-uuid"); err != nil || len(pages) != 0 {
		t.Errorf("a malformed id: %v, %v", pages, err)
	}
	if _, err := s.SaveDocumentText(ctx, "00000000-0000-0000-0000-000000000000", []string{"x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("text for a missing document: %v, want ErrNotFound", err)
	}
	// A failed save must leave the earlier text untouched: it is one transaction.
	if _, err := s.SaveDocumentText(ctx, d.ID, []string{"fine", "bad \x00 byte"}); err == nil {
		t.Error("PostgreSQL accepted a NUL byte; the cleaning in pdftext is what prevents this")
	}
	pages, _ := s.ListPages(ctx, a.ID, d.ID)
	if len(pages) != 1 || pages[0].Text != "secret" {
		t.Errorf("a failed save changed the stored text: %+v", pages)
	}
}

func TestMarkDocumentFailed(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "3333333333333333.pdf", strings.Repeat("3", 64)))

	got, err := s.MarkDocumentFailed(ctx, d.ID, "This PDF has no readable text.")
	if err != nil || got.Status != "failed" || got.StatusMessage != "This PDF has no readable text." {
		t.Errorf("MarkDocumentFailed = %+v, %v", got, err)
	}
	if _, err := s.MarkDocumentFailed(ctx, "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a malformed id: %v, want ErrNotFound", err)
	}
}

func TestListingWithAMalformedProjectIDIsEmptyNotAnError(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	docs, err := s.ListDocuments(context.Background(), "not-a-uuid")
	if err != nil || docs == nil || len(docs) != 0 {
		t.Errorf("ListDocuments = %#v, %v; want a non-nil empty slice", docs, err)
	}
}
