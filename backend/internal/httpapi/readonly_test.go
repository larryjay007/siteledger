package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"siteledger/internal/storage"
	"siteledger/internal/store"
)

// The shared demo is read-only: however many visitors use the live site, it must stay exactly as the
// first visitor saw it. These tests drive every route that writes and check that a read-only project
// refuses it with an explanation and that nothing reached the store.

const demoProject = testProject

type readOnlyEnv struct {
	router http.Handler
	docs   *fakeDocuments
	jobs   *fakeJobs
	ms     *fakeMatchStore
	disc   *fakeDiscrepancies
	dir    string
}

func newReadOnlyEnv(t *testing.T, readOnly bool) *readOnlyEnv {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "files")
	docs := &fakeDocuments{docs: map[string]store.Document{
		"22222222-2222-2222-2222-222222222222": {ID: "22222222-2222-2222-2222-222222222222", ProjectID: demoProject, OriginalFilename: "invoice.pdf", Status: "verified"},
	}}
	pages := 1
	d := docs.docs["22222222-2222-2222-2222-222222222222"]
	d.PageCount = &pages
	docs.docs[d.ID] = d
	jobs := &fakeJobs{}
	ms := &fakeMatchStore{}
	disc := newFakeDiscrepancies()
	disc.byFP["fp1"] = &store.Discrepancy{ID: "disc-fp1", Fingerprint: "fp1", Status: store.StatusNeedsReview, Active: true}
	disc.order = []string{"fp1"}
	return &readOnlyEnv{
		router: NewRouter(Deps{
			Projects:      &fakeProjects{getValue: store.Project{ID: demoProject, Name: "Lekki", ReadOnly: readOnly}},
			Documents:     docs,
			Files:         mustLocal(t, dir),
			Text:          &fakeText{pages: []string{"page"}},
			Jobs:          jobs,
			Matches:       ms,
			Discrepancies: disc,
		}),
		docs: docs, jobs: jobs, ms: ms, disc: disc, dir: dir,
	}
}

type writeRoute struct {
	name, method, path, body string
	upload                   bool
}

func writeRoutes() []writeRoute {
	p := "/api/projects/" + demoProject
	doc := p + "/documents/22222222-2222-2222-2222-222222222222"
	return []writeRoute{
		{name: "upload a file", method: http.MethodPost, path: p + "/documents", upload: true},
		{name: "read again", method: http.MethodPost, path: doc + "/extract"},
		{name: "correct a header value", method: http.MethodPut, path: doc + "/fields/reference", body: `{"value":"CHANGED"}`},
		{name: "add a row", method: http.MethodPost, path: doc + "/line-items", body: `{"description":"Cement","quantity":"1"}`},
		{name: "correct a row", method: http.MethodPut, path: doc + "/line-items/33333333-3333-3333-3333-333333333333", body: `{"description":"Cement","quantity":"1"}`},
		{name: "delete a row", method: http.MethodDelete, path: doc + "/line-items/33333333-3333-3333-3333-333333333333"},
		{name: "choose the type", method: http.MethodPut, path: doc + "/type", body: `{"docType":"invoice"}`},
		{name: "confirm the document", method: http.MethodPost, path: doc + "/verify"},
		{name: "decide a match", method: http.MethodPut, path: p + "/matches/decisions", body: `{"documentId":"22222222-2222-2222-2222-222222222222","transactionKey":"po:A","decision":"confirmed"}`},
		{name: "undo a match decision", method: http.MethodDelete, path: p + "/matches/decisions", body: `{"documentId":"22222222-2222-2222-2222-222222222222","transactionKey":"po:A"}`},
		{name: "set a finding's status", method: http.MethodPut, path: p + "/discrepancies/disc-fp1/status", body: `{"status":"resolved","note":"done"}`},
		{name: "add a note", method: http.MethodPost, path: p + "/discrepancies/disc-fp1/notes", body: `{"note":"hello"}`},
	}
}

func (r writeRoute) do(t *testing.T, router http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if r.upload {
		body, ct := multipartBody(t, "file", "new.pdf", []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"))
		req = httptest.NewRequest(r.method, r.path, body)
		req.Header.Set("Content-Type", ct)
	} else {
		req = httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
		if r.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestEveryRouteThatWritesRefusesAReadOnlyProject(t *testing.T) {
	for _, route := range writeRoutes() {
		t.Run(route.name, func(t *testing.T) {
			env := newReadOnlyEnv(t, true)
			rec := route.do(t, env.router)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s: status = %d, want 403 (body %s)", route.name, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "shared demo") || !strings.Contains(rec.Body.String(), "own copy") {
				t.Errorf("%s: the refusal should say why and what to do: %s", route.name, rec.Body.String())
			}
			// Nothing may have reached the store, the files or the queue.
			if len(env.docs.calls) != 0 || len(env.docs.added) != 0 || len(env.jobs.queued) != 0 ||
				len(env.ms.saved) != 0 || len(env.ms.deleted) != 0 || len(env.disc.events) != 0 {
				t.Errorf("%s: a refused request still changed something: docs %v added %d queued %v matches %v/%v events %v",
					route.name, env.docs.calls, len(env.docs.added), env.jobs.queued, env.ms.saved, env.ms.deleted, env.disc.events)
			}
			if st := env.disc.byFP["fp1"].Status; st != store.StatusNeedsReview {
				t.Errorf("%s: the finding's status changed to %s", route.name, st)
			}
			if entries, _ := os.ReadDir(env.dir); len(entries) != 0 {
				t.Errorf("%s: a file was stored for a refused upload", route.name)
			}
		})
	}
}

// Without this, the test above could pass for the wrong reason (a route that never worked).
func TestTheSameRequestsWorkOnAnOrdinaryProject(t *testing.T) {
	for _, route := range writeRoutes() {
		t.Run(route.name, func(t *testing.T) {
			env := newReadOnlyEnv(t, false)
			rec := route.do(t, env.router)
			if rec.Code == http.StatusForbidden || rec.Code >= 500 {
				t.Fatalf("%s: an ordinary project answered %d (body %s)", route.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestAReadOnlyProjectCanStillBeReadAndANewProjectCreated(t *testing.T) {
	env := newReadOnlyEnv(t, true)
	p := "/api/projects/" + demoProject
	for _, path := range []string{p, p + "/documents", p + "/documents/22222222-2222-2222-2222-222222222222", p + "/documents/22222222-2222-2222-2222-222222222222/extraction", p + "/matches", p + "/reconciliation", p + "/dashboard"} {
		rec := serve(env.router, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200 (%s)", path, rec.Code, rec.Body.String())
		}
	}
	if rec := serve(env.router, http.MethodGet, p, ""); !strings.Contains(rec.Body.String(), `"readOnly":true`) {
		t.Errorf("the project should say it is read-only: %s", rec.Body.String())
	}
	if rec := serve(env.router, http.MethodPost, "/api/projects", `{"name":"Mine"}`); rec.Code != http.StatusCreated {
		t.Errorf("creating a project = %d, want 201", rec.Code)
	}
}

func TestAWriteToAMissingProjectIsStillNotFound(t *testing.T) {
	router := NewRouter(Deps{Projects: &fakeProjects{getErr: store.ErrNotFound}, Documents: &fakeDocuments{}, Files: mustLocal(t, t.TempDir())})
	rec := serve(router, http.MethodPut, "/api/projects/"+demoProject+"/documents/22222222-2222-2222-2222-222222222222/fields/reference", `{"value":"x"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// ---- copying the demo ----

type fakeCopier struct {
	calls   int
	name    string
	desc    string
	names   map[string]string
	err     error
	created store.Project
}

func (f *fakeCopier) CopyProject(_ context.Context, _, name, description string, names map[string]string) (store.Project, error) {
	f.calls++
	f.name, f.desc, f.names = name, description, names
	if f.err != nil {
		return store.Project{}, f.err
	}
	return f.created, nil
}

type copyEnv struct {
	router http.Handler
	files  *storage.Local
	dir    string
	copier *fakeCopier
}

func newCopyEnv(t *testing.T, project store.Project, withFiles bool) *copyEnv {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "files")
	files := mustLocal(t, dir)
	docs := &fakeDocuments{docs: map[string]store.Document{}}
	for _, n := range []string{"aaaa0000aaaa0000.pdf", "bbbb0000bbbb0000.pdf"} {
		id := strings.Repeat(n[:1], 8) + "-0000-0000-0000-000000000000"
		docs.docs[id] = store.Document{ID: id, ProjectID: project.ID, StoredName: n, OriginalFilename: n}
		if withFiles {
			if err := files.Put(context.Background(), n, strings.NewReader("%PDF-bytes of "+n)); err != nil {
				t.Fatal(err)
			}
		}
	}
	cp := &fakeCopier{created: store.Project{ID: "99999999-9999-9999-9999-999999999999", Name: "Copy"}}
	return &copyEnv{
		router: NewRouter(Deps{Projects: &fakeProjects{getValue: project}, Documents: docs, Files: files, Copier: cp}),
		files:  files, dir: dir, copier: cp,
	}
}

func (e *copyEnv) stored(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, en := range entries {
		b, _ := os.ReadFile(filepath.Join(e.dir, en.Name()))
		out[en.Name()] = string(b)
	}
	return out
}

func TestCopyingTheDemoCopiesItsFilesUnderNewNamesAndMakesAProject(t *testing.T) {
	env := newCopyEnv(t, store.Project{ID: demoProject, Name: "Lekki Phase 2 (SYNTHETIC DEMO)", Description: "Demo.", ReadOnly: true}, true)
	rec := serve(env.router, http.MethodPost, "/api/projects/"+demoProject+"/copy", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/api/projects/99999999-9999-9999-9999-999999999999" {
		t.Errorf("Location = %q", got)
	}
	if env.copier.calls != 1 || !strings.Contains(env.copier.name, "Lekki Phase 2 (SYNTHETIC DEMO)") || !strings.Contains(strings.ToLower(env.copier.name), "copy") {
		t.Errorf("copier called %d times with name %q", env.copier.calls, env.copier.name)
	}
	if len(env.copier.names) != 2 {
		t.Fatalf("names = %v, want one new name per document", env.copier.names)
	}
	files := env.stored(t)
	if len(files) != 4 {
		t.Fatalf("storage holds %d files, want the 2 originals and their 2 copies: %v", len(files), files)
	}
	for old, fresh := range env.copier.names {
		if old == fresh || !strings.HasSuffix(fresh, ".pdf") {
			t.Errorf("new name %q for %q must be different and a .pdf", fresh, old)
		}
		if files[fresh] != "%PDF-bytes of "+old || files[old] != "%PDF-bytes of "+old {
			t.Errorf("copy of %s holds %q, the original holds %q", old, files[fresh], files[old])
		}
	}
}

func TestOnlyTheReadOnlyDemoCanBeCopied(t *testing.T) {
	env := newCopyEnv(t, store.Project{ID: demoProject, Name: "Somebody's project"}, true)
	rec := serve(env.router, http.MethodPost, "/api/projects/"+demoProject+"/copy", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	if env.copier.calls != 0 || len(env.stored(t)) != 2 {
		t.Errorf("a refused copy still did something: %d calls, %d files", env.copier.calls, len(env.stored(t)))
	}
}

func TestCopyingAMissingProjectIsNotFound(t *testing.T) {
	router := NewRouter(Deps{Projects: &fakeProjects{getErr: store.ErrNotFound}, Documents: &fakeDocuments{}, Files: mustLocal(t, t.TempDir()), Copier: &fakeCopier{}})
	if rec := serve(router, http.MethodPost, "/api/projects/"+demoProject+"/copy", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestAFailedCopyLeavesNoStrayFiles(t *testing.T) {
	env := newCopyEnv(t, store.Project{ID: demoProject, Name: "Demo", ReadOnly: true}, true)
	env.copier.err = errors.New("the database said no")
	rec := serve(env.router, http.MethodPost, "/api/projects/"+demoProject+"/copy", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "database said no") {
		t.Errorf("the reason must stay in the log: %s", rec.Body.String())
	}
	if files := env.stored(t); len(files) != 2 {
		t.Errorf("storage holds %d files after a failed copy, want only the 2 originals: %v", len(files), files)
	}
}

func TestACopyWhoseSourceFileIsMissingFailsCleanly(t *testing.T) {
	env := newCopyEnv(t, store.Project{ID: demoProject, Name: "Demo", ReadOnly: true}, false)
	rec := serve(env.router, http.MethodPost, "/api/projects/"+demoProject+"/copy", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (%s)", rec.Code, rec.Body.String())
	}
	if env.copier.calls != 0 || len(env.stored(t)) != 0 {
		t.Errorf("a copy with a missing source file must stop before the database: %d calls, %d files", env.copier.calls, len(env.stored(t)))
	}
}

func TestACopyOfAnOverlongNameStaysWithinTheLimit(t *testing.T) {
	long := strings.Repeat("é", maxNameLength)
	env := newCopyEnv(t, store.Project{ID: demoProject, Name: long, ReadOnly: true}, true)
	rec := serve(env.router, http.MethodPost, "/api/projects/"+demoProject+"/copy", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if n := len([]rune(env.copier.name)); n > maxNameLength || n == 0 {
		t.Errorf("copy name has %d characters, want 1..%d", n, maxNameLength)
	}
	if !strings.HasPrefix(env.copier.name, strings.Repeat("é", 10)) {
		t.Errorf("the copy's name should keep the start of the original's: %q", env.copier.name)
	}
}

// A route added later that writes must not forget to be guarded. This reads the router's source and
// fails on any POST, PUT or DELETE route that is neither wrapped in h.writable nor on the short list
// of routes that are meant to work on a read-only project.
func TestNoRouteThatWritesIsLeftUnguarded(t *testing.T) {
	src, err := os.ReadFile("httpapi.go")
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{
		`"POST /api/projects"`:           true, // creating a project
		`"POST /api/projects/{id}/copy"`: true, // copying the demo is what a read-only project is for
	}
	routes := 0
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "mux.HandleFunc(") {
			continue
		}
		pattern := line[len("mux.HandleFunc("):strings.Index(line, ",")]
		if !strings.HasPrefix(pattern, `"POST `) && !strings.HasPrefix(pattern, `"PUT `) && !strings.HasPrefix(pattern, `"DELETE `) {
			continue
		}
		routes++
		if !strings.Contains(line, "h.writable(") && !allowed[pattern] {
			t.Errorf("%s writes but is not guarded by h.writable: a read-only project could be changed through it", pattern)
		}
	}
	if routes < 14 {
		t.Errorf("found only %d routes that write; the scan is not reading the router", routes)
	}
}
