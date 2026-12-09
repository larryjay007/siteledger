package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"siteledger/internal/agent"
	"siteledger/internal/llm"
	"siteledger/internal/store"
)

// InvestigationStore keeps investigations: what the Investigator agent did about a finding.
type InvestigationStore interface {
	StartInvestigation(ctx context.Context, projectID, discrepancyID, signature, promptVersion string, maxCalls, dailyCap int) (store.Investigation, error)
	SaveInvestigationProgress(ctx context.Context, id string, p store.InvestigationProgress) error
	FinishInvestigation(ctx context.Context, id string, r store.InvestigationResult) error
	ListInvestigations(ctx context.Context, projectID, discrepancyID string, limit int) ([]store.Investigation, error)
	GetInvestigation(ctx context.Context, projectID, id string) (store.Investigation, error)
	InvestigationCallsToday(ctx context.Context) (int, error)
}

// Investigator is what runs investigations. When Deps.Investigator is nil the server can still show stored
// investigations, but cannot start one.
type Investigator struct {
	Generator llm.Generator
	Config    agent.Config
	// DailyCalls is the most model calls investigations may use in 24 hours, across everyone.
	DailyCalls int
}

// ---- the agent's view of one finding, read from the project ----

// errFindingGone means the finding is no longer produced by the project's current documents.
var errFindingGone = errors.New("the finding is not in the project's current data")

// investigationSource is an agent.Source bound to one project and one finding. It holds a snapshot of the
// project's documents and reconciliation taken when it was made, so the agent, and the signature of what it
// saw, are about the same data. It has no way to change anything.
type investigationSource struct {
	h         *handlers
	projectID string
	disc      store.Discrepancy
	docs      map[string]store.Document
	ext       map[string]store.Extraction
	order     []string // document ids in the order the project lists them
	finding   findingView
	purchase  purchaseReconciliation
	links     []linkView
	pages     map[string][]store.Page
}

func (h *handlers) newInvestigationSource(ctx context.Context, projectID, discID string) (*investigationSource, error) {
	disc, _, err := h.deps.Discrepancies.GetDiscrepancy(ctx, projectID, discID)
	if err != nil {
		return nil, err
	}
	in, err := h.loadInputs(ctx, projectID)
	if err != nil {
		return nil, err
	}
	m := buildMatches(in.docs, in.ext, in.decisions)
	view := buildReconciliation(m, in.docs, in.ext, h.today())

	s := &investigationSource{h: h, projectID: projectID, disc: disc, docs: map[string]store.Document{}, ext: in.ext, pages: map[string][]store.Page{}}
	for _, d := range in.docs {
		s.docs[d.ID] = d
		s.order = append(s.order, d.ID)
	}
	found := false
	for _, p := range view.Purchases {
		for _, f := range p.Findings {
			if f.Fingerprint == disc.Fingerprint {
				s.finding, s.purchase, found = f, p, true
			}
		}
	}
	if !found {
		return nil, errFindingGone
	}
	for _, t := range m.Transactions {
		if t.Key == s.purchase.Key {
			s.links = t.Documents
		}
	}
	return s, nil
}

func (s *investigationSource) docType(id string) string {
	if d, ok := s.docs[id]; ok && d.DocType != nil {
		return *d.DocType
	}
	return ""
}

func (s *investigationSource) reference(id string) string {
	for _, f := range s.ext[id].Fields {
		if f.Name == "reference" {
			return f.Value
		}
	}
	return ""
}

func (s *investigationSource) ref(id string) agent.DocRef {
	d := s.docs[id]
	return agent.DocRef{ID: id, Filename: d.OriginalFilename, Type: s.docType(id), Reference: s.reference(id), Status: d.Status}
}

func (s *investigationSource) Finding(context.Context) (agent.FindingInfo, error) {
	f := s.finding
	out := agent.FindingInfo{ID: s.disc.ID, Kind: f.Kind, Priority: f.Priority, Status: s.disc.Status, Summary: f.Summary, Material: f.Material,
		Unit: f.Unit, PurchaseLabel: s.purchase.Label}
	if f.Expected != nil {
		out.Expected = *f.Expected
	}
	if f.Actual != nil {
		out.Actual = *f.Actual
	}
	if f.Difference != nil {
		out.Difference = *f.Difference
	}
	for _, e := range f.Evidence {
		out.Evidence = append(out.Evidence, agent.EvidenceRef{DocumentID: e.DocumentID, Filename: e.Filename, DocType: s.docType(e.DocumentID),
			Page: e.Page, Excerpt: e.Excerpt, Field: e.Field, Value: e.Value})
	}
	if a := f.AtStake; a != nil {
		out.AtStake = &agent.AtStakeInfo{Amount: a.Amount, UnitPrice: a.UnitPrice, DocumentID: a.DocumentID, Filename: a.Filename, Page: a.Page}
	}
	return out, nil
}

func (s *investigationSource) Purchase(context.Context) (agent.PurchaseInfo, error) {
	p := s.purchase
	out := agent.PurchaseInfo{Label: p.Label, Complete: p.Complete, Questions: append([]string{}, p.Questions...)}
	for _, l := range s.links {
		out.Documents = append(out.Documents, s.ref(l.DocumentID))
		if l.Strength == "conflicting" {
			why := strings.Join(l.Conflicts, "; ")
			if why == "" {
				why = "it does not agree with the rest of the purchase"
			}
			out.Held = append(out.Held, fmt.Sprintf("The %s %s is held out of the figures: %s.", docWord(s.docType(l.DocumentID)), l.Reference, why))
		}
	}
	for _, w := range p.Waiting {
		out.Held = append(out.Held, fmt.Sprintf("The %s %s is waiting for a person to confirm it, so it is not in the figures.", docWord(w.Type), w.Filename))
	}
	for _, r := range p.Rows {
		out.Rows = append(out.Rows, agent.RowTotals{Material: r.Material, Unit: r.Unit, Ordered: r.Ordered, Dispatched: r.Dispatched, Received: r.Received, Invoiced: r.Invoiced})
	}
	for _, o := range p.Outstanding {
		out.Outstanding = append(out.Outstanding, agent.OutstandingInfo{Material: o.Material, Unit: o.Unit, Quantity: o.Quantity, Scheduled: o.Scheduled, Overdue: o.Overdue})
	}
	return out, nil
}

func docWord(t string) string {
	switch t {
	case "purchase_order":
		return "purchase order"
	case "delivery_note":
		return "delivery note"
	case "receiving_report":
		return "receiving report"
	case "invoice":
		return "invoice"
	}
	return "document"
}

func (s *investigationSource) Document(_ context.Context, id string) (agent.DocumentInfo, error) {
	d, ok := s.docs[id]
	if !ok {
		return agent.DocumentInfo{}, agent.ErrOutOfScope
	}
	out := agent.DocumentInfo{DocRef: s.ref(id)}
	if d.Status != "verified" {
		// Only values a person has confirmed are shown, as in the reconciliation.
		return out, nil
	}
	ex := s.ext[id]
	for _, f := range ex.Fields {
		fi := agent.FieldInfo{Name: f.Name, Value: f.Value, Normalized: f.Normalized, Excerpt: f.SourceExcerpt, ByPerson: f.Source != "ai"}
		if f.SourcePage != nil {
			fi.Page = *f.SourcePage
		}
		if f.OriginalValue != nil && f.Source != "ai" {
			fi.OriginalValue = *f.OriginalValue
		}
		out.Fields = append(out.Fields, fi)
	}
	for _, it := range ex.Items {
		ri := agent.RowInfo{Line: it.LineNumber, Description: it.Description, Specification: it.Specification, Unit: it.Unit, Excerpt: it.SourceExcerpt, ByPerson: it.Source != "ai"}
		ri.Quantity, ri.UnitPrice, ri.Total = deref(it.Quantity), deref(it.UnitPrice), deref(it.Total)
		if it.SourcePage != nil {
			ri.Page = *it.SourcePage
		}
		out.Rows = append(out.Rows, ri)
	}
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *investigationSource) pagesOf(ctx context.Context, id string) ([]store.Page, error) {
	if p, ok := s.pages[id]; ok {
		return p, nil
	}
	p, err := s.h.deps.Documents.ListPages(ctx, s.projectID, id)
	if err != nil {
		return nil, err
	}
	s.pages[id] = p
	return p, nil
}

func (s *investigationSource) pageText(ctx context.Context, id string, pg store.Page) agent.PageText {
	return agent.PageText{DocumentID: id, Filename: s.docs[id].OriginalFilename, DocType: s.docType(id), Reference: s.reference(id), Page: pg.PageNumber, Text: pg.Text}
}

func (s *investigationSource) Page(ctx context.Context, id string, page int) (agent.PageText, error) {
	if _, ok := s.docs[id]; !ok {
		return agent.PageText{}, agent.ErrOutOfScope
	}
	pages, err := s.pagesOf(ctx, id)
	if err != nil {
		return agent.PageText{}, err
	}
	for _, pg := range pages {
		if pg.PageNumber == page {
			return s.pageText(ctx, id, pg), nil
		}
	}
	return agent.PageText{}, agent.ErrNoPage
}

func (s *investigationSource) Pages(ctx context.Context) ([]agent.PageText, error) {
	var out []agent.PageText
	for _, id := range s.order {
		pages, err := s.pagesOf(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, pg := range pages {
			out = append(out, s.pageText(ctx, id, pg))
		}
	}
	return out, nil
}

// History is what people and earlier investigations have recorded. Earlier investigations are labelled as
// AI output by the tool that shows them.
func (s *investigationSource) History(ctx context.Context) (agent.HistoryInfo, error) {
	var out agent.HistoryInfo
	_, events, err := s.h.deps.Discrepancies.GetDiscrepancy(ctx, s.projectID, s.disc.ID)
	if err != nil {
		return out, err
	}
	for _, e := range events {
		switch e.EventType {
		case "note":
			out.Notes = append(out.Notes, agent.NoteInfo{Kind: "note", Text: e.Note, At: e.CreatedAt})
		case "status_changed":
			text := strings.ReplaceAll(deref(e.ToStatus), "_", " ")
			if e.Note != "" {
				text += " (" + e.Note + ")"
			}
			out.Notes = append(out.Notes, agent.NoteInfo{Kind: "status", Text: text, At: e.CreatedAt})
		}
	}
	if s.h.deps.Investigations != nil {
		list, err := s.h.deps.Investigations.ListInvestigations(ctx, s.projectID, s.disc.ID, 5)
		if err != nil {
			return out, err
		}
		current, _ := s.signature(ctx)
		for _, v := range list {
			if v.Status == store.InvRunning {
				continue
			}
			var rep struct {
				Summary string `json:"summary"`
			}
			_ = json.Unmarshal(v.Report, &rep)
			if rep.Summary == "" {
				continue
			}
			out.Earlier = append(out.Earlier, agent.EarlierInfo{ID: v.ID, Status: v.Status, Summary: rep.Summary, At: v.CreatedAt, Stale: v.DataSignature != current})
		}
	}
	return out, nil
}

// signature fingerprints the confirmed data the agent can see about this finding.
func (s *investigationSource) signature(ctx context.Context) (string, error) {
	f, _ := s.Finding(ctx)
	p, _ := s.Purchase(ctx)
	var docs []agent.DocumentInfo
	for _, l := range s.links {
		d, err := s.Document(ctx, l.DocumentID)
		if err != nil {
			return "", err
		}
		docs = append(docs, d)
	}
	return agent.Signature(f, p, docs), nil
}

// ---- what the API returns ----

type investigationView struct {
	ID            string          `json:"id"`
	DiscrepancyID string          `json:"discrepancyId"`
	Status        string          `json:"status"`
	Reason        string          `json:"reason"`
	Model         string          `json:"model"`
	PromptVersion string          `json:"promptVersion"`
	CallsUsed     int             `json:"callsUsed"`
	Steps         json.RawMessage `json:"steps"`
	Report        json.RawMessage `json:"report"`
	// OutOfDate is true when the confirmed data has changed since the agent looked at it. It is never true
	// while the investigation is running.
	OutOfDate  bool       `json:"outOfDate"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

func toInvestigationView(v store.Investigation, currentSignature string) investigationView {
	return investigationView{ID: v.ID, DiscrepancyID: v.DiscrepancyID, Status: v.Status, Reason: v.Reason, Model: v.Model, PromptVersion: v.PromptVersion,
		CallsUsed: v.CallsUsed, Steps: v.Steps, Report: v.Report, OutOfDate: v.Status != store.InvRunning && v.DataSignature != currentSignature,
		CreatedAt: v.CreatedAt, FinishedAt: v.FinishedAt}
}

type investigationList struct {
	Investigations []investigationView `json:"investigations"`
	// CanStart is true when this server has a model configured, so a person can start one.
	CanStart bool `json:"canStart"`
}

// currentSignature is the signature of the finding's data now, or "" when the finding no longer exists
// (every stored investigation is then out of date).
func (h *handlers) currentSignature(ctx context.Context, projectID, discID string) string {
	src, err := h.newInvestigationSource(ctx, projectID, discID)
	if err != nil {
		return ""
	}
	sig, err := src.signature(ctx)
	if err != nil {
		return ""
	}
	return sig
}

// ---- handlers ----

const maxListedInvestigations = 10

func (h *handlers) listInvestigations(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	discID := r.PathValue("discId")
	if _, _, err := h.deps.Discrepancies.GetDiscrepancy(r.Context(), projectID, discID); err != nil {
		h.discrepancyError(w, err, "reading the finding")
		return
	}
	list, err := h.deps.Investigations.ListInvestigations(r.Context(), projectID, discID, maxListedInvestigations)
	if err != nil {
		serverError(w, "listing investigations", err)
		return
	}
	out := investigationList{Investigations: []investigationView{}, CanStart: h.deps.Investigator != nil}
	if len(list) > 0 {
		sig := h.currentSignature(r.Context(), projectID, discID)
		for _, v := range list {
			out.Investigations = append(out.Investigations, toInvestigationView(v, sig))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) getInvestigation(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	v, err := h.deps.Investigations.GetInvestigation(r.Context(), projectID, r.PathValue("invId"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "That investigation does not exist.")
		return
	}
	if err != nil {
		serverError(w, "reading an investigation", err)
		return
	}
	sig := ""
	if v.Status != store.InvRunning {
		sig = h.currentSignature(r.Context(), projectID, v.DiscrepancyID)
	}
	writeJSON(w, http.StatusOK, toInvestigationView(v, sig))
}

func (h *handlers) startInvestigation(w http.ResponseWriter, r *http.Request) {
	projectID, ok := h.requireProject(w, r)
	if !ok {
		return
	}
	if h.deps.Investigator == nil {
		writeError(w, http.StatusNotImplemented, "The investigator is not switched on for this server.")
		return
	}
	discID := r.PathValue("discId")
	src, err := h.newInvestigationSource(r.Context(), projectID, discID)
	if errors.Is(err, errFindingGone) {
		writeError(w, http.StatusConflict, "This finding is no longer in the project's current data, so there is nothing to investigate.")
		return
	}
	if err != nil {
		h.discrepancyError(w, err, "preparing an investigation")
		return
	}
	sig, err := src.signature(r.Context())
	if err != nil {
		serverError(w, "preparing an investigation", err)
		return
	}
	inv := h.deps.Investigator
	cfg := inv.Config
	if cfg.MaxCalls < 1 {
		cfg.MaxCalls = agent.DefaultConfig().MaxCalls
	}
	started, err := h.deps.Investigations.StartInvestigation(r.Context(), projectID, discID, sig, agent.PromptVersion, cfg.MaxCalls, inv.DailyCalls)
	switch {
	case errors.Is(err, store.ErrInvestigationBusy):
		writeError(w, http.StatusConflict, "Another investigation is running. Please try again in a minute.")
		return
	case errors.Is(err, store.ErrInvestigationCap):
		writeError(w, http.StatusTooManyRequests, "This free demo has used all the model calls it allows for investigations in the last 24 hours. Please try again later.")
		return
	case err != nil:
		h.discrepancyError(w, err, "starting an investigation")
		return
	}
	go h.runInvestigation(started.ID, src, cfg)
	writeJSON(w, http.StatusAccepted, toInvestigationView(started, ""))
}

// runInvestigation runs the agent in the background and records every step as it happens. Whatever goes
// wrong, the investigation ends up in a final state: it is never left "running".
func (h *handlers) runInvestigation(id string, src *investigationSource, cfg agent.Config) {
	ctx := context.Background()
	var out agent.Outcome
	// What has been done so far, kept here as well as in the database: if the agent panics it never returns an
	// Outcome, and the steps already taken must not be lost.
	var doneSteps []agent.Step
	var doneFacts []agent.Fact
	callsMade := cfg.MaxCalls // if the agent panics, assume the whole budget was spent: the daily cap errs on the safe side
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("investigation %s: the agent panicked: %v", id, rec)
			out = agent.Outcome{Status: agent.StatusFailed, Reason: "The investigation stopped because of an unexpected problem.", Steps: doneSteps, Facts: doneFacts, CallsUsed: callsMade}
		}
		h.finishInvestigation(ctx, id, out)
	}()

	cfg.OnStep = func(p agent.Progress) {
		doneSteps, doneFacts = p.Steps, p.Facts
		sj, err1 := json.Marshal(p.Steps)
		fj, err2 := json.Marshal(p.Facts)
		if err1 != nil || err2 != nil {
			return
		}
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := h.deps.Investigations.SaveInvestigationProgress(pctx, id, store.InvestigationProgress{Steps: sj, Facts: fj, CallsUsed: p.CallsUsed}); err != nil {
			log.Printf("investigation %s: saving progress: %v", id, err)
		}
	}
	out = agent.Run(ctx, h.deps.Investigator.Generator, src, cfg)
}

func (h *handlers) finishInvestigation(ctx context.Context, id string, out agent.Outcome) {
	steps, _ := json.Marshal(out.Steps)
	facts, _ := json.Marshal(out.Facts)
	if out.Steps == nil {
		steps = []byte("[]")
	}
	if out.Facts == nil {
		facts = []byte("[]")
	}
	res := store.InvestigationResult{Status: string(out.Status), Reason: out.Reason, Model: out.Model, Steps: steps, Facts: facts, CallsUsed: out.CallsUsed}
	if out.Report != nil {
		if rj, err := json.Marshal(out.Report); err == nil {
			res.Report = rj
		}
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := h.deps.Investigations.FinishInvestigation(fctx, id, res); err != nil {
		log.Printf("investigation %s: recording the result: %v", id, err)
	}
}
