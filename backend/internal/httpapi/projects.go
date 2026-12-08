package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"siteledger/internal/store"
)

// Limits. They match the CHECK constraints in the database, which are the last line of
// defence. They are counted in characters, not bytes, so a name in any language gets the
// same allowance.
const (
	maxNameLength        = 120
	maxDescriptionLength = 2000
	// Nobody types more than this into a project form, so anything larger is refused
	// before it is read into memory.
	maxProjectBodyBytes = 64 << 10
)

type createProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (h *handlers) createProject(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxProjectBodyBytes)
	decoder := json.NewDecoder(r.Body)
	// A misspelt field ("descripton") should be an error, not silently ignored.
	decoder.DisallowUnknownFields()

	var req createProjectRequest
	if err := decoder.Decode(&req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "That request is too large.")
			return
		}
		writeError(w, http.StatusBadRequest, "The request was not understood. Send a name and an optional description.")
		return
	}
	// Exactly one JSON value is allowed. Anything after it is a malformed request.
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "The request was not understood. Send a name and an optional description.")
		return
	}

	name := strings.TrimSpace(req.Name)
	description := strings.TrimSpace(req.Description)
	switch {
	case name == "":
		writeError(w, http.StatusBadRequest, "Give the project a name.")
		return
	case utf8.RuneCountInString(name) > maxNameLength:
		writeError(w, http.StatusBadRequest, "The project name can be at most 120 characters.")
		return
	case utf8.RuneCountInString(description) > maxDescriptionLength:
		writeError(w, http.StatusBadRequest, "The description can be at most 2,000 characters.")
		return
	}

	project, err := h.deps.Projects.CreateProject(r.Context(), name, description)
	if err != nil {
		serverError(w, "creating project", err)
		return
	}
	w.Header().Set("Location", "/api/projects/"+project.ID)
	writeJSON(w, http.StatusCreated, project)
}

func (h *handlers) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := h.deps.Projects.ListProjects(r.Context())
	if err != nil {
		serverError(w, "listing projects", err)
		return
	}
	// Wrapped in an object so fields such as a total can be added later without breaking
	// the web app.
	writeJSON(w, http.StatusOK, map[string][]store.Project{"projects": projects})
}

func (h *handlers) getProject(w http.ResponseWriter, r *http.Request) {
	project, err := h.deps.Projects.GetProject(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That project does not exist.")
		return
	}
	if err != nil {
		serverError(w, "getting project", err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}
