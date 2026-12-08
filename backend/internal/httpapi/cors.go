package httpapi

import (
	"net/http"
	"strings"
)

// withCORS lets the pages of the listed origins call this API from a browser.
//
// Why it exists: when the frontend is hosted at one address (Vercel) and the API at another (Render),
// a browser refuses to let the page read the API's answers unless the API says that origin is welcome.
// The rules here are deliberately narrow:
//   - only exact origins from the list are allowed (never "*"), so a stranger's page cannot use the API
//     from a visitor's browser;
//   - no cookies or credentials are allowed (the API has no login to protect);
//   - requests without an Origin header (this server's own pages, curl, health checks) pass untouched.
func withCORS(allowed []string, next http.Handler) http.Handler {
	if len(allowed) == 0 {
		return next
	}
	ok := make(map[string]bool, len(allowed))
	for _, o := range allowed {
		ok[strings.ToLower(o)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			next.ServeHTTP(w, r)
			return
		}
		// Whatever is answered depends on the Origin header, so caches must keep copies per origin.
		w.Header().Add("Vary", "Origin")
		preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
		if !ok[strings.ToLower(origin)] {
			if preflight {
				writeError(w, http.StatusForbidden, "This address is not allowed to use the API.")
				return
			}
			next.ServeHTTP(w, r) // no CORS headers: the browser will not hand the answer to that page
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Expose-Headers", "Content-Disposition")
		if preflight {
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
