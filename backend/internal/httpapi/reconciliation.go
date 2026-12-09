package httpapi

import (
	"errors"
	"math/big"
	"net/http"
	"strings"
	"time"

	"siteledger/internal/match"
	"siteledger/internal/reconcile"
	"siteledger/internal/store"
)

// ---- what the API returns ----
//
// Quantities and prices travel as exact decimal text ("92", "0.3"), never as JSON numbers:
// a JSON number would be read as a floating point value by most clients, and this product
// does not round.

type evidenceView struct {
	DocumentID string `json:"documentId"`
	Filename   string `json:"filename"`
	LineItemID string `json:"lineItemId"`
	Page       int    `json:"page"`
	Excerpt    string `json:"excerpt"`
	Field      string `json:"field"`
	Value      string `json:"value"`
}

// atStakeView is what a quantity difference comes to at the invoice's own unit price. It is worked out for
// the page and never stored with the finding.
type atStakeView struct {
	Amount     string `json:"amount"`
	UnitPrice  string `json:"unitPrice"`
	DocumentID string `json:"documentId"`
	Filename   string `json:"filename"`
	Page       int    `json:"page"`
}

type findingView struct {
	Kind        string         `json:"kind"`
	Priority    string         `json:"priority"`
	Summary     string         `json:"summary"`
	Material    string         `json:"material"`
	Unit        string         `json:"unit"`
	Expected    *string        `json:"expected"`
	Actual      *string        `json:"actual"`
	Difference  *string        `json:"difference"`
	Fingerprint string         `json:"fingerprint"`
	Evidence    []evidenceView `json:"evidence"`
	// AtStake is what a quantity billed but not recorded as received comes to at the invoice's own unit
	// price; null for every other finding, and when the invoices give no single price.
	AtStake *atStakeView `json:"atStake"`
	// DiscrepancyID and Status identify the saved record a person can act on; empty when findings are not being recorded.
	DiscrepancyID string `json:"discrepancyId"`
	Status        string `json:"status"`
}

type rowView struct {
	Material   string  `json:"material"`
	Unit       string  `json:"unit"`
	Ordered    *string `json:"ordered"`
	Dispatched *string `json:"dispatched"`
	Received   *string `json:"received"`
	Invoiced   *string `json:"invoiced"`
	Comparable bool    `json:"comparable"`
	// Wordings is every different wording the documents used for this material, with where each was used.
	// Empty when they all word it the same. The grouping is done by the program's fixed rules, not the model.
	Wordings []wordingView `json:"wordings"`
}

type wordingView struct {
	Description   string              `json:"description"`
	Specification string              `json:"specification"`
	Sources       []wordingSourceView `json:"sources"`
}

type wordingSourceView struct {
	DocumentID string `json:"documentId"`
	Filename   string `json:"filename"`
	Page       int    `json:"page"`
}

type outstandingView struct {
	Material string `json:"material"`
	Unit     string `json:"unit"`
	Quantity string `json:"quantity"`
	// Scheduled is the promised delivery date (YYYY-MM-DD), or null when no document says.
	Scheduled *string `json:"scheduled"`
	// ScheduledFrom is where that date is printed: the document, page and words. Null when there is no date.
	ScheduledFrom *evidenceView `json:"scheduledFrom"`
	// Overdue is true when the promised day has passed, so a person should find out whether the balance
	// arrived. It is not a shortage: nothing says the goods are lost. False when no date is given.
	Overdue bool `json:"overdue"`
}

type waitingView struct {
	DocumentID string `json:"documentId"`
	Filename   string `json:"filename"`
	Type       string `json:"type"`
}

type purchaseReconciliation struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Complete is false while some of the purchase's documents are not confirmed yet, or are held out
	// because they contradict it: the figures then cover only the documents that are counted.
	Complete    bool              `json:"complete"`
	Rows        []rowView         `json:"rows"`
	Findings    []findingView     `json:"findings"`
	Outstanding []outstandingView `json:"outstanding"`
	Waiting     []waitingView     `json:"waiting"`
	Questions   []string          `json:"questions"`
}

type reconciliationView struct {
	Purchases []purchaseReconciliation `json:"purchases"`
}

// ---- building the answer ----

// buildReconciliation reconciles every purchase the matcher found. It is a pure function of
// its inputs, so it is tested without a database.
func buildReconciliation(m matchesView, docs []store.Document, ext map[string]store.Extraction, today time.Time) reconciliationView {
	byID := map[string]store.Document{}
	for _, d := range docs {
		byID[d.ID] = d
	}
	out := reconciliationView{Purchases: []purchaseReconciliation{}}
	for _, p := range m.Transactions {
		var rdocs []reconcile.Doc
		for _, l := range p.Documents {
			rd := toReconcileDoc(byID[l.DocumentID], ext[l.DocumentID])
			// A document naming several purchase orders counts here only with the rows that name this one.
			if l.Rows != nil {
				var mine []reconcile.Item
				for _, i := range l.Rows {
					if i >= 0 && i < len(rd.Items) {
						mine = append(mine, rd.Items[i])
					}
				}
				rd.Items = mine
			}
			rd.MultiOrder = l.MultiOrder
			// The matcher found this document contradicting the purchase it is tied to. It is held out of
			// the figures (and said so), never counted silently. A person's confirmed match cannot lift this:
			// those only place documents that quote nothing, and this one quotes something that disagrees.
			if l.Strength == string(match.Conflicting) {
				rd.Excluded = strings.Join(l.Conflicts, "; ")
				if rd.Excluded == "" {
					rd.Excluded = "it does not agree with the rest of the purchase"
				}
			}
			rdocs = append(rdocs, rd)
		}
		out.Purchases = append(out.Purchases, toPurchaseView(reconcile.Reconcile(p.Key, p.Label, rdocs), today))
	}
	return out
}

func toReconcileDoc(d store.Document, ex store.Extraction) reconcile.Doc {
	r := reconcile.Doc{ID: d.ID, Filename: d.OriginalFilename, Verified: d.Status == "verified"}
	if d.DocType != nil {
		r.Type = *d.DocType
	}
	for _, f := range ex.Fields {
		switch f.Name {
		case "reference":
			r.Reference = f.Value
		case "scheduled_delivery_date":
			if t, err := time.Parse("2006-01-02", f.Normalized); err == nil {
				r.Scheduled = t
				if f.SourcePage != nil {
					r.ScheduledPage = *f.SourcePage
				}
				r.ScheduledExcerpt = f.SourceExcerpt
			}
		}
	}
	for _, it := range ex.Items {
		item := reconcile.Item{ID: it.ID, Description: it.Description, Specification: it.Specification, Unit: it.Unit, Excerpt: it.SourceExcerpt,
			Line: it.LineNumber, Verified: it.Verified}
		if it.SourcePage != nil {
			item.Page = *it.SourcePage
		}
		item.Quantity = parseExact(it.Quantity)
		item.UnitPrice = parseExact(it.UnitPrice)
		item.Total = parseExact(it.Total)
		r.Items = append(r.Items, item)
	}
	return r
}

// parseExact reads stored decimal text as an exact fraction; nil when there is none.
func parseExact(s *string) *big.Rat {
	if s == nil {
		return nil
	}
	r, ok := new(big.Rat).SetString(*s)
	if !ok {
		return nil
	}
	return r
}

func exactText(r *big.Rat) *string {
	if r == nil {
		return nil
	}
	s := reconcile.Q(r)
	return &s
}

func toWordingViews(ws []reconcile.Wording) []wordingView {
	out := []wordingView{}
	for _, w := range ws {
		v := wordingView{Description: w.Description, Specification: w.Specification, Sources: []wordingSourceView{}}
		for _, s := range w.Sources {
			v.Sources = append(v.Sources, wordingSourceView{DocumentID: s.DocumentID, Filename: s.Filename, Page: s.Page})
		}
		out = append(out, v)
	}
	return out
}

func toPurchaseView(r reconcile.Result, today time.Time) purchaseReconciliation {
	v := purchaseReconciliation{
		Key: r.Key, Label: r.Label, Complete: len(r.Waiting) == 0 && len(r.Excluded) == 0,
		Rows: []rowView{}, Findings: []findingView{}, Outstanding: []outstandingView{}, Waiting: []waitingView{}, Questions: r.Questions,
	}
	if v.Questions == nil {
		v.Questions = []string{}
	}
	for _, row := range r.Rows {
		v.Rows = append(v.Rows, rowView{Material: row.Material, Unit: row.Unit, Ordered: exactText(row.Ordered), Dispatched: exactText(row.Dispatched),
			Received: exactText(row.Received), Invoiced: exactText(row.Invoiced), Comparable: row.Comparable, Wordings: toWordingViews(row.Wordings)})
	}
	for _, f := range r.Findings {
		fv := findingView{Kind: f.Kind, Priority: f.Priority, Summary: f.Summary, Material: f.Material, Unit: f.Unit,
			Expected: exactText(f.Expected), Actual: exactText(f.Actual), Difference: exactText(f.Difference), Fingerprint: f.Fingerprint, Evidence: []evidenceView{}}
		for _, e := range f.Evidence {
			fv.Evidence = append(fv.Evidence, evidenceView{DocumentID: e.DocumentID, Filename: e.Filename, LineItemID: e.LineItemID, Page: e.Page, Excerpt: e.Excerpt, Field: e.Field, Value: e.Value})
		}
		if a := f.AtStake; a != nil {
			fv.AtStake = &atStakeView{Amount: reconcile.Q(a.Amount), UnitPrice: reconcile.Q(a.UnitPrice), DocumentID: a.DocumentID, Filename: a.Filename, Page: a.Page}
		}
		v.Findings = append(v.Findings, fv)
	}
	for _, o := range r.Outstanding {
		ov := outstandingView{Material: o.Material, Unit: o.Unit, Quantity: reconcile.Q(o.Quantity)}
		if !o.Scheduled.IsZero() {
			s := o.Scheduled.Format("2006-01-02")
			ov.Scheduled = &s
			// The promised day itself is not late; the day after it is. The time of day never matters.
			ov.Overdue = o.Scheduled.Before(time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC))
			if e := o.ScheduledFrom; e != nil {
				ov.ScheduledFrom = &evidenceView{DocumentID: e.DocumentID, Filename: e.Filename, LineItemID: e.LineItemID, Page: e.Page, Excerpt: e.Excerpt, Field: e.Field, Value: e.Value}
			}
		}
		v.Outstanding = append(v.Outstanding, ov)
	}
	for _, w := range r.Waiting {
		v.Waiting = append(v.Waiting, waitingView{DocumentID: w.DocumentID, Filename: w.Filename, Type: w.Type})
	}
	return v
}

// getReconciliation answers "for each purchase: what was ordered, dispatched, received and
// invoiced, and what needs a person's attention?".
func (h *handlers) getReconciliation(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	if _, err := h.deps.Projects.GetProject(r.Context(), projectID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return
		}
		serverError(w, "reading the project for reconciliation", err)
		return
	}
	view, _, err := h.reconcileAndRecord(r.Context(), projectID)
	if err != nil {
		serverError(w, "reconciling", err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
