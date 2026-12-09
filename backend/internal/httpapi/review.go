package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"siteledger/internal/extract"
	"siteledger/internal/store"
)

// The handlers here are the review step: a person corrects what was read, adds or removes
// rows, chooses the type and confirms the document. They hold typed values to the same rules
// as values read from a document, because a typo is as harmful as a misreading.

const (
	maxReviewBodyBytes   = 64 << 10
	maxValueLength       = 2000
	maxDescriptionChars  = 500
	maxSpecificationChar = 300
	maxUnitChars         = 50
	maxReferenceChars    = 100
)

// decodeJSON reads one JSON object from the request into v. It writes the error response
// itself and returns false when the body is unusable.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxReviewBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "That request is too large.")
			return false
		}
		writeError(w, http.StatusBadRequest, "The request was not understood.")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "The request was not understood.")
		return false
	}
	return true
}

// afterChange reports the outcome of a change: the document's values as they now stand.
func (h *handlers) afterChange(w http.ResponseWriter, r *http.Request, err error, doing string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That does not exist.")
		return
	}
	if err != nil {
		serverError(w, doing, err)
		return
	}
	ex, err := h.deps.Documents.GetExtraction(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	if err != nil {
		serverError(w, doing+" (reading the result)", err)
		return
	}
	writeJSON(w, http.StatusOK, ex)
}

type setFieldRequest struct {
	Value string `json:"value"`
}

// setField sets one header value. An empty value removes it.
func (h *handlers) setField(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !extract.IsFieldName(name) {
		writeError(w, http.StatusNotFound, "That is not a field of a document.")
		return
	}
	var req setFieldRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	value := strings.TrimSpace(req.Value)
	projectID, docID := r.PathValue("id"), r.PathValue("docId")

	if value == "" {
		h.afterChange(w, r, h.deps.Documents.ClearField(r.Context(), projectID, docID, name), "clearing a field")
		return
	}
	if utf8.RuneCountInString(value) > maxValueLength {
		writeError(w, http.StatusBadRequest, "That value is too long.")
		return
	}
	normalized, ok := extract.NormalizeField(name, value)
	if !ok {
		if name == "total_amount" {
			writeError(w, http.StatusBadRequest, "The total must be a plain amount such as 950,000.00.")
		} else {
			writeError(w, http.StatusBadRequest, "That does not look like a date. Write it like 7 Dec 2026 or 2026-12-07.")
		}
		return
	}
	h.afterChange(w, r, h.deps.Documents.SetField(r.Context(), projectID, docID, name, value, normalized), "setting a field")
}

type lineItemRequest struct {
	Description   string `json:"description"`
	Specification string `json:"specification"`
	Unit          string `json:"unit"`
	POReference   string `json:"poReference"`
	Quantity      string `json:"quantity"`
	UnitPrice     string `json:"unitPrice"`
	Total         string `json:"total"`
}

// toEdit validates a row typed by a person. It writes the error response and returns false
// when something is wrong, naming the cell so the person knows what to fix.
func toEdit(w http.ResponseWriter, req lineItemRequest) (store.LineItemEdit, bool) {
	e := store.LineItemEdit{
		Description:   strings.TrimSpace(req.Description),
		Specification: strings.TrimSpace(req.Specification),
		Unit:          strings.TrimSpace(req.Unit),
		POReference:   strings.TrimSpace(req.POReference),
	}
	switch {
	case e.Description == "":
		writeError(w, http.StatusBadRequest, "Give the material a description.")
		return e, false
	case utf8.RuneCountInString(e.Description) > maxDescriptionChars:
		writeError(w, http.StatusBadRequest, "The description is too long.")
		return e, false
	case utf8.RuneCountInString(e.Specification) > maxSpecificationChar:
		writeError(w, http.StatusBadRequest, "The specification is too long.")
		return e, false
	case utf8.RuneCountInString(e.Unit) > maxUnitChars:
		writeError(w, http.StatusBadRequest, "The unit is too long.")
		return e, false
	case utf8.RuneCountInString(e.POReference) > maxReferenceChars:
		writeError(w, http.StatusBadRequest, "The purchase order number is too long.")
		return e, false
	}
	cells := []struct {
		label, raw string
		norm, rawf *string
	}{
		{"quantity", req.Quantity, &e.Quantity, &e.RawQuantity},
		{"unit price", req.UnitPrice, &e.UnitPrice, &e.RawUnitPrice},
		{"amount", req.Total, &e.Total, &e.RawTotal},
	}
	for _, c := range cells {
		raw := strings.TrimSpace(c.raw)
		if raw == "" {
			continue
		}
		n, err := extract.NormalizeNumber(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "The "+c.label+" must be a plain number such as 92 or 9,500.00.")
			return e, false
		}
		*c.norm, *c.rawf = n, raw
	}
	return e, true
}

func (h *handlers) updateLineItem(w http.ResponseWriter, r *http.Request) {
	var req lineItemRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	e, ok := toEdit(w, req)
	if !ok {
		return
	}
	h.afterChange(w, r, h.deps.Documents.UpdateLineItem(r.Context(), r.PathValue("id"), r.PathValue("docId"), r.PathValue("itemId"), e), "updating a row")
}

func (h *handlers) addLineItem(w http.ResponseWriter, r *http.Request) {
	var req lineItemRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	e, ok := toEdit(w, req)
	if !ok {
		return
	}
	h.afterChange(w, r, h.deps.Documents.AddLineItem(r.Context(), r.PathValue("id"), r.PathValue("docId"), e), "adding a row")
}

func (h *handlers) deleteLineItem(w http.ResponseWriter, r *http.Request) {
	h.afterChange(w, r, h.deps.Documents.DeleteLineItem(r.Context(), r.PathValue("id"), r.PathValue("docId"), r.PathValue("itemId")), "removing a row")
}

type setTypeRequest struct {
	DocType string `json:"docType"`
}

func (h *handlers) setDocumentType(w http.ResponseWriter, r *http.Request) {
	var req setTypeRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !extract.IsDocType(req.DocType) {
		writeError(w, http.StatusBadRequest, "Choose a purchase order, delivery note, receiving report or invoice.")
		return
	}
	err := h.deps.Documents.SetDocumentType(r.Context(), r.PathValue("id"), r.PathValue("docId"), req.DocType)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That document does not exist.")
		return
	}
	if err != nil {
		serverError(w, "setting the document type", err)
		return
	}
	doc, err := h.deps.Documents.GetDocument(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	if err != nil {
		serverError(w, "reading the document after setting its type", err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

// verifyDocument confirms a document: only confirmed documents are used for reconciliation.
func (h *handlers) verifyDocument(w http.ResponseWriter, r *http.Request) {
	doc, err := h.deps.Documents.VerifyDocument(r.Context(), r.PathValue("id"), r.PathValue("docId"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "That document does not exist.")
	case errors.Is(err, store.ErrNeedsType):
		writeError(w, http.StatusConflict, "Choose the document type before confirming it.")
	case err != nil:
		serverError(w, "confirming a document", err)
	default:
		writeJSON(w, http.StatusOK, doc)
	}
}
