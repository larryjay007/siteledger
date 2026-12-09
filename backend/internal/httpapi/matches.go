package httpapi

import (
	"context"
	"errors"
	"math/big"
	"net/http"
	"sort"
	"strings"
	"time"

	"siteledger/internal/match"
	"siteledger/internal/store"
)

// MatchStore keeps a person's decisions about suggested matches.
type MatchStore interface {
	ListMatchDecisions(ctx context.Context, projectID string) ([]store.MatchDecision, error)
	SaveMatchDecision(ctx context.Context, projectID, documentID, key, decision string) error
	DeleteMatchDecision(ctx context.Context, projectID, documentID, key string) error
}

// ---- what the API returns ----

// matchDoc identifies a document in the answer.
type matchDoc struct {
	DocumentID string `json:"documentId"`
	Filename   string `json:"filename"`
	Type       string `json:"type"`
	Reference  string `json:"reference"`
	// Verified is true once a person has confirmed the document's values. Matching works on
	// what was read; reconciliation will use confirmed values only.
	Verified bool `json:"verified"`
	// Note says, in words, why the document is where it is when that is not obvious.
	Note string `json:"note,omitempty"`
}

type linkView struct {
	matchDoc
	// Strength is strong, conflicting, or confirmed (a person accepted a suggestion).
	Strength string `json:"strength"`
	// Basis says how the document got here: "reference" or "confirmed".
	Basis   string   `json:"basis"`
	Reasons []string `json:"reasons"`
	// Conflicts are the contradictions behind a "conflicting" strength, kept apart from the other
	// reasons so the reconciliation can say exactly what does not agree. Not sent to the page.
	Conflicts []string `json:"-"`
	// Rows, when not nil, are the rows of a document naming several purchase orders that belong to this
	// purchase; only they are counted here (indexes into the document's rows). MultiOrder marks such a
	// document held out because its rows are not all assigned to a purchase yet. Neither is sent.
	Rows       []int `json:"-"`
	MultiOrder bool  `json:"-"`
}

type transactionView struct {
	Key       string     `json:"key"`
	Label     string     `json:"label"`
	Documents []linkView `json:"documents"`
}

type candidateView struct {
	TransactionKey   string   `json:"transactionKey"`
	TransactionLabel string   `json:"transactionLabel"`
	Strength         string   `json:"strength"`
	Score            int      `json:"score"`
	Reasons          []string `json:"reasons"`
}

type suggestionView struct {
	matchDoc
	Candidates []candidateView `json:"candidates"`
}

type notReadyView struct {
	DocumentID string `json:"documentId"`
	Filename   string `json:"filename"`
	Reason     string `json:"reason"`
}

type matchesView struct {
	Transactions  []transactionView `json:"transactions"`
	NeedsDecision []suggestionView  `json:"needsDecision"`
	Unmatched     []matchDoc        `json:"unmatched"`
	NotReady      []notReadyView    `json:"notReady"`
}

// ---- building the answer ----

// buildMatches runs the matcher over a project's documents and applies the person's
// decisions. It is a pure function of its inputs, so it is tested without a database.
func buildMatches(docs []store.Document, ext map[string]store.Extraction, decisions []store.MatchDecision) matchesView {
	view := matchesView{Transactions: []transactionView{}, NeedsDecision: []suggestionView{}, Unmatched: []matchDoc{}, NotReady: []notReadyView{}}

	var inputs []match.Doc
	byID := map[string]store.Document{}
	for _, d := range docs {
		if reason := notReadyReason(d); reason != "" {
			view.NotReady = append(view.NotReady, notReadyView{DocumentID: d.ID, Filename: d.OriginalFilename, Reason: reason})
			continue
		}
		byID[d.ID] = d
		inputs = append(inputs, toMatchDoc(d, ext[d.ID]))
	}
	// A stable order, so the same documents always give the same answer.
	sort.SliceStable(inputs, func(i, j int) bool {
		a, b := byID[inputs[i].ID], byID[inputs[j].ID]
		if a.OriginalFilename != b.OriginalFilename {
			return a.OriginalFilename < b.OriginalFilename
		}
		return a.ID < b.ID
	})

	res := match.Match(inputs)
	describe := func(id string) matchDoc {
		d := byID[id]
		ref := ""
		for _, f := range ext[id].Fields {
			if f.Name == "reference" {
				ref = f.Value
			}
		}
		typ := ""
		if d.DocType != nil {
			typ = *d.DocType
		}
		return matchDoc{DocumentID: id, Filename: d.OriginalFilename, Type: typ, Reference: ref, Verified: d.Status == "verified"}
	}

	rejected := map[string]bool{} // "docID|key"
	confirmed := map[string]string{}
	for _, dec := range decisions {
		if dec.Decision == "rejected" {
			rejected[dec.DocumentID+"|"+dec.TransactionKey] = true
		} else {
			confirmed[dec.DocumentID] = dec.TransactionKey
		}
	}

	labels := map[string]string{}
	txIndex := map[string]int{}
	for _, t := range res.Transactions {
		tv := transactionView{Key: t.Key, Label: t.Label, Documents: []linkView{}}
		for _, l := range t.Links {
			tv.Documents = append(tv.Documents, linkView{matchDoc: describe(l.DocID), Strength: string(l.Strength), Basis: "reference", Reasons: l.Reasons, Conflicts: l.Conflicts})
		}
		labels[t.Key] = t.Label
		txIndex[t.Key] = len(view.Transactions)
		view.Transactions = append(view.Transactions, tv)
	}

	// A document that names several purchase orders is not in any purchase whole: each purchase it names
	// gets its own rows, or the document is held out of all of them (see match.Multi).
	for _, mu := range res.Multi {
		if len(mu.Parts) == 0 {
			d := describe(mu.DocID)
			d.Note = "It names several purchase orders (" + strings.Join(mu.Refs, ", ") + "), and none of them is a purchase order in this project yet. Upload those orders, or check the numbers on the review page."
			view.Unmatched = append(view.Unmatched, d)
			continue
		}
		for _, part := range mu.Parts {
			at, ok := txIndex[part.TransactionKey]
			if !ok {
				continue
			}
			l := part.Link
			tv := &view.Transactions[at]
			tv.Documents = append(tv.Documents, linkView{matchDoc: describe(mu.DocID), Strength: string(l.Strength), Basis: "reference",
				Reasons: l.Reasons, Conflicts: l.Conflicts, Rows: l.Rows, MultiOrder: l.MultiOrder})
		}
	}

	suggested := map[string]match.Suggestion{}
	for _, s := range res.Suggestions {
		suggested[s.DocID] = s
	}
	for _, id := range res.Unplaced {
		// A person's confirmation puts the document into that purchase, if it still exists.
		if key, ok := confirmed[id]; ok {
			if at, exists := txIndex[key]; exists {
				reasons := []string{"You confirmed that this belongs to this purchase"}
				if s, ok := suggested[id]; ok {
					for _, c := range s.Candidates {
						if c.TransactionKey == key {
							reasons = append(reasons, c.Reasons...)
						}
					}
				}
				tv := &view.Transactions[at]
				tv.Documents = append(tv.Documents, linkView{matchDoc: describe(id), Strength: "confirmed", Basis: "confirmed", Reasons: reasons})
				continue
			}
		}
		var cands []candidateView
		for _, c := range suggested[id].Candidates {
			if rejected[id+"|"+c.TransactionKey] {
				continue
			}
			cands = append(cands, candidateView{TransactionKey: c.TransactionKey, TransactionLabel: labels[c.TransactionKey],
				Strength: string(c.Strength), Score: c.Score, Reasons: c.Reasons})
		}
		if len(cands) == 0 {
			view.Unmatched = append(view.Unmatched, describe(id))
			continue
		}
		view.NeedsDecision = append(view.NeedsDecision, suggestionView{matchDoc: describe(id), Candidates: cands})
	}

	typeRank := map[string]int{match.PurchaseOrder: 0, match.DeliveryNote: 1, match.ReceivingReport: 2, match.Invoice: 3}
	for i := range view.Transactions {
		docs := view.Transactions[i].Documents
		sort.SliceStable(docs, func(a, b int) bool {
			if typeRank[docs[a].Type] != typeRank[docs[b].Type] {
				return typeRank[docs[a].Type] < typeRank[docs[b].Type]
			}
			return docs[a].Filename < docs[b].Filename
		})
	}
	sort.SliceStable(view.Transactions, func(a, b int) bool { return view.Transactions[a].Label < view.Transactions[b].Label })
	return view
}

// notReadyReason says, in plain words, why a document is not matched yet. Empty means it is.
func notReadyReason(d store.Document) string {
	switch d.Status {
	case "uploaded", "processing":
		return "Still being read."
	case "failed":
		return "It could not be read. Open it to enter the values by hand, or read it again."
	}
	if d.DocType == nil || *d.DocType == "unknown" {
		return "Choose what kind of document it is on its review page."
	}
	return ""
}

// toMatchDoc turns a stored document into what the matcher needs. A value the document does
// not show stays empty; nothing is filled in.
func toMatchDoc(d store.Document, ex store.Extraction) match.Doc {
	m := match.Doc{ID: d.ID}
	if d.DocType != nil {
		m.Type = *d.DocType
	}
	for _, f := range ex.Fields {
		switch f.Name {
		case "reference":
			m.Reference = f.Value
		case "supplier_name":
			m.Supplier = f.Value
		case "project":
			m.Project = f.Value
		case "po_reference":
			m.PORef = f.Value
		case "delivery_note_reference":
			m.DNRef = f.Value
		case "document_date":
			if t, err := time.Parse("2006-01-02", f.Normalized); err == nil {
				m.Date = t
			}
		}
	}
	for _, it := range ex.Items {
		item := match.Item{Description: it.Description, Specification: it.Specification, Unit: it.Unit, PORef: it.POReference}
		if it.Quantity != nil {
			if q, ok := new(big.Rat).SetString(*it.Quantity); ok {
				item.Quantity = q
			}
		}
		m.Items = append(m.Items, item)
	}
	return m
}

// ---- handlers ----

// projectInputs is what matching and reconciliation both start from.
type projectInputs struct {
	docs      []store.Document
	ext       map[string]store.Extraction
	decisions []store.MatchDecision
}

// loadInputs reads a project's documents, what was read from the ones that are ready, and
// the person's match decisions.
func (h *handlers) loadInputs(ctx context.Context, projectID string) (projectInputs, error) {
	docs, err := h.deps.Documents.ListDocuments(ctx, projectID)
	if err != nil {
		return projectInputs{}, err
	}
	ext := map[string]store.Extraction{}
	for _, d := range docs {
		if notReadyReason(d) != "" {
			continue
		}
		e, err := h.deps.Documents.GetExtraction(ctx, projectID, d.ID)
		if err != nil {
			return projectInputs{}, err
		}
		ext[d.ID] = e
	}
	decisions, err := h.deps.Matches.ListMatchDecisions(ctx, projectID)
	if err != nil {
		return projectInputs{}, err
	}
	return projectInputs{docs: docs, ext: ext, decisions: decisions}, nil
}

// computeMatches reads a project's documents and decisions and builds the answer.
func (h *handlers) computeMatches(ctx context.Context, projectID string) (matchesView, error) {
	in, err := h.loadInputs(ctx, projectID)
	if err != nil {
		return matchesView{}, err
	}
	return buildMatches(in.docs, in.ext, in.decisions), nil
}

// getMatches answers "which documents belong together in this project, and why?".
func (h *handlers) getMatches(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if _, err := h.deps.Projects.GetProject(r.Context(), projectID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return
		}
		serverError(w, "reading the project for matches", err)
		return
	}
	view, err := h.computeMatches(r.Context(), projectID)
	if err != nil {
		serverError(w, "matching documents", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

type decisionRequest struct {
	DocumentID     string `json:"documentId"`
	TransactionKey string `json:"transactionKey"`
	Decision       string `json:"decision"`
}

// decideMatch records that a document does or does not belong to a suggested purchase, and
// returns the new picture.
func (h *handlers) decideMatch(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	var req decisionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Decision != "confirmed" && req.Decision != "rejected" {
		writeError(w, http.StatusBadRequest, "Choose whether the document belongs to that purchase or not.")
		return
	}
	if strings.TrimSpace(req.DocumentID) == "" || strings.TrimSpace(req.TransactionKey) == "" || len(req.TransactionKey) > 300 {
		writeError(w, http.StatusBadRequest, "Say which document and which purchase.")
		return
	}
	// Only a purchase that exists right now can be decided about.
	current, err := h.computeMatches(r.Context(), projectID)
	if err != nil {
		serverError(w, "matching documents before a decision", err)
		return
	}
	known := false
	for _, t := range current.Transactions {
		if t.Key == req.TransactionKey {
			known = true
		}
	}
	if !known {
		writeError(w, http.StatusConflict, "That purchase is no longer in the list. Reload to see the current matches.")
		return
	}
	err = h.deps.Matches.SaveMatchDecision(r.Context(), projectID, req.DocumentID, req.TransactionKey, req.Decision)
	h.afterMatchChange(w, r, projectID, err, "saving a match decision")
}

// undoMatchDecision takes a decision back, so the pair is suggested again.
func (h *handlers) undoMatchDecision(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	err := h.deps.Matches.DeleteMatchDecision(r.Context(), projectID, r.URL.Query().Get("documentId"), r.URL.Query().Get("transactionKey"))
	h.afterMatchChange(w, r, projectID, err, "taking back a match decision")
}

func (h *handlers) afterMatchChange(w http.ResponseWriter, r *http.Request, projectID string, err error, doing string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That document or decision does not exist.")
		return
	}
	if err != nil {
		serverError(w, doing, err)
		return
	}
	view, err := h.computeMatches(r.Context(), projectID)
	if err != nil {
		serverError(w, doing+" (reading the result)", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
