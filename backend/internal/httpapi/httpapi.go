// Package httpapi holds the server's routes and their handlers.
package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"time"

	"siteledger/internal/pdftext"
	"siteledger/internal/storage"
	"siteledger/internal/store"
)

// ProjectStore is what the handlers need from the database layer.
//
// Declaring it here, where it is used, keeps this package independent of PostgreSQL:
// the real *store.Store satisfies it, and the tests use a small fake instead.
type ProjectStore interface {
	CreateProject(ctx context.Context, name, description string) (store.Project, error)
	ListProjects(ctx context.Context) ([]store.Project, error)
	GetProject(ctx context.Context, id string) (store.Project, error)
}

// PhotoReader writes out the text of a photographed page (see package photo).
type PhotoReader interface {
	Page(ctx context.Context, mimeType string, data []byte) (string, error)
}

// Jobs queues documents for the model to read in the background.
type Jobs interface {
	// Enqueue marks the document as being read and queues it. It returns the document as updated.
	Enqueue(ctx context.Context, projectID, documentID string) (store.Document, error)
}

// Pinger reports whether the database is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Deps are the things the handlers depend on. A nil field switches that feature off.
type Deps struct {
	Projects  ProjectStore
	Documents DocumentStore
	Files     storage.Storage
	// Text reads the text of uploaded PDFs. When nil, uploads are stored but not read.
	Text pdftext.Extractor
	// Photos writes out the text of photographed pages. When nil, photos are refused at upload.
	Photos PhotoReader
	// Jobs queues a document to be read by the model. When nil, documents are not sent to it.
	Jobs Jobs
	// Matches keeps a person's decisions about suggested matches. When nil, matching is off.
	Matches MatchStore
	// Discrepancies keeps the reconciler's findings and a person's status for each. When nil,
	// findings are shown but not recorded.
	Discrepancies DiscrepancyStore
	// Investigations keeps the Investigator agent's runs. When nil, investigations are off.
	Investigations InvestigationStore
	// Investigator runs investigations. When nil, stored investigations can be read but none can be started.
	Investigator *Investigator
	// Now tells the handlers what day it is, so a promised delivery date can be called overdue. When nil, the
	// clock is used; tests give it a fixed day.
	Now func() time.Time
	// Copier makes an editable copy of the read-only demo. When nil, copying is off.
	Copier   Copier
	Database Pinger
	// Web is the built frontend. When set, the server also serves the pages, so one program and
	// one address are all a deployment needs. When nil, only the API is served (local development
	// serves the pages with Vite).
	Web fs.FS
	// AllowedOrigins are the other web addresses whose pages may call the API from a browser (for example
	// the frontend hosted on Vercel). Empty means only this server's own pages.
	AllowedOrigins []string
}

type handlers struct {
	deps Deps
}

// today is the current time, from Deps.Now when it is set.
func (h *handlers) today() time.Time {
	if h.deps.Now != nil {
		return h.deps.Now()
	}
	return time.Now()
}

// NewRouter builds the table that maps a request ("GET /api/health") to the function
// that answers it.
//
// Since Go 1.22 the standard library router understands the HTTP method and path
// parameters such as "/api/projects/{id}", so no third-party router is needed.
// A request that matches a path but not its method gets "405 Method Not Allowed"
// automatically.
func NewRouter(deps Deps) http.Handler {
	h := &handlers{deps: deps}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", h.health)
	// The front page's "try it": runs the reconciliation engine on four typed quantities. No data involved.
	mux.HandleFunc("GET /api/playground/reconcile", h.playground)
	if deps.Projects != nil {
		mux.HandleFunc("POST /api/projects", h.createProject)
		mux.HandleFunc("GET /api/projects", h.listProjects)
		mux.HandleFunc("GET /api/projects/{id}", h.getProject)
		// Documents belong to a project, so they need both stores and the file storage.
		if deps.Documents != nil && deps.Files != nil {
			if deps.Copier != nil {
				mux.HandleFunc("POST /api/projects/{id}/copy", h.copyProject)
			}
			mux.HandleFunc("POST /api/projects/{id}/documents", h.writable(h.uploadDocument))
			mux.HandleFunc("GET /api/projects/{id}/documents", h.listDocuments)
			mux.HandleFunc("GET /api/projects/{id}/documents/{docId}", h.getDocument)
			mux.HandleFunc("GET /api/projects/{id}/documents/{docId}/file", h.downloadDocument)
			mux.HandleFunc("GET /api/projects/{id}/documents/{docId}/pages", h.listPages)
			mux.HandleFunc("GET /api/projects/{id}/documents/{docId}/extraction", h.getExtraction)
			mux.HandleFunc("PUT /api/projects/{id}/documents/{docId}/fields/{name}", h.writable(h.setField))
			mux.HandleFunc("POST /api/projects/{id}/documents/{docId}/line-items", h.writable(h.addLineItem))
			mux.HandleFunc("PUT /api/projects/{id}/documents/{docId}/line-items/{itemId}", h.writable(h.updateLineItem))
			mux.HandleFunc("DELETE /api/projects/{id}/documents/{docId}/line-items/{itemId}", h.writable(h.deleteLineItem))
			mux.HandleFunc("PUT /api/projects/{id}/documents/{docId}/type", h.writable(h.setDocumentType))
			mux.HandleFunc("POST /api/projects/{id}/documents/{docId}/verify", h.writable(h.verifyDocument))
			if deps.Jobs != nil {
				mux.HandleFunc("POST /api/projects/{id}/documents/{docId}/extract", h.writable(h.extractDocument))
			}
			if deps.Matches != nil {
				mux.HandleFunc("GET /api/projects/{id}/matches", h.getMatches)
				mux.HandleFunc("PUT /api/projects/{id}/matches/decisions", h.writable(h.decideMatch))
				mux.HandleFunc("DELETE /api/projects/{id}/matches/decisions", h.writable(h.undoMatchDecision))
				mux.HandleFunc("GET /api/projects/{id}/reconciliation", h.getReconciliation)
				if deps.Discrepancies != nil {
					mux.HandleFunc("GET /api/projects/{id}/discrepancies", h.listDiscrepancies)
					mux.HandleFunc("GET /api/projects/{id}/discrepancies/{discId}", h.getDiscrepancy)
					mux.HandleFunc("PUT /api/projects/{id}/discrepancies/{discId}/status", h.writable(h.setDiscrepancyStatus))
					mux.HandleFunc("POST /api/projects/{id}/discrepancies/{discId}/notes", h.writable(h.addDiscrepancyNote))
					mux.HandleFunc("GET /api/projects/{id}/dashboard", h.getDashboard)
					if deps.Investigations != nil {
						mux.HandleFunc("GET /api/projects/{id}/discrepancies/{discId}/investigations", h.listInvestigations)
						mux.HandleFunc("POST /api/projects/{id}/discrepancies/{discId}/investigations", h.writable(h.startInvestigation))
						mux.HandleFunc("GET /api/projects/{id}/investigations/{invId}", h.getInvestigation)
					}
				}
			}
		}
	}
	if deps.Web != nil {
		mux.Handle("/", spaHandler(deps.Web))
	}
	return withSecurityHeaders(withCORS(deps.AllowedOrigins, withRateLimit(newLimiter(defaultRateLimits, time.Now), mux)))
}

// health answers "is the server up, and can it reach its database?". The frontend and,
// later, the hosting platform use it.
func (h *handlers) health(w http.ResponseWriter, r *http.Request) {
	body := map[string]string{
		"status":  "ok",
		"service": "siteledger-api",
	}
	status := http.StatusOK

	if h.deps.Database != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := h.deps.Database.Ping(ctx); err != nil {
			// The reason goes to the log. The caller only learns that it is unavailable:
			// error text can contain host names and other details that should stay private.
			log.Printf("health check: database ping failed: %v", err)
			body["status"] = "degraded"
			body["database"] = "unavailable"
			status = http.StatusServiceUnavailable
		} else {
			body["database"] = "ok"
		}
	}
	writeJSON(w, status, body)
}

// errorBody is the shape of every error the API returns.
type errorBody struct {
	Error string `json:"error"`
}

// writeError sends an error in plain language. The message is shown to people, so it
// says what to do, not what went wrong inside the program.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, errorBody{Error: message})
}

// serverError logs the real cause and tells the caller only that something failed.
func serverError(w http.ResponseWriter, doing string, err error) {
	log.Printf("%s: %v", doing, err)
	writeError(w, http.StatusInternalServerError, "Something went wrong on our side. Please try again.")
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
