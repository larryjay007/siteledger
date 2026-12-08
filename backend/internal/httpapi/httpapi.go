// Package httpapi holds the server's routes and their handlers.
package httpapi

import (
	"encoding/json"
	"log"
	"net/http"
)

// NewRouter builds the table that maps a request ("GET /api/health") to the function
// that answers it.
//
// Since Go 1.22 the standard library router understands the HTTP method and path
// parameters such as "/api/projects/{id}", so no third-party router is needed.
// A request that matches a path but not its method gets "405 Method Not Allowed"
// automatically.
func NewRouter() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handleHealth)
	return mux
}

// handleHealth answers "is the server up?". The frontend and, later, the hosting
// platform use it to check that the service is alive.
func handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "siteledger-api",
	})
}

// writeJSON sends body as JSON with the given status code.
//
// The order matters: headers must be set before WriteHeader, and WriteHeader must come
// before the body, because once the status line is sent it cannot be changed.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		// The status is already sent, so all we can do is record the problem.
		log.Printf("writing JSON response: %v", err)
	}
}
