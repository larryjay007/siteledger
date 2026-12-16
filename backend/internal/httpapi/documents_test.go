package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"siteledger/internal/pdftext"
	"siteledger/internal/storage"
	"siteledger/internal/store"
)

const testProject = "11111111-1111-1111-1111-111111111111"

// fakeDocuments is an in-memory stand-in for the documents table.
type fakeDocuments struct {
	added   []store.NewDocument
	addErr  error
	docs    map[string]store.Document
	listErr error
	saveErr error
	pages   []string

	// What the review handlers asked of the store.
	calls     []string
	lastValue string
	lastNorm  string
	lastEdit  store.LineItemEdit
	reviewErr error
}

func (f *fakeDocuments) AddDocument(_ context.Context, n store.NewDocument) (store.Document, error) {
	if f.addErr != nil {
		return store.Document{}, f.addErr
	}
	f.added = append(f.added, n)
	d := store.Document{
		ID: "22222222-2222-2222-2222-222222222222", ProjectID: n.ProjectID,
		OriginalFilename: n.OriginalFilename, StoredName: n.StoredName, SHA256: n.SHA256,
		SizeBytes: n.SizeBytes, MimeType: n.MimeType, Status: "uploaded",
		UploadedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}
	if f.docs == nil {
		f.docs = map[string]store.Document{}
	}
	f.docs[d.ID] = d
	return d, nil
}

func (f *fakeDocuments) ListDocuments(context.Context, string) ([]store.Document, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := []store.Document{}
	for _, d := range f.docs {
		out = append(out, d)
	}
	return out, nil
}

func (f *fakeDocuments) GetDocument(_ context.Context, projectID, id string) (store.Document, error) {
	d, ok := f.docs[id]
	if !ok || d.ProjectID != projectID {
		return store.Document{}, store.ErrNotFound
	}
	return d, nil
}

func (f *fakeDocuments) SaveDocumentText(_ context.Context, id string, pages []string) (store.Document, error) {
	if f.saveErr != nil {
		return store.Document{}, f.saveErr
	}
	d := f.docs[id]
	n := len(pages)
	d.PageCount = &n
	f.docs[id] = d
	f.pages = pages
	return d, nil
}

func (f *fakeDocuments) MarkDocumentFailed(_ context.Context, id, message string) (store.Document, error) {
	d := f.docs[id]
	d.Status, d.StatusMessage = "failed", message
	f.docs[id] = d
	return d, nil
}

func (f *fakeDocuments) ListPages(_ context.Context, _, _ string) ([]store.Page, error) {
	out := []store.Page{}
	for i, t := range f.pages {
		out = append(out, store.Page{PageNumber: i + 1, Text: t})
	}
	return out, nil
}

func (f *fakeDocuments) GetExtraction(_ context.Context, projectID, id string) (store.Extraction, error) {
	d, ok := f.docs[id]
	if !ok || d.ProjectID != projectID {
		return store.Extraction{}, store.ErrNotFound
	}
	return store.Extraction{Fields: []store.Field{{Name: "reference", Value: "INV-1", Source: "ai"}}, Items: []store.LineItem{}}, nil
}

// fakeJobs stands in for the background worker.
type fakeJobs struct {
	queued []string
	err    error
}

func (f *fakeJobs) Enqueue(_ context.Context, projectID, documentID string) (store.Document, error) {
	if f.err != nil {
		return store.Document{ID: documentID, ProjectID: projectID, Status: "failed", StatusMessage: "busy"}, f.err
	}
	f.queued = append(f.queued, documentID)
	return store.Document{ID: documentID, ProjectID: projectID, Status: "processing"}, nil
}

// fakeText stands in for pdftotext.
type fakeText struct {
	pages []string
	err   error
	calls int
}

func (f *fakeText) Pages(context.Context, io.Reader) ([]string, error) {
	f.calls++
	return f.pages, f.err
}

type uploadEnv struct {
	router http.Handler
	docs   *fakeDocuments
	dir    string
}

func newUploadEnv(t *testing.T) *uploadEnv {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "files")
	files, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	docs := &fakeDocuments{}
	projects := &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}}
	return &uploadEnv{
		router: NewRouter(Deps{Projects: projects, Documents: docs, Files: files}),
		docs:   docs,
		dir:    dir,
	}
}

// withText turns on reading with the given fake and returns it.
func (e *uploadEnv) withText(t *testing.T, text *fakeText) {
	t.Helper()
	e.withJobs(t, text, nil)
}

// withJobs also turns on the background model reading.
func (e *uploadEnv) withJobs(t *testing.T, text *fakeText, jobs Jobs) {
	t.Helper()
	deps := Deps{
		Projects:  &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
		Documents: e.docs,
		Files:     mustLocal(t, e.dir),
		Text:      text,
	}
	if jobs != nil {
		deps.Jobs = jobs
	}
	e.router = NewRouter(deps)
}

func (e *uploadEnv) storedFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	return names
}

// multipartBody builds a form with one file part.
func multipartBody(t *testing.T, field, filename string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	// CreateFormFile would sanitise the filename; build the header by hand so hostile
	// names reach the server exactly as an attacker could send them.
	h.Set("Content-Disposition", `form-data; name="`+field+`"; filename="`+strings.ReplaceAll(filename, `"`, `\"`)+`"`)
	h.Set("Content-Type", "application/pdf")
	part, err := mw.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	part.Write(content)
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func upload(env *uploadEnv, filename string, content []byte) *httptest.ResponseRecorder {
	body, ct := multipartBody(&testing.T{}, "file", filename, content)
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+testProject+"/documents", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	return rec
}

func samplePDF(extra int) []byte {
	return append([]byte("%PDF-1.4\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"), bytes.Repeat([]byte("x"), extra)...)
}

func TestUploadStoresAndRecordsAPDF(t *testing.T) {
	env := newUploadEnv(t)
	content := samplePDF(500)

	rec := upload(env, "Invoice 3340.pdf", content)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	if len(env.docs.added) != 1 {
		t.Fatalf("recorded %d documents, want 1", len(env.docs.added))
	}
	got := env.docs.added[0]
	sum := sha256.Sum256(content)
	if got.SHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("sha256 = %s, want the hash of the uploaded bytes", got.SHA256)
	}
	if got.SizeBytes != int64(len(content)) {
		t.Errorf("size = %d, want %d", got.SizeBytes, len(content))
	}
	if got.OriginalFilename != "Invoice 3340.pdf" || got.MimeType != "application/pdf" || got.ProjectID != testProject {
		t.Errorf("unexpected record: %+v", got)
	}
	stored, err := os.ReadFile(filepath.Join(env.dir, got.StoredName))
	if err != nil || !bytes.Equal(stored, content) {
		t.Errorf("stored bytes differ from the upload (err %v)", err)
	}
	if got.StoredName == "Invoice 3340.pdf" {
		t.Error("the uploader's filename was used on disk")
	}
	if strings.Contains(rec.Body.String(), got.StoredName) {
		t.Error("the internal stored name was sent to the browser")
	}
}

func TestUploadNeverUsesTheUploadersFilenameOnDisk(t *testing.T) {
	for _, name := range []string{
		"../../evil.pdf", `..\..\evil.pdf`, `C:\Users\x\secret.pdf`, "/etc/passwd.pdf",
		"report\x00.pdf", "line\nbreak.pdf", "",
	} {
		env := newUploadEnv(t)
		rec := upload(env, name, samplePDF(10))
		if rec.Code != http.StatusCreated && rec.Code != http.StatusBadRequest {
			t.Errorf("filename %q: status %d", name, rec.Code)
			continue
		}
		for _, f := range env.storedFiles(t) {
			if !strings.HasSuffix(f, ".pdf") || len(f) != 36 {
				t.Errorf("filename %q produced an unexpected file on disk: %q", name, f)
			}
		}
		for _, a := range env.docs.added {
			if strings.ContainsAny(a.OriginalFilename, "/\\\x00\n") {
				t.Errorf("filename %q was displayed as %q", name, a.OriginalFilename)
			}
		}
	}
}

func TestUploadRefusesNonPDFContent(t *testing.T) {
	cases := map[string][]byte{
		"a PNG renamed .pdf":          append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 100)...),
		"a text file":                 []byte("hello, I am not a PDF"),
		"HTML with a script":          []byte("<html><script>alert(1)</script></html>"),
		"an empty file":               {},
		"a file shorter than 5 bytes": []byte("%PD"),
		"PDF signature not first":     append([]byte(" \n"), samplePDF(10)...),
	}
	for label, content := range cases {
		env := newUploadEnv(t)
		rec := upload(env, "x.pdf", content)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s: status = %d, want 415", label, rec.Code)
		}
		if len(env.docs.added) != 0 || len(env.storedFiles(t)) != 0 {
			t.Errorf("%s: something was stored or recorded", label)
		}
		// This server reads PDFs only, so a real PNG is refused for that reason instead.
		want := "not a PDF"
		if label == "a PNG renamed .pdf" {
			want = "Photos cannot be read on this server"
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: message does not say what is wrong: %s", label, rec.Body.String())
		}
	}
}

func TestUploadRefusesAFileOverTheLimit(t *testing.T) {
	env := newUploadEnv(t)
	rec := upload(env, "big.pdf", samplePDF(maxUploadBytes)) // header + 20 MB: just over
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if len(env.docs.added) != 0 || len(env.storedFiles(t)) != 0 {
		t.Error("an oversize file was kept")
	}
	if !strings.Contains(rec.Body.String(), "20 MB") {
		t.Errorf("message should name the limit: %s", rec.Body.String())
	}
}

func TestUploadAcceptsAFileExactlyAtTheLimit(t *testing.T) {
	env := newUploadEnv(t)
	content := samplePDF(0)
	content = append(content, bytes.Repeat([]byte("y"), maxUploadBytes-len(content))...)
	rec := upload(env, "edge.pdf", content)
	if rec.Code != http.StatusCreated {
		t.Fatalf("a file of exactly the limit: status = %d, body %s", rec.Code, rec.Body.String())
	}
}

func TestUploadWithoutAFileField(t *testing.T) {
	env := newUploadEnv(t)
	body, ct := multipartBody(t, "attachment", "x.pdf", samplePDF(10))
	req := httptest.NewRequest(http.MethodPost, "/api/projects/"+testProject+"/documents", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("wrong field name: status = %d, want 400", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/projects/"+testProject+"/documents", strings.NewReader(`{"file":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a JSON body: status = %d, want 400", rec.Code)
	}
	if len(env.docs.added) != 0 || len(env.storedFiles(t)) != 0 {
		t.Error("something was stored")
	}
}

func TestUploadToAMissingProjectIsNotFoundAndStoresNothing(t *testing.T) {
	env := newUploadEnv(t)
	env.router = NewRouter(Deps{
		Projects:  &fakeProjects{getErr: store.ErrNotFound},
		Documents: env.docs,
		Files:     mustLocal(t, env.dir),
	})
	rec := upload(env, "x.pdf", samplePDF(10))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if len(env.storedFiles(t)) != 0 {
		t.Error("a file was stored for a project that does not exist")
	}
}

func mustLocal(t *testing.T, dir string) *storage.Local {
	t.Helper()
	l, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestUploadRemovesTheStoredFileWhenRecordingFails(t *testing.T) {
	env := newUploadEnv(t)
	env.docs.addErr = errors.New("connection to db refused at 10.0.0.5")
	rec := upload(env, "x.pdf", samplePDF(10))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if len(env.storedFiles(t)) != 0 {
		t.Error("an unrecorded file was left on disk")
	}
	if strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Error("the internal error leaked to the caller")
	}
}

func TestListDocumentsIsAnArrayEvenWhenEmpty(t *testing.T) {
	env := newUploadEnv(t)
	rec := serve(env.router, http.MethodGet, "/api/projects/"+testProject+"/documents", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"documents":[]`) {
		t.Errorf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestDownloadReturnsTheOriginalBytesSafely(t *testing.T) {
	env := newUploadEnv(t)
	content := samplePDF(300)
	if rec := upload(env, `bad"name;\r\nX-Evil: 1.pdf`, content); rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	rec := serve(env.router, http.MethodGet,
		"/api/projects/"+testProject+"/documents/22222222-2222-2222-2222-222222222222/file", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if !bytes.Equal(rec.Body.Bytes(), content) {
		t.Error("downloaded bytes differ from what was uploaded")
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/pdf" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("missing safety headers: %v", h)
	}
	if h.Get("X-Evil") != "" || strings.ContainsAny(h.Get("Content-Disposition"), "\r\n") {
		t.Errorf("a filename injected a header: %q", h.Get("Content-Disposition"))
	}
}

func TestDownloadOfMissingThingsIsNotFound(t *testing.T) {
	env := newUploadEnv(t)
	base := "/api/projects/" + testProject + "/documents/"
	for _, path := range []string{
		base + "22222222-2222-2222-2222-222222222222/file", // no such document
		base + "not-a-uuid/file",
		"/api/projects/other-project/documents/22222222-2222-2222-2222-222222222222/file",
	} {
		if rec := serve(env.router, http.MethodGet, path, ""); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}

	// A record whose file has gone missing from storage is reported plainly.
	upload(env, "x.pdf", samplePDF(10))
	for _, f := range env.storedFiles(t) {
		os.Remove(filepath.Join(env.dir, f))
	}
	rec := serve(env.router, http.MethodGet, base+"22222222-2222-2222-2222-222222222222/file", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "missing") {
		t.Errorf("a missing stored file: status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestCleanFilename(t *testing.T) {
	long := strings.Repeat("é", 300) + ".pdf"
	cases := map[string]string{
		"Invoice 3340.pdf":      "Invoice 3340.pdf",
		"  spaced.pdf  ":        "spaced.pdf",
		"../../evil.pdf":        "evil.pdf",
		`C:\Users\x\secret.pdf`: "secret.pdf",
		"a\x00b\nc.pdf":         "abc.pdf",
		"":                      "document.pdf",
		"..":                    "document.pdf",
		"folder/":               "document.pdf",
		"Ọlá block – plan.pdf":  "Ọlá block – plan.pdf",
	}
	for in, want := range cases {
		if got := cleanFilename(in); got != want {
			t.Errorf("cleanFilename(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanFilename(long); len([]rune(got)) != maxFilenameLength {
		t.Errorf("a long name was cut to %d characters, want %d", len([]rune(got)), maxFilenameLength)
	}
}

func TestDocumentRoutesAreAbsentWithoutStorage(t *testing.T) {
	router := NewRouter(Deps{Projects: &fakeProjects{}, Documents: &fakeDocuments{}})
	rec := serve(router, http.MethodGet, "/api/projects/"+testProject+"/documents", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when storage is not configured", rec.Code)
	}
}

func TestUploadReadsTheTextAndRecordsThePageCount(t *testing.T) {
	env := newUploadEnv(t)
	env.withText(t, &fakeText{pages: []string{"page one", "page two"}})

	rec := upload(env, "x.pdf", samplePDF(10))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	body := decode(t, rec)
	if body["pageCount"] != float64(2) || body["status"] != "uploaded" {
		t.Errorf("response = %v, want pageCount 2 and status uploaded", body)
	}
	if len(env.docs.pages) != 2 || env.docs.pages[1] != "page two" {
		t.Errorf("saved pages = %v", env.docs.pages)
	}
}

func TestAnUnreadableFileIsKeptAndMarkedFailedWithAReason(t *testing.T) {
	cases := map[string]struct {
		err  error
		want string
	}{
		"damaged or protected": {pdftext.ErrUnreadable, "could not be opened"},
		"a scan":               {pdftext.ErrNoText, "Upload a photo of each page instead"},
		"our own problem":      {errors.New("exec: pdftotext: not found"), "Try uploading it again"},
	}
	for label, c := range cases {
		env := newUploadEnv(t)
		env.withText(t, &fakeText{err: c.err})
		rec := upload(env, "x.pdf", samplePDF(10))
		if rec.Code != http.StatusCreated {
			t.Errorf("%s: status = %d; the upload itself succeeded, so it must not be refused", label, rec.Code)
			continue
		}
		body := decode(t, rec)
		if body["status"] != "failed" || !strings.Contains(body["statusMessage"].(string), c.want) {
			t.Errorf("%s: response = %v", label, body)
		}
		if len(env.storedFiles(t)) != 1 || len(env.docs.added) != 1 {
			t.Errorf("%s: the original must still be kept", label)
		}
		if strings.Contains(rec.Body.String(), "exec:") {
			t.Errorf("%s: an internal error leaked to the caller", label)
		}
	}
}

func TestAFailureToSaveTextMarksTheDocumentFailed(t *testing.T) {
	env := newUploadEnv(t)
	env.docs.saveErr = errors.New("db down")
	env.withText(t, &fakeText{pages: []string{"x"}})
	body := decode(t, upload(env, "x.pdf", samplePDF(10)))
	if body["status"] != "failed" {
		t.Errorf("response = %v, want failed", body)
	}
}

func TestListPagesReturnsTheTextInOrder(t *testing.T) {
	env := newUploadEnv(t)
	env.withText(t, &fakeText{pages: []string{"first", "second"}})
	upload(env, "x.pdf", samplePDF(10))

	rec := serve(env.router, http.MethodGet,
		"/api/projects/"+testProject+"/documents/22222222-2222-2222-2222-222222222222/pages", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"pageNumber":1,"text":"first"`) || !strings.Contains(body, `"pageNumber":2,"text":"second"`) {
		t.Errorf("body = %s", body)
	}
	if rec := serve(env.router, http.MethodGet,
		"/api/projects/"+testProject+"/documents/nope/pages", ""); rec.Code != http.StatusNotFound {
		t.Errorf("pages of a missing document = %d, want 404", rec.Code)
	}
}

func TestAReadableUploadIsQueuedForTheModel(t *testing.T) {
	env := newUploadEnv(t)
	jobs := &fakeJobs{}
	env.withJobs(t, &fakeText{pages: []string{"page"}}, jobs)

	body := decode(t, upload(env, "x.pdf", samplePDF(10)))
	if body["status"] != "processing" {
		t.Errorf("response = %v, want status processing", body)
	}
	if len(jobs.queued) != 1 {
		t.Errorf("queued = %v, want the new document", jobs.queued)
	}
}

func TestAnUnreadableUploadIsNeverSentToTheModel(t *testing.T) {
	env := newUploadEnv(t)
	jobs := &fakeJobs{}
	env.withJobs(t, &fakeText{err: pdftext.ErrNoText}, jobs)
	body := decode(t, upload(env, "x.pdf", samplePDF(10)))
	if body["status"] != "failed" || len(jobs.queued) != 0 {
		t.Errorf("response = %v, queued = %v; a document with no text must not reach the model", body, jobs.queued)
	}
}

func TestAFullQueueDoesNotLoseTheUpload(t *testing.T) {
	env := newUploadEnv(t)
	env.withJobs(t, &fakeText{pages: []string{"page"}}, &fakeJobs{err: errors.New("queue full")})
	rec := upload(env, "x.pdf", samplePDF(10))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d; the file is stored, so the upload succeeded", rec.Code)
	}
	if body := decode(t, rec); body["status"] != "failed" {
		t.Errorf("response = %v", body)
	}
	if len(env.storedFiles(t)) != 1 {
		t.Error("the original must be kept")
	}
}

func TestExtractEndpointQueuesAndRefusesWhenBusyOrUnreadable(t *testing.T) {
	env := newUploadEnv(t)
	jobs := &fakeJobs{}
	env.withJobs(t, &fakeText{pages: []string{"page"}}, nil) // upload without queueing
	upload(env, "x.pdf", samplePDF(10))
	env.withJobs(t, &fakeText{pages: []string{"page"}}, jobs)
	path := "/api/projects/" + testProject + "/documents/22222222-2222-2222-2222-222222222222/extract"

	if rec := serve(env.router, http.MethodPost, path, ""); rec.Code != http.StatusAccepted || len(jobs.queued) != 1 {
		t.Errorf("status = %d, queued %v; want 202 and one queued", rec.Code, jobs.queued)
	}

	d := env.docs.docs["22222222-2222-2222-2222-222222222222"]
	d.Status = "processing"
	env.docs.docs[d.ID] = d
	if rec := serve(env.router, http.MethodPost, path, ""); rec.Code != http.StatusConflict {
		t.Errorf("a document already being read: status = %d, want 409", rec.Code)
	}

	d.Status, d.PageCount = "failed", nil
	env.docs.docs[d.ID] = d
	if rec := serve(env.router, http.MethodPost, path, ""); rec.Code != http.StatusConflict {
		t.Errorf("a document with no text: status = %d, want 409", rec.Code)
	}
	if rec := serve(env.router, http.MethodPost, "/api/projects/"+testProject+"/documents/nope/extract", ""); rec.Code != http.StatusNotFound {
		t.Errorf("a missing document: status = %d, want 404", rec.Code)
	}
}

func TestExtractRouteIsAbsentWithoutAModel(t *testing.T) {
	env := newUploadEnv(t)
	path := "/api/projects/" + testProject + "/documents/22222222-2222-2222-2222-222222222222/extract"
	if rec := serve(env.router, http.MethodPost, path, ""); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d; without a model there is nothing to ask for", rec.Code)
	}
}

func TestGetExtraction(t *testing.T) {
	env := newUploadEnv(t)
	upload(env, "x.pdf", samplePDF(10))
	rec := serve(env.router, http.MethodGet,
		"/api/projects/"+testProject+"/documents/22222222-2222-2222-2222-222222222222/extraction", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"fields":[`) || !strings.Contains(rec.Body.String(), `"lineItems":[]`) {
		t.Errorf("status %d body %s", rec.Code, rec.Body.String())
	}
	if rec := serve(env.router, http.MethodGet,
		"/api/projects/other/documents/22222222-2222-2222-2222-222222222222/extraction", ""); rec.Code != http.StatusNotFound {
		t.Errorf("another project's document: status = %d, want 404", rec.Code)
	}
}
