package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"siteledger/internal/store"
)

func newWebRouter(t *testing.T) http.Handler {
	t.Helper()
	return NewRouter(Deps{
		Projects: &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
		Web: fstest.MapFS{
			"index.html":        {Data: []byte("<html>INDEX</html>")},
			"assets/app-abc.js": {Data: []byte("console.log('app')")},
			"favicon.svg":       {Data: []byte("<svg/>")},
			"secret/notes.txt":  {Data: []byte("not a page")},
		},
	})
}

func TestTheServerServesThePagesAndFallsBackToIndexForPageAddresses(t *testing.T) {
	h := newWebRouter(t)

	rec := call(h, "GET", "/", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX") || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("/: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
	}
	// A page address typed or reloaded in the browser: the page's own router handles it.
	for _, path := range []string{"/projects", "/projects/abc", "/projects/abc/documents/def", "/no/such/page"} {
		if rec := call(h, "GET", path, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX") {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Body)
		}
	}
	// A real file is served as itself, with long caching for hashed assets only.
	rec = call(h, "GET", "/assets/app-abc.js", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "console.log") || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("asset: %d %q %q", rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
	}
	if rec := call(h, "GET", "/favicon.svg", ""); rec.Code != 200 || strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("favicon: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	// A missing asset falls back to the page, which the browser then fails to run: acceptable,
	// and it never reveals anything about the folder.
	if rec := call(h, "HEAD", "/", ""); rec.Code != 200 {
		t.Errorf("HEAD: %d", rec.Code)
	}
}

func TestAnUnknownAPIAddressIsAJSON404NeverAWebPage(t *testing.T) {
	h := newWebRouter(t)
	for _, path := range []string{"/api", "/api/", "/api/nope", "/api/projects/x/nothing"} {
		rec := call(h, "GET", path, "")
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "INDEX") || !strings.Contains(rec.Header().Get("Content-Type"), "json") {
			t.Errorf("%s: %d %q %q", path, rec.Code, rec.Body, rec.Header().Get("Content-Type"))
		}
	}
	// The real API still works beside the pages.
	if rec := call(h, "GET", "/api/health", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "siteledger-api") {
		t.Errorf("health: %d %q", rec.Code, rec.Body)
	}
	if rec := call(h, "GET", "/api/projects", ""); rec.Code == 200 && strings.Contains(rec.Body.String(), "INDEX") {
		t.Error("an API route answered with the page")
	}
}

func TestPagesRefuseWritesAndPathTricks(t *testing.T) {
	h := newWebRouter(t)
	if rec := call(h, "POST", "/projects", "x"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST to a page address: %d", rec.Code)
	}
	for _, path := range []string{"/../secret/notes.txt", "/%2e%2e/secret/notes.txt", "/assets/../../etc/passwd", "//etc/passwd"} {
		rec := call(h, "GET", path, "")
		if strings.Contains(rec.Body.String(), "not a page") {
			t.Errorf("%s leaked a file: %q", path, rec.Body)
		}
	}
	// Folders are never listed.
	if rec := call(h, "GET", "/assets/", ""); strings.Contains(rec.Body.String(), "app-abc.js") {
		t.Errorf("a folder listing was served: %q", rec.Body)
	}
}

func TestWithoutAWebFolderOnlyTheAPIIsServed(t *testing.T) {
	h := NewRouter(Deps{Projects: &fakeProjects{}})
	if rec := call(h, "GET", "/", ""); rec.Code != http.StatusNotFound {
		t.Errorf("/ without a web folder: %d", rec.Code)
	}
}
