package store

import (
	"context"
	"encoding/json"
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

func sampleExtraction() NewExtraction {
	return NewExtraction{
		Provider: "gemini", Model: "test-model", PromptVersion: "v1", RawResponse: `{"doc_type":"invoice"}`,
		Warnings: []string{"Row 2 could not be found on page 1, so it was not used."},
		DocType:  "invoice", DocTypeQuote: "INVOICE", DocTypePage: 1,
		Fields: []NewField{
			{Name: "reference", Value: "INV-2026-3351", Page: 1, Excerpt: "Invoice no. INV-2026-3351"},
			{Name: "document_date", Value: "08 Dec 2026", Normalized: "2026-12-08", Page: 1, Excerpt: "Date 08 Dec 2026"},
		},
		Items: []NewItem{
			{Description: "12mm reinforcement bar, 12m", Unit: "lengths", Quantity: "100.0000", UnitPrice: "9500.0000", Total: "950000.0000",
				RawQuantity: "100", RawUnitPrice: "9,500.00", RawTotal: "950,000.00", Page: 1, Excerpt: "1 12mm reinforcement bar, 12m 100 9,500.00 950,000.00"},
			{Description: "Binding wire", Page: 1, Excerpt: "2 Binding wire"}, // no numbers shown: stays NULL
		},
	}
}

func TestSaveAndReadAnExtraction(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "4444444444444444.pdf", strings.Repeat("4", 64)))

	got, err := s.SaveExtraction(ctx, d.ID, sampleExtraction())
	if err != nil {
		t.Fatalf("SaveExtraction: %v", err)
	}
	if got.Status != "ready_for_review" || got.DocType == nil || *got.DocType != "invoice" {
		t.Errorf("document = %+v", got)
	}

	ex, err := s.GetExtraction(ctx, p.ID, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ex.Run == nil || ex.Run.Status != "ok" || ex.Run.Model != "test-model" || len(ex.Run.Warnings) != 1 {
		t.Errorf("run = %+v", ex.Run)
	}
	if len(ex.Fields) != 2 || len(ex.Items) != 2 {
		t.Fatalf("fields %d, items %d", len(ex.Fields), len(ex.Items))
	}
	for _, f := range ex.Fields {
		if f.Source != "ai" || f.Verified || f.OriginalValue == nil || *f.OriginalValue != f.Value || f.SourcePage == nil {
			t.Errorf("field %+v: expected an unverified AI value that keeps its original and page", f)
		}
	}
	first, second := ex.Items[0], ex.Items[1]
	if first.Quantity == nil || *first.Quantity != "100.0000" || *first.Total != "950000.0000" || first.Currency != "NGN" {
		t.Errorf("first row = %+v", first)
	}
	if second.Quantity != nil || second.UnitPrice != nil || second.Total != nil {
		t.Errorf("a row with no numbers must have NULLs, not zeros: %+v", second)
	}
	var original map[string]any
	if err := json.Unmarshal(first.Original, &original); err != nil || original["description"] != "12mm reinforcement bar, 12m" || original["quantity"] != "100.0000" {
		t.Errorf("the model's row must be kept: %s (%v)", first.Original, err)
	}
}

func TestASecondRunReplacesTheFirstUnlessAPersonEditedIt(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "5555555555555555.pdf", strings.Repeat("5", 64)))

	s.SaveExtraction(ctx, d.ID, sampleExtraction())
	second := sampleExtraction()
	second.Fields = second.Fields[:1]
	second.Items = second.Items[:1]
	if _, err := s.SaveExtraction(ctx, d.ID, second); err != nil {
		t.Fatalf("a rerun before any edit should replace: %v", err)
	}
	ex, _ := s.GetExtraction(ctx, p.ID, d.ID)
	if len(ex.Fields) != 1 || len(ex.Items) != 1 {
		t.Errorf("after a rerun: %d fields, %d items; want 1 and 1", len(ex.Fields), len(ex.Items))
	}

	// A person confirms a value. A further run must refuse to overwrite it.
	if _, err := pool.Exec(ctx, "UPDATE document_fields SET verified = true WHERE document_id = $1::uuid", d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveExtraction(ctx, d.ID, sampleExtraction()); !errors.Is(err, ErrEdited) {
		t.Errorf("err = %v, want ErrEdited", err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	if len(ex.Fields) != 1 || !ex.Fields[0].Verified {
		t.Errorf("a refused rerun changed the stored values: %+v", ex.Fields)
	}
}

func TestExtractionIsAllOrNothingAndScoped(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	a, _ := s.CreateProject(ctx, "A", "")
	b, _ := s.CreateProject(ctx, "B", "")
	d, _ := s.AddDocument(ctx, newDoc(a.ID, "6666666666666666.pdf", strings.Repeat("6", 64)))

	// The database refuses an unknown field name; nothing from that run may remain.
	bad := sampleExtraction()
	bad.Fields = append(bad.Fields, NewField{Name: "favourite_colour", Value: "blue"})
	if _, err := s.SaveExtraction(ctx, d.ID, bad); err == nil {
		t.Fatal("an unknown field name was accepted")
	}
	ex, _ := s.GetExtraction(ctx, a.ID, d.ID)
	if ex.Run != nil || len(ex.Fields) != 0 || len(ex.Items) != 0 {
		t.Errorf("a failed save left something behind: %+v", ex)
	}
	got, _ := s.GetDocument(ctx, a.ID, d.ID)
	if got.Status != "uploaded" {
		t.Errorf("status = %s after a failed save, want uploaded", got.Status)
	}

	s.SaveExtraction(ctx, d.ID, sampleExtraction())
	if _, err := s.GetExtraction(ctx, b.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("an extraction was readable through another project: %v", err)
	}
	if _, err := s.SaveExtraction(ctx, "00000000-0000-0000-0000-000000000000", sampleExtraction()); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing document: %v, want ErrNotFound", err)
	}
}

func TestDatabaseRefusesBadNumbersAndRecordsFailures(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "7777777777777777.pdf", strings.Repeat("7", 64)))

	neg := sampleExtraction()
	neg.Items[0].Quantity = "-5.0000"
	if _, err := s.SaveExtraction(ctx, d.ID, neg); err == nil {
		t.Error("a negative quantity was accepted")
	}

	got, err := s.RecordExtractionFailure(ctx, d.ID, "gemini", "m", "v1", "HTTP 503 high demand", "The model service is busy.")
	if err != nil || got.Status != "failed" || got.StatusMessage != "The model service is busy." {
		t.Errorf("RecordExtractionFailure = %+v, %v", got, err)
	}
	ex, _ := s.GetExtraction(ctx, p.ID, d.ID)
	if ex.Run == nil || ex.Run.Status != "failed" || ex.Run.Error != "HTTP 503 high demand" {
		t.Errorf("the technical reason must be kept in the run: %+v", ex.Run)
	}
}

func TestSetDocumentStatusAndListByStatus(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	a, _ := s.AddDocument(ctx, newDoc(p.ID, "aaaa111111111111.pdf", strings.Repeat("a", 64)))
	b, _ := s.AddDocument(ctx, newDoc(p.ID, "bbbb111111111111.pdf", strings.Repeat("b", 64)))

	got, err := s.SetDocumentStatus(ctx, a.ID, "processing", "")
	if err != nil || got.Status != "processing" {
		t.Fatalf("SetDocumentStatus = %+v, %v", got, err)
	}
	list, err := s.ListDocumentsByStatus(ctx, "processing")
	if err != nil || len(list) != 1 || list[0].ID != a.ID {
		t.Errorf("ListDocumentsByStatus = %+v, %v; want only the first document", list, err)
	}
	none, err := s.ListDocumentsByStatus(ctx, "verified")
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("an empty result must be a non-nil empty slice: %#v, %v", none, err)
	}

	if _, err := s.SetDocumentStatus(ctx, b.ID, "nonsense", ""); err == nil {
		t.Error("the database accepted a status that is not in its list")
	}
	if _, err := s.SetDocumentStatus(ctx, "not-a-uuid", "processing", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a malformed id: %v, want ErrNotFound", err)
	}
}

func TestACorrectionKeepsTheModelsOriginal(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "c0c0111111111111.pdf", strings.Repeat("c", 64)))
	s.SaveExtraction(ctx, d.ID, sampleExtraction())

	// Correct a value the model read.
	if err := s.SetField(ctx, p.ID, d.ID, "reference", "INV-2026-3352", ""); err != nil {
		t.Fatal(err)
	}
	// Add a value the model had not found.
	if err := s.SetField(ctx, p.ID, d.ID, "supplier_name", "Okafor Steel Ltd", ""); err != nil {
		t.Fatal(err)
	}
	ex, _ := s.GetExtraction(ctx, p.ID, d.ID)
	byName := map[string]Field{}
	for _, f := range ex.Fields {
		byName[f.Name] = f
	}
	ref := byName["reference"]
	if ref.Value != "INV-2026-3352" || ref.Source != "user_corrected" || ref.OriginalValue == nil || *ref.OriginalValue != "INV-2026-3351" {
		t.Errorf("a corrected field must keep the model's value: %+v", ref)
	}
	if ref.SourcePage == nil || ref.SourceExcerpt == "" {
		t.Errorf("a correction must not lose where the model found the value: %+v", ref)
	}
	sup := byName["supplier_name"]
	if sup.Source != "manual" || sup.OriginalValue != nil {
		t.Errorf("a value typed in from nothing is manual and has no original: %+v", sup)
	}

	// Correct a row.
	itemID := ex.Items[0].ID
	if err := s.UpdateLineItem(ctx, p.ID, d.ID, itemID, LineItemEdit{
		Description: "12mm reinforcement bar, 12m", Unit: "lengths", Quantity: "92.0000", RawQuantity: "92",
	}); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	row := ex.Items[0]
	if row.Source != "user_corrected" || row.Quantity == nil || *row.Quantity != "92.0000" || row.UnitPrice != nil {
		t.Errorf("corrected row = %+v", row)
	}
	var original map[string]any
	json.Unmarshal(row.Original, &original)
	if original["quantity"] != "100.0000" {
		t.Errorf("the model's reading of the row was lost: %s", row.Original)
	}

	// A typed-in row, then removing a row.
	if err := s.AddLineItem(ctx, p.ID, d.ID, LineItemEdit{Description: "Cement 50kg", Quantity: "10.0000", RawQuantity: "10"}); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	if len(ex.Items) != 3 || ex.Items[2].LineNumber != 3 || ex.Items[2].Source != "manual" || ex.Items[2].Original != nil {
		t.Errorf("rows after adding = %+v", ex.Items)
	}
	if err := s.DeleteLineItem(ctx, p.ID, d.ID, ex.Items[1].ID); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	if len(ex.Items) != 2 {
		t.Errorf("rows after deleting = %d, want 2", len(ex.Items))
	}

	// Clearing a field.
	if err := s.ClearField(ctx, p.ID, d.ID, "supplier_name"); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	if len(ex.Fields) != 2 {
		t.Errorf("fields after clearing = %d, want 2", len(ex.Fields))
	}
}

func TestVerifyAndReopen(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "d0d0111111111111.pdf", strings.Repeat("d", 64)))

	// A document with no type cannot be confirmed.
	if _, err := s.VerifyDocument(ctx, p.ID, d.ID); !errors.Is(err, ErrNeedsType) {
		t.Errorf("err = %v, want ErrNeedsType", err)
	}
	s.SaveExtraction(ctx, d.ID, sampleExtraction())
	got, err := s.VerifyDocument(ctx, p.ID, d.ID)
	if err != nil || got.Status != "verified" {
		t.Fatalf("VerifyDocument = %+v, %v", got, err)
	}
	ex, _ := s.GetExtraction(ctx, p.ID, d.ID)
	for _, f := range ex.Fields {
		if !f.Verified {
			t.Errorf("field %s not verified", f.Name)
		}
	}
	for _, it := range ex.Items {
		if !it.Verified {
			t.Errorf("row %d not verified", it.LineNumber)
		}
	}

	// Any change reopens it, so "verified" always matches what a person last saw.
	if err := s.SetField(ctx, p.ID, d.ID, "reference", "INV-X", ""); err != nil {
		t.Fatal(err)
	}
	after, _ := s.GetDocument(ctx, p.ID, d.ID)
	if after.Status != "ready_for_review" {
		t.Errorf("status = %s after an edit, want ready_for_review", after.Status)
	}

	// Choosing a type is recorded as the person's.
	if err := s.SetDocumentType(ctx, p.ID, d.ID, "delivery_note"); err != nil {
		t.Fatal(err)
	}
	after, _ = s.GetDocument(ctx, p.ID, d.ID)
	if after.DocType == nil || *after.DocType != "delivery_note" {
		t.Errorf("type = %v", after.DocType)
	}
	var source string
	pool.QueryRow(ctx, "SELECT doc_type_source FROM documents WHERE id = $1::uuid", d.ID).Scan(&source)
	if source != "user" {
		t.Errorf("doc_type_source = %q, want user", source)
	}

	// 'unknown' is not confirmable.
	s.SetDocumentType(ctx, p.ID, d.ID, "unknown")
	if _, err := s.VerifyDocument(ctx, p.ID, d.ID); !errors.Is(err, ErrNeedsType) {
		t.Errorf("a type of unknown must not be confirmable: %v", err)
	}
}

func TestReviewChangesAreScopedToTheProject(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	a, _ := s.CreateProject(ctx, "A", "")
	b, _ := s.CreateProject(ctx, "B", "")
	d, _ := s.AddDocument(ctx, newDoc(a.ID, "e0e0111111111111.pdf", strings.Repeat("e", 64)))
	s.SaveExtraction(ctx, d.ID, sampleExtraction())
	ex, _ := s.GetExtraction(ctx, a.ID, d.ID)

	if err := s.SetField(ctx, b.ID, d.ID, "reference", "HACK", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetField through another project: %v", err)
	}
	if err := s.UpdateLineItem(ctx, b.ID, d.ID, ex.Items[0].ID, LineItemEdit{Description: "HACK"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateLineItem through another project: %v", err)
	}
	if err := s.DeleteLineItem(ctx, b.ID, d.ID, ex.Items[0].ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteLineItem through another project: %v", err)
	}
	if _, err := s.VerifyDocument(ctx, b.ID, d.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("VerifyDocument through another project: %v", err)
	}
	// A row id from another document cannot be changed through this one.
	other, _ := s.AddDocument(ctx, newDoc(a.ID, "e1e1111111111111.pdf", strings.Repeat("f", 64)))
	if err := s.UpdateLineItem(ctx, a.ID, other.ID, ex.Items[0].ID, LineItemEdit{Description: "HACK"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a row of document 1 changed through document 2: %v", err)
	}
	after, _ := s.GetExtraction(ctx, a.ID, d.ID)
	if after.Items[0].Description == "HACK" || after.Fields[0].Value == "HACK" {
		t.Error("a scoped change still modified data")
	}
	if err := s.SetField(ctx, a.ID, "not-a-uuid", "reference", "x", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a malformed document id: %v", err)
	}
}

func TestMatchDecisions(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	other, _ := s.CreateProject(ctx, "Other", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "ee00111111111111.pdf", strings.Repeat("e", 64)))
	foreign, _ := s.AddDocument(ctx, newDoc(other.ID, "ee00222222222222.pdf", strings.Repeat("f", 64)))

	byKey := func() map[string]string {
		list, err := s.ListMatchDecisions(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, x := range list {
			if x.DocumentID != d.ID {
				t.Errorf("a decision about another document: %+v", x)
			}
			m[x.TransactionKey] = x.Decision
		}
		return m
	}

	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "po:A", "confirmed"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "po:B", "rejected"); err != nil {
		t.Fatal(err)
	}
	if got := byKey(); got["po:A"] != "confirmed" || got["po:B"] != "rejected" || len(got) != 2 {
		t.Fatalf("decisions = %v", got)
	}

	// Confirming elsewhere withdraws the earlier confirmation: a document is in one purchase.
	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "po:C", "confirmed"); err != nil {
		t.Fatal(err)
	}
	if got := byKey(); got["po:C"] != "confirmed" || got["po:A"] != "" || got["po:B"] != "rejected" {
		t.Errorf("after confirming C: %v", got)
	}

	// A new answer about the same pair replaces the old one, with no duplicate row.
	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "po:B", "confirmed"); err != nil {
		t.Fatal(err)
	}
	if got := byKey(); got["po:B"] != "confirmed" || got["po:C"] != "" || len(got) != 1 {
		t.Errorf("after changing B to confirmed: %v", got)
	}
	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "po:B", "rejected"); err != nil {
		t.Fatal(err)
	}
	if got := byKey(); got["po:B"] != "rejected" || len(got) != 1 {
		t.Errorf("after changing B to rejected: %v", got)
	}

	// Scoped to the project, and a bad id is "not found", not a crash.
	for name, err := range map[string]error{
		"another project's document": s.SaveMatchDecision(ctx, p.ID, foreign.ID, "po:A", "confirmed"),
		"malformed document id":      s.SaveMatchDecision(ctx, p.ID, "nope", "po:A", "confirmed"),
		"malformed project id":       s.SaveMatchDecision(ctx, "nope", d.ID, "po:A", "confirmed"),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	if left, _ := s.ListMatchDecisions(ctx, other.ID); len(left) != 0 {
		t.Errorf("a refused decision left rows behind: %v", left)
	}

	// The database refuses what the API should already have caught.
	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "", "confirmed"); err == nil {
		t.Error("an empty key was accepted")
	}
	if err := s.SaveMatchDecision(ctx, p.ID, d.ID, "po:Z", "maybe"); err == nil {
		t.Error("an unknown decision was accepted")
	}

	// Taking a decision back.
	if err := s.DeleteMatchDecision(ctx, p.ID, d.ID, "po:B"); err != nil {
		t.Fatal(err)
	}
	if got := byKey(); len(got) != 0 {
		t.Errorf("after delete: %v", got)
	}
	if err := s.DeleteMatchDecision(ctx, p.ID, d.ID, "po:B"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: err = %v, want ErrNotFound", err)
	}
	if list, err := s.ListMatchDecisions(ctx, "nope"); err != nil || len(list) != 0 {
		t.Errorf("malformed project id listing = %v, %v; want empty and no error", list, err)
	}
}

func finding(fp, summary, priority string, expected, actual, diff *string) Finding {
	return Finding{
		TransactionKey: "po:B", TransactionLabel: "PO-B", Fingerprint: fp, Kind: "quantity_mismatch", Priority: priority,
		Summary: summary, Material: "12mm rebar", Unit: "lengths", Expected: expected, Actual: actual, Difference: diff,
		Evidence: json.RawMessage(`[{"documentId":"d1","page":1,"excerpt":"92 lengths","field":"quantity","value":"92"}]`),
	}
}

func eventTypes(t *testing.T, s *Store, project, id string) []string {
	t.Helper()
	_, events, err := s.GetDiscrepancy(context.Background(), project, id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		out = append(out, e.EventType)
	}
	return out
}

func TestDiscrepanciesKeepAPersonsStatusWhenTheDataIsReread(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	other, _ := s.CreateProject(ctx, "Other", "")
	str := func(v string) *string { return &v }

	// First run: recorded as needs_review, with a "detected" line in the history.
	got, err := s.SyncDiscrepancies(ctx, p.ID, []Finding{finding("fp1", "8 lengths differ", "high", str("92"), str("100"), str("8"))})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != StatusNeedsReview || !got[0].Active || *got[0].Difference != "8.0000" {
		t.Fatalf("first run = %+v", got)
	}
	id := got[0].ID
	if types := eventTypes(t, s, p.ID, id); len(types) != 1 || types[0] != "detected" {
		t.Fatalf("events = %v", types)
	}

	// A person decides.
	if _, err := s.SetDiscrepancyStatus(ctx, p.ID, id, StatusUnderInvestigation, "  asked the storekeeper  "); err != nil {
		t.Fatal(err)
	}

	// The same finding again, the same figures written differently ("8" is "8.0000"): nothing
	// changes and nothing is added to the history.
	got, err = s.SyncDiscrepancies(ctx, p.ID, []Finding{finding("fp1", "8 lengths differ", "high", str("92.0"), str("100"), str("8"))})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != id || got[0].Status != StatusUnderInvestigation {
		t.Fatalf("second run = %+v", got)
	}
	if types := eventTypes(t, s, p.ID, id); len(types) != 2 {
		t.Errorf("an unchanged re-run added history: %v", types)
	}

	// The figures change: the facts are refreshed, the status is NOT, and the old summary is kept in the history.
	got, _ = s.SyncDiscrepancies(ctx, p.ID, []Finding{finding("fp1", "5 lengths differ", "medium", str("95"), str("100"), str("5"))})
	if got[0].Status != StatusUnderInvestigation || got[0].Summary != "5 lengths differ" || got[0].Priority != "medium" || *got[0].Difference != "5.0000" {
		t.Fatalf("after the figures changed = %+v", got[0])
	}
	_, events, _ := s.GetDiscrepancy(ctx, p.ID, id)
	last := events[len(events)-1]
	if last.EventType != "data_changed" || !strings.Contains(last.Note, "8 lengths differ") {
		t.Errorf("last event = %+v", last)
	}

	// The finding goes away: it is kept, inactive, status intact, with a line in the history.
	got, _ = s.SyncDiscrepancies(ctx, p.ID, nil)
	if len(got) != 1 || got[0].Active || got[0].Status != StatusUnderInvestigation {
		t.Fatalf("after it went away = %+v", got)
	}
	// Running again while it is still gone adds nothing.
	_, _ = s.SyncDiscrepancies(ctx, p.ID, nil)
	if types := eventTypes(t, s, p.ID, id); types[len(types)-1] != "no_longer_found" || len(types) != 4 {
		t.Errorf("events = %v", types)
	}

	// It comes back: active again, and the person's status is still there.
	got, _ = s.SyncDiscrepancies(ctx, p.ID, []Finding{finding("fp1", "5 lengths differ", "medium", str("95"), str("100"), str("5"))})
	if !got[0].Active || got[0].Status != StatusUnderInvestigation {
		t.Fatalf("after it came back = %+v", got[0])
	}
	if types := eventTypes(t, s, p.ID, id); types[len(types)-1] != "found_again" {
		t.Errorf("events = %v", types)
	}

	// The same fingerprint twice in one run is one discrepancy.
	got, _ = s.SyncDiscrepancies(ctx, p.ID, []Finding{finding("fp2", "x", "low", nil, nil, nil), finding("fp2", "x", "low", nil, nil, nil)})
	if len(got) != 2 {
		t.Errorf("duplicate fingerprint made %d rows", len(got))
	}
	// A finding with no figures (a missing document) keeps them null, not zero.
	for _, d := range got {
		if d.Fingerprint == "fp2" && (d.Expected != nil || d.Actual != nil || d.Difference != nil) {
			t.Errorf("missing figures became values: %+v", d)
		}
	}

	// The history shows the person's words, in order.
	_, events, _ = s.GetDiscrepancy(ctx, p.ID, id)
	var said *DiscrepancyEvent
	for i := range events {
		if events[i].EventType == "status_changed" {
			said = &events[i]
		}
	}
	if said == nil || *said.FromStatus != StatusNeedsReview || *said.ToStatus != StatusUnderInvestigation || said.Note != "asked the storekeeper" {
		t.Errorf("status event = %+v", said)
	}

	// Notes do not change the status.
	if err := s.AddDiscrepancyNote(ctx, p.ID, id, "Delivery driver says 8 lengths were left at the gate."); err != nil {
		t.Fatal(err)
	}
	d, events, _ := s.GetDiscrepancy(ctx, p.ID, id)
	if d.Status != StatusUnderInvestigation || events[len(events)-1].EventType != "note" {
		t.Errorf("after a note: %+v / %+v", d, events[len(events)-1])
	}

	// Recent activity: newest first, across the project, and never another project's.
	recent, err := s.ListRecentDiscrepancyEvents(ctx, p.ID, 3)
	if err != nil || len(recent) != 3 || recent[0].EventType != "note" || recent[0].DiscrepancyID == "" || recent[0].TransactionLabel != "PO-B" {
		t.Errorf("recent = %+v, %v", recent, err)
	}
	if r, _ := s.ListRecentDiscrepancyEvents(ctx, other.ID, 10); len(r) != 0 {
		t.Errorf("another project sees %d events", len(r))
	}

	// Refusals.
	if _, err := s.SetDiscrepancyStatus(ctx, p.ID, id, StatusUnderInvestigation, ""); !errors.Is(err, ErrNoChange) {
		t.Errorf("same status: %v", err)
	}
	if _, err := s.SetDiscrepancyStatus(ctx, p.ID, id, "fraud", ""); !errors.Is(err, ErrBadStatus) {
		t.Errorf("bad status: %v", err)
	}
	if err := s.AddDiscrepancyNote(ctx, p.ID, id, "   "); !errors.Is(err, ErrEmptyNote) {
		t.Errorf("empty note: %v", err)
	}
	// Another project, a malformed id or project: not found, and nothing changes.
	if _, err := s.SetDiscrepancyStatus(ctx, other.ID, id, StatusResolved, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("another project's discrepancy: %v", err)
	}
	if err := s.AddDiscrepancyNote(ctx, other.ID, id, "hi"); !errors.Is(err, ErrNotFound) {
		t.Errorf("note on another project's discrepancy: %v", err)
	}
	if _, _, err := s.GetDiscrepancy(ctx, p.ID, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("malformed id: %v", err)
	}
	if _, err := s.SyncDiscrepancies(ctx, "nope", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("malformed project: %v", err)
	}
	if list, _ := s.ListDiscrepancies(ctx, other.ID); len(list) != 0 {
		t.Errorf("another project sees %d discrepancies", len(list))
	}
	if d, _, _ := s.GetDiscrepancy(ctx, p.ID, id); d.Status != StatusUnderInvestigation {
		t.Errorf("a refused change altered the status to %s", d.Status)
	}
}

func TestDocumentsCarryTheirOwnNumberOnceOneIsKnown(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "Numbers", "")
	d, err := s.AddDocument(ctx, newDoc(p.ID, "cccccccccccccccc.pdf", strings.Repeat("c", 64)))
	if err != nil {
		t.Fatalf("AddDocument: %v", err)
	}
	if d.Reference != nil {
		t.Fatalf("a new document has no number yet, got %q", *d.Reference)
	}
	if err := s.SetField(ctx, p.ID, d.ID, "reference", "PO/LKP2/0142", ""); err != nil {
		t.Fatalf("SetField: %v", err)
	}
	list, err := s.ListDocuments(ctx, p.ID)
	if err != nil || len(list) != 1 || list[0].Reference == nil || *list[0].Reference != "PO/LKP2/0142" {
		t.Fatalf("list = %+v, %v; want the number to come with the document", list, err)
	}
	got, _ := s.GetDocument(ctx, p.ID, d.ID)
	if got.Reference == nil || *got.Reference != "PO/LKP2/0142" {
		t.Fatalf("GetDocument lost the number: %+v", got)
	}
	if err := s.SetField(ctx, p.ID, d.ID, "reference", "PO/LKP2/0999", ""); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetDocument(ctx, p.ID, d.ID)
	if got.Reference == nil || *got.Reference != "PO/LKP2/0999" {
		t.Fatalf("a corrected number must show the correction: %+v", got.Reference)
	}
}

// An amount_mismatch finding is kept like any other: the person's decision and notes survive the
// reconciler running again, and the database accepts every decision the person can make on it.
func TestAnAmountMismatchKeepsAPersonsDecisionAcrossReconciliations(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	str := func(v string) *string { return &v }
	amount := func(fp, summary string, expected, printed, diff string) Finding {
		f := finding(fp, summary, "high", str(expected), str(printed), str(diff))
		f.Kind, f.Unit = "amount_mismatch", ""
		f.Evidence = json.RawMessage(`[{"documentId":"inv","lineItemId":"r1","page":1,"excerpt":"100 9,500.00 960,000.00","field":"line total","value":"960000"}]`)
		return f
	}
	fpA, fpB := "amount_mismatch|inv|1", "amount_mismatch|inv|2"

	got, err := s.SyncDiscrepancies(ctx, p.ID, []Finding{
		amount(fpA, "row 1 differs by 10000", "950000", "960000", "10000"),
		amount(fpB, "row 2 differs by 5000", "475000", "480000", "5000"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("first run recorded %d findings, want 2", len(got))
	}
	ids := map[string]string{}
	for _, d := range got {
		ids[d.Fingerprint] = d.ID
		if d.Kind != "amount_mismatch" || d.Status != StatusNeedsReview || !d.Active {
			t.Errorf("recorded %+v, want an active amount_mismatch needing review", d)
		}
		if d.Fingerprint == fpA && *d.Expected != "950000.0000" {
			t.Errorf("expected amount stored as %q", *d.Expected)
		}
	}

	// Every decision a person can make is accepted for it.
	for _, st := range []string{StatusUnderInvestigation, StatusUnableToDetermine, StatusResolved, StatusExplained} {
		if _, err := s.SetDiscrepancyStatus(ctx, p.ID, ids[fpA], st, "checked the delivery note"); err != nil {
			t.Fatalf("decision %q: %v", st, err)
		}
	}

	// The reconciler runs again with identical facts: the decision and the notes stay, the history grows by nothing.
	before := eventTypes(t, s, p.ID, ids[fpA])
	got, err = s.SyncDiscrepancies(ctx, p.ID, []Finding{
		amount(fpA, "row 1 differs by 10000", "950000.00", "960000", "10000"),
		amount(fpB, "row 2 differs by 5000", "475000", "480000", "5000"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range got {
		if d.ID != ids[d.Fingerprint] {
			t.Errorf("a repeated run created a new record for %s", d.Fingerprint)
		}
		switch d.Fingerprint {
		case fpA:
			if d.Status != StatusExplained {
				t.Errorf("the person's decision was lost: %q", d.Status)
			}
		case fpB:
			if d.Status != StatusNeedsReview {
				t.Errorf("the other row's status changed: %q", d.Status)
			}
		}
	}
	if after := eventTypes(t, s, p.ID, ids[fpA]); len(after) != len(before) {
		t.Errorf("an unchanged re-run changed the history: %v -> %v", before, after)
	}

	// The printed total is corrected on the paper and the row is confirmed again: the finding goes away
	// but stays, inactive, with its decision and history; if it returns, so does the decision.
	got, _ = s.SyncDiscrepancies(ctx, p.ID, []Finding{amount(fpB, "row 2 differs by 5000", "475000", "480000", "5000")})
	for _, d := range got {
		if d.Fingerprint == fpA && (d.Active || d.Status != StatusExplained) {
			t.Errorf("a finding that went away = %+v, want inactive with its decision", d)
		}
	}
	got, _ = s.SyncDiscrepancies(ctx, p.ID, []Finding{
		amount(fpA, "row 1 differs by 10000", "950000", "960000", "10000"),
		amount(fpB, "row 2 differs by 5000", "475000", "480000", "5000"),
	})
	for _, d := range got {
		if d.Fingerprint == fpA && (!d.Active || d.Status != StatusExplained) {
			t.Errorf("a finding that came back = %+v, want active with its decision", d)
		}
	}
	_, events, _ := s.GetDiscrepancy(ctx, p.ID, ids[fpA])
	var notes int
	for _, e := range events {
		if e.EventType == "status_changed" && e.Note == "checked the delivery note" {
			notes++
		}
	}
	if notes != 4 {
		t.Errorf("the person's four notes should all still be in the history, found %d", notes)
	}
}

// The purchase order a row itself names is stored with the row, survives a person's edit of it,
// and the model's reading stays in original.
func TestARowKeepsItsOwnPurchaseOrder(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "P", "")
	d, _ := s.AddDocument(ctx, newDoc(p.ID, "d0d0111111111111.pdf", strings.Repeat("d", 64)))
	n := sampleExtraction()
	n.Items[0].POReference = "PO-101"
	if _, err := s.SaveExtraction(ctx, d.ID, n); err != nil {
		t.Fatal(err)
	}
	ex, _ := s.GetExtraction(ctx, p.ID, d.ID)
	if ex.Items[0].POReference != "PO-101" || ex.Items[1].POReference != "" {
		t.Fatalf("read back = %q / %q, want PO-101 / empty", ex.Items[0].POReference, ex.Items[1].POReference)
	}

	// A person re-allocates the row: the new value is stored, the model's stays in original.
	e := LineItemEdit{Description: ex.Items[0].Description, Unit: "lengths", POReference: "PO-102", Quantity: "100.0000", RawQuantity: "100"}
	if err := s.UpdateLineItem(ctx, p.ID, d.ID, ex.Items[0].ID, e); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	row := ex.Items[0]
	if row.POReference != "PO-102" || row.Source != "user_corrected" {
		t.Errorf("corrected row = %+v", row)
	}
	var original map[string]any
	_ = json.Unmarshal(row.Original, &original)
	if original["poReference"] != "PO-101" {
		t.Errorf("the model's reading of the row's order number was lost: %s", row.Original)
	}

	// A row typed in by hand can carry one too, and clearing it empties it.
	if err := s.AddLineItem(ctx, p.ID, d.ID, LineItemEdit{Description: "Cement", POReference: "PO-103", Quantity: "1.0000", RawQuantity: "1"}); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	if ex.Items[2].POReference != "PO-103" {
		t.Errorf("a typed-in row lost its order number: %+v", ex.Items[2])
	}
	e.POReference = ""
	if err := s.UpdateLineItem(ctx, p.ID, d.ID, ex.Items[0].ID, e); err != nil {
		t.Fatal(err)
	}
	ex, _ = s.GetExtraction(ctx, p.ID, d.ID)
	if ex.Items[0].POReference != "" {
		t.Errorf("clearing the order number did not stick: %q", ex.Items[0].POReference)
	}
}

// A read-only project (the shared demo) can be copied into an ordinary one that a person may change.
// The copy must be a faithful, independent copy: same readings, same corrections beside their
// originals, same decisions, its own rows and its own file names, and the source untouched.
func TestACopyOfTheDemoIsAFaithfulAndIndependentProject(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()

	src, _ := s.CreateProject(ctx, "Source", "the demo")
	a, _ := s.AddDocument(ctx, newDoc(src.ID, "c0c0aaaaaaaaaaaa.pdf", strings.Repeat("a", 64)))
	dup, _ := s.AddDocument(ctx, newDoc(src.ID, "c0c0bbbbbbbbbbbb.pdf", strings.Repeat("a", 64))) // same bytes: flagged as a copy of a
	if dup.DuplicateOf == nil || *dup.DuplicateOf != a.ID {
		t.Fatalf("setup: the second upload should be flagged as a copy of the first: %+v", dup)
	}
	if _, err := s.SaveDocumentText(ctx, a.ID, []string{"page one text", "page two text"}); err != nil {
		t.Fatal(err)
	}
	n := sampleExtraction()
	n.Items[0].POReference = "PO-101"
	if _, err := s.SaveExtraction(ctx, a.ID, n); err != nil {
		t.Fatal(err)
	}
	// A person corrects a value and a row, then confirms: the model's reading must travel too.
	if err := s.SetField(ctx, src.ID, a.ID, "reference", "INV-CORRECTED", "INV-CORRECTED"); err != nil {
		t.Fatal(err)
	}
	ex, _ := s.GetExtraction(ctx, src.ID, a.ID)
	row := LineItemEdit{Description: ex.Items[0].Description, Unit: "lengths", POReference: "PO-102", Quantity: "92.0000", RawQuantity: "92"}
	if err := s.UpdateLineItem(ctx, src.ID, a.ID, ex.Items[0].ID, row); err != nil {
		t.Fatal(err)
	}
	if _, err := s.VerifyDocument(ctx, src.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMatchDecision(ctx, src.ID, dup.ID, "po:X", "confirmed"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMatchDecision(ctx, src.ID, dup.ID, "po:Y", "rejected"); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"c0c0aaaaaaaaaaaa.pdf": "e1e1aaaaaaaaaaaa.pdf", "c0c0bbbbbbbbbbbb.pdf": "e1e1bbbbbbbbbbbb.pdf"}

	// Only a read-only project may be copied.
	if _, err := s.CopyProject(ctx, src.ID, "Copy", "", names); !errors.Is(err, ErrNotCopyable) {
		t.Fatalf("copying an ordinary project: err = %v, want ErrNotCopyable", err)
	}
	if _, err := s.CopyProject(ctx, "not-a-uuid", "Copy", "", names); !errors.Is(err, ErrNotFound) {
		t.Fatalf("copying a project that does not exist: err = %v, want ErrNotFound", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE projects SET read_only = true WHERE id = $1::uuid", src.ID); err != nil {
		t.Fatal(err)
	}
	// A document with no new file name must stop the whole copy, leaving nothing behind.
	if _, err := s.CopyProject(ctx, src.ID, "Copy", "", map[string]string{"c0c0aaaaaaaaaaaa.pdf": "e1e1aaaaaaaaaaaa.pdf"}); err == nil {
		t.Fatal("a copy with a missing file name should fail")
	}
	if all, _ := s.ListProjects(ctx); len(all) != 1 {
		t.Fatalf("a failed copy left a project behind: %d projects", len(all))
	}

	cp, err := s.CopyProject(ctx, src.ID, "My copy", "own copy", names)
	if err != nil {
		t.Fatalf("CopyProject: %v", err)
	}
	if cp.ID == src.ID || cp.ReadOnly || cp.Name != "My copy" || cp.Description != "own copy" {
		t.Fatalf("copy = %+v, want a new, editable project", cp)
	}

	docs, _ := s.ListDocuments(ctx, cp.ID)
	if len(docs) != 2 {
		t.Fatalf("the copy has %d documents, want 2", len(docs))
	}
	byName := map[string]Document{}
	for _, d := range docs {
		byName[d.StoredName] = d
		if d.ID == a.ID || d.ID == dup.ID {
			t.Errorf("a copied document kept the original's id: %s", d.ID)
		}
	}
	ca, cdup := byName["e1e1aaaaaaaaaaaa.pdf"], byName["e1e1bbbbbbbbbbbb.pdf"]
	if ca.ID == "" || cdup.ID == "" {
		t.Fatalf("copied documents are not stored under the new file names: %+v", byName)
	}
	if ca.OriginalFilename != a.OriginalFilename || ca.SHA256 != a.SHA256 || ca.Status != "verified" || ca.DocType == nil || *ca.DocType != "invoice" {
		t.Errorf("copied document = %+v, want the same name, hash, type and confirmed status", ca)
	}
	if cdup.DuplicateOf == nil || *cdup.DuplicateOf != ca.ID {
		t.Errorf("the copied duplicate must point at its own copy of the first upload, got %v (copy %s, original %s)", cdup.DuplicateOf, ca.ID, a.ID)
	}

	pages, _ := s.ListPages(ctx, cp.ID, ca.ID)
	if len(pages) != 2 || pages[0].Text != "page one text" || pages[1].Text != "page two text" {
		t.Errorf("copied pages = %+v", pages)
	}
	got, err := s.GetExtraction(ctx, cp.ID, ca.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Run == nil || got.Run.Model != "test-model" || len(got.Run.Warnings) != 1 {
		t.Errorf("the model's run was not copied: %+v", got.Run)
	}
	var ref *Field
	for i := range got.Fields {
		if got.Fields[i].Name == "reference" {
			ref = &got.Fields[i]
		}
	}
	if ref == nil || ref.Value != "INV-CORRECTED" || ref.OriginalValue == nil || *ref.OriginalValue != "INV-2026-3351" || ref.Source != "user_corrected" {
		t.Errorf("a corrected value must keep the model's reading beside it: %+v", ref)
	}
	if len(got.Items) != 2 || got.Items[0].POReference != "PO-102" || got.Items[0].Quantity == nil || *got.Items[0].Quantity != "92.0000" {
		t.Fatalf("copied rows = %+v", got.Items)
	}
	var original map[string]any
	if err := json.Unmarshal(got.Items[0].Original, &original); err != nil || original["quantity"] != "100.0000" || original["poReference"] != "PO-101" {
		t.Errorf("a corrected row must keep the model's reading: %s (%v)", got.Items[0].Original, err)
	}
	if got.Items[0].ID == ex.Items[0].ID {
		t.Error("a copied row kept the original's id")
	}

	dec, _ := s.ListMatchDecisions(ctx, cp.ID)
	seen := map[string]string{}
	for _, d := range dec {
		if d.DocumentID != cdup.ID {
			t.Errorf("a copied decision points at %s, want the copy's document %s", d.DocumentID, cdup.ID)
		}
		seen[d.TransactionKey] = d.Decision
	}
	if len(seen) != 2 || seen["po:X"] != "confirmed" || seen["po:Y"] != "rejected" {
		t.Errorf("copied decisions = %v", seen)
	}

	// The two are independent: changing the copy must not touch the demo, and the copy is editable.
	if err := s.SetField(ctx, cp.ID, ca.ID, "reference", "CHANGED-IN-COPY", "CHANGED-IN-COPY"); err != nil {
		t.Fatalf("editing the copy: %v", err)
	}
	orig, _ := s.GetExtraction(ctx, src.ID, a.ID)
	for _, f := range orig.Fields {
		if f.Name == "reference" && f.Value != "INV-CORRECTED" {
			t.Errorf("editing the copy changed the source: %q", f.Value)
		}
	}
	if d, _ := s.GetDocument(ctx, src.ID, a.ID); d.Status != "verified" {
		t.Errorf("editing the copy reopened the source document: %s", d.Status)
	}
	// The source is exactly as it was.
	if sd, _ := s.ListDocuments(ctx, src.ID); len(sd) != 2 {
		t.Errorf("the source has %d documents, want 2", len(sd))
	}
}

func TestANewProjectIsNeverReadOnlyAndTheDemoIsLockedByMigration(t *testing.T) {
	pool := testPool(t)
	s := New(pool)
	ctx := context.Background()
	p, _ := s.CreateProject(ctx, "Lekki Phase 2 (SYNTHETIC DEMO)", "")
	if p.ReadOnly {
		t.Error("a project made through the API must never start read-only, whatever it is called")
	}
	// The migration locks the demo that exists when it runs; check its SQL does, on a fresh run.
	if _, err := pool.Exec(ctx, "DELETE FROM schema_migrations WHERE version = 9; ALTER TABLE projects DROP COLUMN read_only"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetProject(ctx, p.ID)
	if !got.ReadOnly {
		t.Error("the migration should lock the existing project called Lekki Phase 2 (SYNTHETIC DEMO)")
	}
	other, _ := s.CreateProject(ctx, "Something else", "")
	if other.ReadOnly {
		t.Error("only the demo is locked")
	}
}
