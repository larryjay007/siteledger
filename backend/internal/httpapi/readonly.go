package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"

	"siteledger/internal/storage"
	"siteledger/internal/store"
)

// A read-only project is the shared demo. Anyone may read it and copy it, nobody may change it,
// because the next visitor has to find it as the first one did.
const readOnlyMessage = "This is the shared demo, so it cannot be changed. Make your own copy to try it: a copy is yours to correct, confirm and decide on."

// writable wraps a handler that changes a project. It looks the project up first, so a project that
// does not exist is still "not found", and a read-only one is refused before the handler reads the
// request body, stores a file or spends the model's daily quota.
func (h *handlers) writable(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		project, err := h.deps.Projects.GetProject(r.Context(), r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return
		}
		if err != nil {
			serverError(w, "checking the project before a change", err)
			return
		}
		if project.ReadOnly {
			writeError(w, http.StatusForbidden, readOnlyMessage)
			return
		}
		next(w, r)
	}
}

// Copier makes an editable project out of the read-only demo.
type Copier interface {
	CopyProject(ctx context.Context, sourceID, name, description string, names map[string]string) (store.Project, error)
}

const (
	copySuffix      = " (your copy)"
	copyDescription = "Your own copy of the shared demo. Correct, confirm and decide on anything: the demo itself is not affected."
	// Files are copied a few at a time. One at a time is slow against hosted storage, and unbounded
	// would hold many connections open for one visitor's click.
	copyWorkers = 4
)

// copyProject copies the read-only demo, files included, into a new project the visitor can change.
// No model is called: the readings, corrections and decisions are copied as they are.
func (h *handlers) copyProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	project, err := h.deps.Projects.GetProject(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That project does not exist.")
		return
	}
	if err != nil {
		serverError(w, "getting the project to copy", err)
		return
	}
	if !project.ReadOnly {
		writeError(w, http.StatusForbidden, "Only the shared demo can be copied. A project of your own is already yours to change.")
		return
	}
	docs, err := h.deps.Documents.ListDocuments(ctx, id)
	if err != nil {
		serverError(w, "listing the documents to copy", err)
		return
	}

	names := make(map[string]string, len(docs))
	for _, d := range docs {
		fresh, err := storage.NewName("pdf")
		if err != nil {
			serverError(w, "naming a copied file", err)
			return
		}
		names[d.StoredName] = fresh
	}
	if err := h.copyFiles(ctx, names); err != nil {
		h.removeFiles(names)
		serverError(w, "copying the demo's files", err)
		return
	}

	name := []rune(project.Name)
	if keep := maxNameLength - len([]rune(copySuffix)); len(name) > keep {
		name = name[:keep]
	}
	created, err := h.deps.Copier.CopyProject(ctx, id, string(name)+copySuffix, copyDescription, names)
	if err != nil {
		h.removeFiles(names)
		serverError(w, "copying the demo", err)
		return
	}
	w.Header().Set("Location", "/api/projects/"+created.ID)
	writeJSON(w, http.StatusCreated, created)
}

// copyFiles stores a copy of each file under its new name. It stops at the first failure; the caller
// removes whatever was already copied.
func (h *handlers) copyFiles(ctx context.Context, names map[string]string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
		slots    = make(chan struct{}, copyWorkers)
	)
	fail := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		mu.Unlock()
	}
	for old, fresh := range names {
		slots <- struct{}{}
		wg.Add(1)
		go func(old, fresh string) {
			defer func() { <-slots; wg.Done() }()
			if ctx.Err() != nil {
				return
			}
			src, err := h.deps.Files.Open(ctx, old)
			if err != nil {
				fail(fmt.Errorf("opening %s: %w", old, err))
				return
			}
			defer src.Close()
			if err := h.deps.Files.Put(ctx, fresh, io.Reader(src)); err != nil {
				fail(fmt.Errorf("storing the copy of %s: %w", old, err))
			}
		}(old, fresh)
	}
	wg.Wait()
	return firstErr
}

// removeFiles deletes the copies a failed attempt made. Deleting a file that was never stored is fine.
func (h *handlers) removeFiles(names map[string]string) {
	for _, fresh := range names {
		if err := h.deps.Files.Delete(context.Background(), fresh); err != nil {
			log.Printf("removing the stray copy %s: %v", fresh, err)
		}
	}
}
