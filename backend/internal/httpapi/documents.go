package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"siteledger/internal/llm"
	"siteledger/internal/pdftext"
	"siteledger/internal/photo"
	"siteledger/internal/storage"
	"siteledger/internal/store"
)

const (
	// The largest PDF accepted. Scanned pages are the big ones; 20 MB holds many of them.
	maxUploadBytes = 20 << 20
	// The request carries the file plus a little multipart framing around it.
	maxUploadRequestBytes = maxUploadBytes + 1<<20
	maxFilenameLength     = 255
	// A real PDF starts with this. The file's name and the type the browser claims are
	// only claims, so the content is checked instead (photos: see photo.MimeType).
	pdfSignature = "%PDF-"
	// Enough first bytes to recognise a PDF, a JPEG or a PNG.
	headBytes = 8
)

// DocumentStore is what the document handlers need from the database layer.
type DocumentStore interface {
	AddDocument(ctx context.Context, n store.NewDocument) (store.Document, error)
	ListDocuments(ctx context.Context, projectID string) ([]store.Document, error)
	GetDocument(ctx context.Context, projectID, id string) (store.Document, error)
	GetExtraction(ctx context.Context, projectID, documentID string) (store.Extraction, error)
	SaveDocumentText(ctx context.Context, id string, pages []string) (store.Document, error)
	MarkDocumentFailed(ctx context.Context, id, message string) (store.Document, error)
	ListPages(ctx context.Context, projectID, documentID string) ([]store.Page, error)

	// Review: what a person does with what was read.
	SetField(ctx context.Context, projectID, documentID, name, value, normalized string) error
	ClearField(ctx context.Context, projectID, documentID, name string) error
	UpdateLineItem(ctx context.Context, projectID, documentID, itemID string, e store.LineItemEdit) error
	AddLineItem(ctx context.Context, projectID, documentID string, e store.LineItemEdit) error
	DeleteLineItem(ctx context.Context, projectID, documentID, itemID string) error
	SetDocumentType(ctx context.Context, projectID, documentID, docType string) error
	VerifyDocument(ctx context.Context, projectID, documentID string) (store.Document, error)
}

// uploadDocument accepts one PDF, or one photo of a page (JPEG or PNG), per request, as a
// multipart form with a field "file".
//
// The file is streamed to storage while its SHA-256 and size are worked out on the way, so
// it is never held in memory whole. Order matters for safety:
//  1. check the project exists, before reading the body;
//  2. check the first bytes are really a PDF or a photo, before storing anything;
//  3. store the file, then record it; if recording fails, delete the stored file again.
//
// A PDF's text is read by pdftotext. A photo has no text layer, so the model writes out what
// the page says (see package photo). Either way the text then goes through the same reading,
// checks and human confirmation.
func (h *handlers) uploadDocument(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if _, err := h.deps.Projects.GetProject(r.Context(), projectID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return
		}
		serverError(w, "checking the project before an upload", err)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadRequestBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "Send the PDF or photo as a file upload.")
		return
	}

	part, ok := findFilePart(reader)
	if part == nil {
		if ok {
			writeError(w, http.StatusBadRequest, "No file was received. Choose a PDF or a photo to upload.")
		} else {
			writeUploadReadError(w, nil)
		}
		return
	}
	defer part.Close()

	filename := cleanFilename(part.FileName())

	head := make([]byte, headBytes)
	n, err := io.ReadFull(part, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		writeUploadReadError(w, err)
		return
	}
	head = head[:n]
	mimeType, ext, limit := "application/pdf", "pdf", int64(maxUploadBytes)
	switch {
	case bytes.HasPrefix(head, []byte(pdfSignature)):
	case photo.MimeType(head) != "":
		if h.deps.Photos == nil {
			writeError(w, http.StatusUnsupportedMediaType, "Photos cannot be read on this server. Upload a PDF instead.")
			return
		}
		mimeType, limit = photo.MimeType(head), photo.MaxBytes
		ext = map[string]string{"image/jpeg": "jpg", "image/png": "png"}[mimeType]
	default:
		writeError(w, http.StatusUnsupportedMediaType, "That file is not a PDF or a photo. Upload a PDF, or a JPEG or PNG photo of the page.")
		return
	}

	hash := sha256.New()
	var size int64
	body := io.MultiReader(bytes.NewReader(head), io.LimitReader(part, limit-int64(len(head))+1))
	counted := io.TeeReader(body, writerFunc(func(p []byte) (int, error) {
		size += int64(len(p))
		return hash.Write(p)
	}))

	name, err := storage.NewName(ext)
	if err != nil {
		serverError(w, "naming an upload", err)
		return
	}
	if err := h.deps.Files.Put(r.Context(), name, counted); err != nil {
		h.removeStored(name)
		writeUploadReadError(w, err)
		return
	}
	if size > limit {
		h.removeStored(name)
		if mimeType == "application/pdf" {
			writeError(w, http.StatusRequestEntityTooLarge, "That file is larger than 20 MB. Split it or compress it and try again.")
		} else {
			writeError(w, http.StatusRequestEntityTooLarge, "That photo is larger than 10 MB. Take it again at a lower quality, or send it through WhatsApp first, which makes it smaller.")
		}
		return
	}

	doc, err := h.deps.Documents.AddDocument(r.Context(), store.NewDocument{
		ProjectID:        projectID,
		OriginalFilename: filename,
		StoredName:       name,
		SHA256:           hex.EncodeToString(hash.Sum(nil)),
		SizeBytes:        size,
		MimeType:         mimeType,
	})
	if err != nil {
		h.removeStored(name)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return
		}
		serverError(w, "recording an upload", err)
		return
	}
	if mimeType == "application/pdf" {
		doc = h.readText(r.Context(), doc)
	} else {
		doc = h.readPhoto(r.Context(), doc)
	}
	doc = h.queueReading(r.Context(), doc)
	w.Header().Set("Location", "/api/projects/"+projectID+"/documents/"+doc.ID)
	writeJSON(w, http.StatusCreated, doc)
}

// What a person is told when a file cannot be read. They say what to do next.
const (
	msgUnreadable = "This PDF could not be opened. It may be damaged or password protected."
	msgNoText     = "This PDF has no text that can be read. It may be a scan. Upload a photo of each page instead (JPEG or PNG)."
	// Photos.
	msgPhotoNoText = "Nothing could be read on this photo. Take it again in good light, with the whole page in the picture, and upload it again."
	msgPhotoBusy   = "The reading service is busy right now. Upload the photo again in a minute."
	msgPhotoFailed = "This photo could not be read just now. Upload it again, or enter its values by hand."
	msgTryAgain    = "We could not read this file just now. Try uploading it again."
)

// readText reads the text of every page of a stored document and saves it.
//
// The upload has already succeeded by now: the file is stored and recorded. If reading fails,
// the document is kept and marked "failed" with a reason a person can act on, instead of the
// whole upload being refused, so the original is never lost. The returned document reflects
// whatever happened.
func (h *handlers) readText(ctx context.Context, doc store.Document) store.Document {
	if h.deps.Text == nil {
		return doc
	}
	file, err := h.deps.Files.Open(ctx, doc.StoredName)
	if err != nil {
		log.Printf("opening %s to read its text: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgTryAgain)
	}
	defer file.Close()

	pages, err := h.deps.Text.Pages(ctx, file)
	switch {
	case errors.Is(err, pdftext.ErrUnreadable):
		return h.markFailed(ctx, doc, msgUnreadable)
	case errors.Is(err, pdftext.ErrNoText):
		return h.markFailed(ctx, doc, msgNoText)
	case err != nil:
		// A problem on our side (for example the reading program is missing), not the file's.
		log.Printf("reading the text of %s: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgTryAgain)
	}

	saved, err := h.deps.Documents.SaveDocumentText(ctx, doc.ID, pages)
	if err != nil {
		log.Printf("saving the text of %s: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgTryAgain)
	}
	return saved
}

// readPhoto has the model write out the text of a photographed page and saves it as the
// document's only page. Like readText, a failure keeps the document and marks it "failed" with
// a reason a person can act on. Nothing here decides a value: the text is read and checked
// next, exactly like a PDF's, and a person confirms every value beside the photo.
func (h *handlers) readPhoto(ctx context.Context, doc store.Document) store.Document {
	if h.deps.Photos == nil {
		return doc
	}
	file, err := h.deps.Files.Open(ctx, doc.StoredName)
	if err != nil {
		log.Printf("opening %s to read the photo: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgTryAgain)
	}
	data, err := io.ReadAll(io.LimitReader(file, photo.MaxBytes+1))
	file.Close()
	if err != nil || len(data) > photo.MaxBytes {
		log.Printf("reading the stored photo %s: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgTryAgain)
	}

	text, err := h.deps.Photos.Page(ctx, doc.MimeType, data)
	switch {
	case errors.Is(err, photo.ErrNoText):
		return h.markFailed(ctx, doc, msgPhotoNoText)
	case errors.Is(err, llm.ErrBusy):
		return h.markFailed(ctx, doc, msgPhotoBusy)
	case err != nil:
		log.Printf("writing out the photo %s: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgPhotoFailed)
	}

	saved, err := h.deps.Documents.SaveDocumentText(ctx, doc.ID, []string{text})
	if err != nil {
		log.Printf("saving the text of the photo %s: %v", doc.ID, err)
		return h.markFailed(ctx, doc, msgTryAgain)
	}
	return saved
}

// queueReading hands a document whose text was read to the model, if a model is configured.
// If the queue is full the document is marked failed with a plain message and the upload still
// succeeds: the original is kept, and reading can be tried again.
func (h *handlers) queueReading(ctx context.Context, doc store.Document) store.Document {
	if h.deps.Jobs == nil || doc.PageCount == nil || doc.Status != "uploaded" {
		return doc
	}
	queued, err := h.deps.Jobs.Enqueue(ctx, doc.ProjectID, doc.ID)
	if err != nil {
		log.Printf("queueing %s for reading: %v", doc.ID, err)
		if queued.ID != "" {
			return queued
		}
		return doc
	}
	return queued
}

// extractDocument asks for a document to be read (again) by the model.
func (h *handlers) extractDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := h.deps.Documents.GetDocument(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That document does not exist.")
		return
	}
	if err != nil {
		serverError(w, "getting a document to read", err)
		return
	}
	switch {
	case doc.Status == "processing":
		writeError(w, http.StatusConflict, "This document is already being read.")
		return
	case doc.PageCount == nil:
		writeError(w, http.StatusConflict, "This document has no readable text, so it cannot be read.")
		return
	}
	queued, err := h.deps.Jobs.Enqueue(r.Context(), doc.ProjectID, doc.ID)
	if err != nil {
		if queued.ID != "" {
			writeJSON(w, http.StatusServiceUnavailable, queued)
			return
		}
		serverError(w, "queueing a document", err)
		return
	}
	writeJSON(w, http.StatusAccepted, queued)
}

// getExtraction returns what was read from a document: the values with their source page and
// words, the rows, and the warnings from the latest reading.
func (h *handlers) getExtraction(w http.ResponseWriter, r *http.Request) {
	ex, err := h.deps.Documents.GetExtraction(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That document does not exist.")
		return
	}
	if err != nil {
		serverError(w, "getting an extraction", err)
		return
	}
	writeJSON(w, http.StatusOK, ex)
}

func (h *handlers) markFailed(ctx context.Context, doc store.Document, message string) store.Document {
	failed, err := h.deps.Documents.MarkDocumentFailed(ctx, doc.ID, message)
	if err != nil {
		log.Printf("marking %s as failed: %v", doc.ID, err)
		return doc
	}
	return failed
}

// listPages returns the text read from each page of a document.
func (h *handlers) listPages(w http.ResponseWriter, r *http.Request) {
	projectID, docID := r.PathValue("id"), r.PathValue("docId")
	if _, err := h.deps.Documents.GetDocument(r.Context(), projectID, docID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That document does not exist.")
			return
		}
		serverError(w, "getting a document to list its pages", err)
		return
	}
	pages, err := h.deps.Documents.ListPages(r.Context(), projectID, docID)
	if err != nil {
		serverError(w, "listing pages", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]store.Page{"pages": pages})
}

// findFilePart returns the first part that is a file in the field "file". The second result
// is false if reading the form itself failed.
func findFilePart(reader *multipart.Reader) (*multipart.Part, bool) {
	for i := 0; i < 8; i++ {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, true
		}
		if err != nil {
			return nil, false
		}
		if part.FormName() == "file" && part.FileName() != "" {
			return part, true
		}
		part.Close()
	}
	return nil, true
}

// writeUploadReadError explains a failure to read the upload in terms of what the person
// can do about it.
func writeUploadReadError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "That file is larger than 20 MB. Split it or compress it and try again.")
		return
	}
	log.Printf("reading an upload: %v", err)
	writeError(w, http.StatusBadRequest, "The upload did not arrive in full. Please try again.")
}

func (h *handlers) removeStored(name string) {
	// A fresh context: the request's own may already be cancelled, and the file must still go.
	if err := h.deps.Files.Delete(context.Background(), name); err != nil {
		log.Printf("removing an unrecorded upload %s: %v", name, err)
	}
}

func (h *handlers) listDocuments(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if _, err := h.deps.Projects.GetProject(r.Context(), projectID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return
		}
		serverError(w, "checking the project", err)
		return
	}
	docs, err := h.deps.Documents.ListDocuments(r.Context(), projectID)
	if err != nil {
		serverError(w, "listing documents", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]store.Document{"documents": docs})
}

func (h *handlers) getDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := h.deps.Documents.GetDocument(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That document does not exist.")
		return
	}
	if err != nil {
		serverError(w, "getting a document", err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

// downloadDocument sends back the original file, for viewing next to its extracted values.
func (h *handlers) downloadDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := h.deps.Documents.GetDocument(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That document does not exist.")
		return
	}
	if err != nil {
		serverError(w, "getting a document to download", err)
		return
	}
	file, err := h.deps.Files.Open(r.Context(), doc.StoredName)
	if errors.Is(err, storage.ErrNotFound) {
		writeError(w, http.StatusNotFound, "The file for that document is missing from storage.")
		return
	}
	if err != nil {
		serverError(w, "opening a stored file", err)
		return
	}
	defer file.Close()

	h2 := w.Header()
	// Only the types that were checked at upload are ever sent; anything else is sent as a PDF,
	// which is what every document was before photos were accepted.
	contentType := "application/pdf"
	if doc.MimeType == "image/jpeg" || doc.MimeType == "image/png" {
		contentType = doc.MimeType
	}
	h2.Set("Content-Type", contentType)
	// "inline" lets the browser show it; FormatMediaType quotes and encodes the name, so a
	// filename with quotes, newlines or non-ASCII letters cannot break the header.
	h2.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": doc.OriginalFilename}))
	// Never let the browser guess a different type: an uploaded file must be shown as the PDF
	// or photo it was checked to be, never as HTML. (A "Content-Security-Policy: sandbox" header would
	// add isolation, but it also stops browsers' PDF viewers from showing the file at all.)
	h2.Set("X-Content-Type-Options", "nosniff")
	h2.Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", doc.UploadedAt, file)
}

// cleanFilename turns what the uploader called the file into something safe to display. It
// is never used as a path. It drops any folder part (browsers differ on this), control
// characters and surrounding spaces, and shortens very long names.
func cleanFilename(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." || raw == ".." {
		return "document.pdf"
	}
	if utf8.RuneCountInString(raw) > maxFilenameLength {
		raw = string([]rune(raw)[:maxFilenameLength])
	}
	return raw
}

// writerFunc lets a function be used where an io.Writer is expected.
type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
