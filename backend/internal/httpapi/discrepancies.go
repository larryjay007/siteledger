package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"time"

	"siteledger/internal/reconcile"
	"siteledger/internal/store"
)

// DiscrepancyStore keeps the findings of the reconciler and what a person decided about each.
type DiscrepancyStore interface {
	SyncDiscrepancies(ctx context.Context, projectID string, found []store.Finding) ([]store.Discrepancy, error)
	ListDiscrepancies(ctx context.Context, projectID string) ([]store.Discrepancy, error)
	GetDiscrepancy(ctx context.Context, projectID, id string) (store.Discrepancy, []store.DiscrepancyEvent, error)
	SetDiscrepancyStatus(ctx context.Context, projectID, id, status, note string) (store.Discrepancy, error)
	AddDiscrepancyNote(ctx context.Context, projectID, id, note string) error
	ListRecentDiscrepancyEvents(ctx context.Context, projectID string, limit int) ([]store.RecentEvent, error)
}

const maxNoteLength = 2000

// ---- what the API returns ----

type discrepancyView struct {
	ID            string         `json:"id"`
	PurchaseKey   string         `json:"purchaseKey"`
	PurchaseLabel string         `json:"purchaseLabel"`
	Kind          string         `json:"kind"`
	Priority      string         `json:"priority"`
	Status        string         `json:"status"`
	Summary       string         `json:"summary"`
	Material      string         `json:"material"`
	Unit          string         `json:"unit"`
	Expected      *string        `json:"expected"`
	Actual        *string        `json:"actual"`
	Difference    *string        `json:"difference"`
	Evidence      []evidenceView `json:"evidence"`
	// Active is false when the current documents no longer produce this finding.
	Active     bool      `json:"active"`
	DetectedAt time.Time `json:"detectedAt"`
}

type eventView struct {
	ID         string    `json:"id"`
	EventType  string    `json:"eventType"`
	FromStatus *string   `json:"fromStatus"`
	ToStatus   *string   `json:"toStatus"`
	Note       string    `json:"note"`
	CreatedAt  time.Time `json:"createdAt"`
}

type discrepancyDetail struct {
	Discrepancy discrepancyView `json:"discrepancy"`
	Events      []eventView     `json:"events"`
}

type discrepancyList struct {
	Discrepancies []discrepancyView `json:"discrepancies"`
}

type recentEventView struct {
	eventView
	DiscrepancyID string `json:"discrepancyId"`
	Summary       string `json:"summary"`
	PurchaseLabel string `json:"purchaseLabel"`
}

// normalised writes a stored quantity the way the reconciler does ("8.0000" becomes "8").
func normalised(s *string) *string {
	if s == nil {
		return nil
	}
	if r := parseExact(s); r != nil {
		return exactText(r)
	}
	return s
}

func toDiscrepancyView(d store.Discrepancy) discrepancyView {
	v := discrepancyView{
		ID: d.ID, PurchaseKey: d.TransactionKey, PurchaseLabel: d.TransactionLabel, Kind: d.Kind, Priority: d.Priority,
		Status: d.Status, Summary: d.Summary, Material: d.Material, Unit: d.Unit,
		Expected: normalised(d.Expected), Actual: normalised(d.Actual), Difference: normalised(d.Difference),
		Evidence: []evidenceView{}, Active: d.Active, DetectedAt: d.DetectedAt,
	}
	if len(d.Evidence) > 0 {
		// The snapshot was written by this program; if it cannot be read, show none rather than fail.
		_ = json.Unmarshal(d.Evidence, &v.Evidence)
		if v.Evidence == nil {
			v.Evidence = []evidenceView{}
		}
	}
	return v
}

func toEventView(e store.DiscrepancyEvent) eventView {
	return eventView{ID: e.ID, EventType: e.EventType, FromStatus: e.FromStatus, ToStatus: e.ToStatus, Note: e.Note, CreatedAt: e.CreatedAt}
}

// ---- recording what the reconciler found ----

// findingsToRecord turns the reconciliation into the records the store keeps.
func findingsToRecord(v reconciliationView) []store.Finding {
	var out []store.Finding
	for _, p := range v.Purchases {
		for _, f := range p.Findings {
			evidence, err := json.Marshal(f.Evidence)
			if err != nil {
				evidence = []byte("[]")
			}
			out = append(out, store.Finding{
				TransactionKey: p.Key, TransactionLabel: p.Label, Fingerprint: f.Fingerprint, Kind: f.Kind, Priority: f.Priority,
				Summary: f.Summary, Material: f.Material, Unit: f.Unit, Expected: f.Expected, Actual: f.Actual, Difference: f.Difference,
				Evidence: evidence,
			})
		}
	}
	return out
}

// annotate gives each finding the id and status of its record, so the page can act on it.
func annotate(v *reconciliationView, recorded []store.Discrepancy) {
	byFingerprint := map[string]store.Discrepancy{}
	for _, d := range recorded {
		byFingerprint[d.Fingerprint] = d
	}
	for i := range v.Purchases {
		for j := range v.Purchases[i].Findings {
			f := &v.Purchases[i].Findings[j]
			if d, ok := byFingerprint[f.Fingerprint]; ok {
				f.DiscrepancyID, f.Status = d.ID, d.Status
			}
		}
	}
}

// reconcileAndRecord reconciles the project and records the findings. Recording is safe to
// repeat: it never changes a person's status. The records are nil when recording is off.
func (h *handlers) reconcileAndRecord(ctx context.Context, projectID string) (reconciliationView, []store.Discrepancy, error) {
	in, err := h.loadInputs(ctx, projectID)
	if err != nil {
		return reconciliationView{}, nil, err
	}
	view := buildReconciliation(buildMatches(in.docs, in.ext, in.decisions), in.docs, in.ext, h.today())
	if h.deps.Discrepancies == nil {
		return view, nil, nil
	}
	recorded, err := h.deps.Discrepancies.SyncDiscrepancies(ctx, projectID, findingsToRecord(view))
	if err != nil {
		return reconciliationView{}, nil, err
	}
	annotate(&view, recorded)
	return view, recorded, nil
}

// requireProject answers 404 itself when the project does not exist.
func (h *handlers) requireProject(w http.ResponseWriter, r *http.Request) (string, bool) {
	projectID := r.PathValue("id")
	if _, err := h.deps.Projects.GetProject(r.Context(), projectID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "That project does not exist.")
			return "", false
		}
		serverError(w, "reading the project", err)
		return "", false
	}
	return projectID, true
}

// ---- handlers ----

func (h *handlers) listDiscrepancies(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	_, recorded, err := h.reconcileAndRecord(r.Context(), projectID)
	if err != nil {
		serverError(w, "listing discrepancies", err)
		return
	}
	out := discrepancyList{Discrepancies: []discrepancyView{}}
	for _, d := range recorded {
		out.Discrepancies = append(out.Discrepancies, toDiscrepancyView(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) getDiscrepancy(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	d, events, err := h.deps.Discrepancies.GetDiscrepancy(r.Context(), projectID, r.PathValue("discId"))
	if h.discrepancyError(w, err, "reading a discrepancy") {
		return
	}
	writeJSON(w, http.StatusOK, detailOf(d, events))
}

func detailOf(d store.Discrepancy, events []store.DiscrepancyEvent) discrepancyDetail {
	out := discrepancyDetail{Discrepancy: toDiscrepancyView(d), Events: []eventView{}}
	for _, e := range events {
		out.Events = append(out.Events, toEventView(e))
	}
	return out
}

type statusRequest struct {
	Status string `json:"status"`
	Note   string `json:"note"`
}

// setDiscrepancyStatus records a person's decision about a discrepancy.
func (h *handlers) setDiscrepancyStatus(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	var req statusRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Note) > maxNoteLength {
		writeError(w, http.StatusBadRequest, "That note is too long. Keep it under 2000 characters.")
		return
	}
	id := r.PathValue("discId")
	if _, err := h.deps.Discrepancies.SetDiscrepancyStatus(r.Context(), projectID, id, req.Status, req.Note); h.discrepancyError(w, err, "changing a status") {
		return
	}
	d, events, err := h.deps.Discrepancies.GetDiscrepancy(r.Context(), projectID, id)
	if h.discrepancyError(w, err, "reading a discrepancy after a status change") {
		return
	}
	writeJSON(w, http.StatusOK, detailOf(d, events))
}

type noteRequest struct {
	Note string `json:"note"`
}

func (h *handlers) addDiscrepancyNote(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	var req noteRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Note) > maxNoteLength {
		writeError(w, http.StatusBadRequest, "That note is too long. Keep it under 2000 characters.")
		return
	}
	id := r.PathValue("discId")
	if h.discrepancyError(w, h.deps.Discrepancies.AddDiscrepancyNote(r.Context(), projectID, id, req.Note), "adding a note") {
		return
	}
	d, events, err := h.deps.Discrepancies.GetDiscrepancy(r.Context(), projectID, id)
	if h.discrepancyError(w, err, "reading a discrepancy after a note") {
		return
	}
	writeJSON(w, http.StatusOK, detailOf(d, events))
}

// discrepancyError answers for the errors the store gives and reports whether it did.
func (h *handlers) discrepancyError(w http.ResponseWriter, err error, doing string) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "That discrepancy does not exist.")
	case errors.Is(err, store.ErrBadStatus):
		writeError(w, http.StatusBadRequest, "Choose one of: needs review, under investigation, explained, resolved, unable to determine.")
	case errors.Is(err, store.ErrNoChange):
		writeError(w, http.StatusConflict, "It already has that status.")
	case errors.Is(err, store.ErrEmptyNote):
		writeError(w, http.StatusBadRequest, "Write something in the note first.")
	default:
		serverError(w, doing, err)
	}
	return true
}

// ---- dashboard ----

// statusCounts has every status, so the page never has to guess at a missing key.
type statusCounts struct {
	NeedsReview        int `json:"needs_review"`
	UnderInvestigation int `json:"under_investigation"`
	Explained          int `json:"explained"`
	Resolved           int `json:"resolved"`
	UnableToDetermine  int `json:"unable_to_determine"`
}

type priorityCounts struct {
	High   int `json:"high"`
	Medium int `json:"medium"`
	Low    int `json:"low"`
}

type dashboardView struct {
	Documents struct {
		Total int `json:"total"`
		// Confirmed documents are the only ones that are reconciled.
		Confirmed int `json:"confirmed"`
		// Waiting are read but not yet confirmed by a person.
		Waiting int `json:"waiting"`
		Failed  int `json:"failed"`
	} `json:"documents"`
	Purchases struct {
		Total    int `json:"total"`
		Complete int `json:"complete"`
	} `json:"purchases"`
	Discrepancies struct {
		// Open are the ones still needing a person: needs review plus under investigation.
		Open       int            `json:"open"`
		ByStatus   statusCounts   `json:"byStatus"`
		OpenByRank priorityCounts `json:"openByPriority"`
		// NoLongerFound were flagged before; the current documents no longer produce them.
		NoLongerFound int `json:"noLongerFound"`
		// OpenAmount is what the open findings that can be priced come to in money.
		OpenAmount openAmountView `json:"openAmount"`
		// FirstOpenID is the record id of the open finding to look at first (the highest priority, and of
		// those the earliest in the reconciliation's order); empty when nothing is open. The page links to it.
		FirstOpenID string `json:"firstOpenId"`
	} `json:"discrepancies"`
	// Outstanding counts items still to be delivered.
	Outstanding int               `json:"outstanding"`
	Recent      []recentEventView `json:"recent"`
}

// openAmountView adds up what the open quantity findings come to at their invoices' own printed unit prices.
// Total is exact, and null when no open finding can be priced. Priced and Unpriced say how many open
// findings it covers and how many it does not, so the figure is never read as the whole picture. It
// adds no tax, and is in whatever currency the invoices print (the documents carry no currency code).
type openAmountView struct {
	Total    *string `json:"total"`
	Priced   int     `json:"priced"`
	Unpriced int     `json:"unpriced"`
}

func buildDashboard(docs []store.Document, rec reconciliationView, recorded []store.Discrepancy, recent []store.RecentEvent) dashboardView {
	var v dashboardView
	for _, d := range docs {
		v.Documents.Total++
		switch d.Status {
		case "verified":
			v.Documents.Confirmed++
		case "ready_for_review":
			v.Documents.Waiting++
		case "failed":
			v.Documents.Failed++
		}
	}
	for _, p := range rec.Purchases {
		v.Purchases.Total++
		if p.Complete {
			v.Purchases.Complete++
		}
		v.Outstanding += len(p.Outstanding)
	}
	priced := map[string]*atStakeView{}
	for _, p := range rec.Purchases {
		for _, f := range p.Findings {
			if f.AtStake != nil {
				priced[f.Fingerprint] = f.AtStake
			}
		}
	}
	sum := new(big.Rat)
	openRecord := map[string]store.Discrepancy{}
	for _, d := range recorded {
		if d.Active && (d.Status == store.StatusNeedsReview || d.Status == store.StatusUnderInvestigation) {
			openRecord[d.Fingerprint] = d
		}
	}
	rank := func(priority string) int {
		switch priority {
		case "high":
			return 0
		case "medium":
			return 1
		}
		return 2
	}
	best := 3
	for _, p := range rec.Purchases {
		for _, f := range p.Findings {
			if d, ok := openRecord[f.Fingerprint]; ok && rank(d.Priority) < best {
				best, v.Discrepancies.FirstOpenID = rank(d.Priority), d.ID
			}
		}
	}
	for _, d := range recorded {
		if !d.Active {
			v.Discrepancies.NoLongerFound++
			continue
		}
		c := &v.Discrepancies.ByStatus
		switch d.Status {
		case store.StatusNeedsReview:
			c.NeedsReview++
		case store.StatusUnderInvestigation:
			c.UnderInvestigation++
		case store.StatusExplained:
			c.Explained++
		case store.StatusResolved:
			c.Resolved++
		case store.StatusUnableToDetermine:
			c.UnableToDetermine++
		}
		if d.Status == store.StatusNeedsReview || d.Status == store.StatusUnderInvestigation {
			v.Discrepancies.Open++
			if a := priced[d.Fingerprint]; a != nil {
				if x, ok := new(big.Rat).SetString(a.Amount); ok {
					sum.Add(sum, x)
					v.Discrepancies.OpenAmount.Priced++
				} else {
					v.Discrepancies.OpenAmount.Unpriced++
				}
			} else {
				v.Discrepancies.OpenAmount.Unpriced++
			}
			switch d.Priority {
			case "high":
				v.Discrepancies.OpenByRank.High++
			case "medium":
				v.Discrepancies.OpenByRank.Medium++
			default:
				v.Discrepancies.OpenByRank.Low++
			}
		}
	}
	if v.Discrepancies.OpenAmount.Priced > 0 {
		t := reconcile.Q(sum)
		v.Discrepancies.OpenAmount.Total = &t
	}
	v.Recent = []recentEventView{}
	for _, e := range recent {
		v.Recent = append(v.Recent, recentEventView{eventView: toEventView(e.DiscrepancyEvent), DiscrepancyID: e.DiscrepancyID, Summary: e.Summary, PurchaseLabel: e.TransactionLabel})
	}
	return v
}

func (h *handlers) getDashboard(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	in, err := h.loadInputs(r.Context(), projectID)
	if err != nil {
		serverError(w, "building the dashboard", err)
		return
	}
	view := buildReconciliation(buildMatches(in.docs, in.ext, in.decisions), in.docs, in.ext, h.today())
	recorded, err := h.deps.Discrepancies.SyncDiscrepancies(r.Context(), projectID, findingsToRecord(view))
	if err != nil {
		serverError(w, "recording findings for the dashboard", err)
		return
	}
	recent, err := h.deps.Discrepancies.ListRecentDiscrepancyEvents(r.Context(), projectID, 8)
	if err != nil {
		serverError(w, "reading recent activity", err)
		return
	}
	writeJSON(w, http.StatusOK, buildDashboard(in.docs, view, recorded, recent))
}
