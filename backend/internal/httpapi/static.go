package httpapi

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// spaHandler serves the built frontend from dir.
//
// A request for a file that exists (a script, a stylesheet, an icon) gets that file. Any other
// address that is not an API address, for example /projects/123 typed into the browser or
// reloaded, gets index.html, because the page's own router decides what to show. An API
// address that does not exist gets a plain 404 in the API's JSON shape: it must never be
// answered with a web page, or a client would try to read HTML as data.
func spaHandler(files fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "That address does not accept this kind of request.")
			return
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "That address does not exist.")
			return
		}

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		// fs.ValidPath refuses "..", so a request cannot climb out of the folder.
		if !fs.ValidPath(name) {
			writeError(w, http.StatusNotFound, "That address does not exist.")
			return
		}
		if info, err := fs.Stat(files, name); err != nil || info.IsDir() {
			name = "index.html"
		}

		switch {
		case name == "index.html":
			// The page itself must always be fetched fresh: it names the current script files.
			w.Header().Set("Cache-Control", "no-cache")
		case strings.HasPrefix(name, "assets/"):
			// Vite puts a content hash in these names, so a changed file gets a new name.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFileFS(w, r, files, name)
	})
}
