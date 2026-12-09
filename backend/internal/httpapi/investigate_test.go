package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"siteledger/internal/agent"
	"siteledger/internal/llm"
	"siteledger/internal/store"
)

// ---- fakes ----

// memInvestigations is an in-memory InvestigationStore with the real one's rules (one at a time, a daily cap).
type memInvestigations struct {
	mu        sync.Mutex
	rows      []*store.Investigation
	busyErr   error
	capErr    error
	saves     int
	started   []string
	failStart error
}

func (m *memInvestigations) StartInvestigation(_ context.Context, projectID, discID, sig, prompt string, maxCalls, cap int) (store.Investigation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failStart != nil {
		return store.Investigation{}, m.failStart
	}
	if m.busyErr != nil {
		return store.Investigation{}, m.busyErr
	}
	if m.capErr != nil {
		return store.Investigation{}, m.capErr
	}
	for _, r := range m.rows {
		if r.Status == store.InvRunning {
			return store.Investigation{}, store.ErrInvestigationBusy
		}
	}
	v := &store.Investigation{ID: fmt.Sprintf("inv-%d", len(m.rows)+1), ProjectID: projectID, DiscrepancyID: discID, Status: store.InvRunning, DataSignature: sig,
		PromptVersion: prompt, Steps: json.RawMessage("[]"), Facts: json.RawMessage("[]"), Report: json.RawMessage("null"), CreatedAt: time.Date(2026, 12, 10, 9, len(m.rows), 0, 0, time.UTC)}
	m.rows = append(m.rows, v)
	m.started = append(m.started, fmt.Sprintf("%s/%d/%d", discID, maxCalls, cap))
	return *v, nil
}

func (m *memInvestigations) find(id string) *store.Investigation {
	for _, r := range m.rows {
		if r.ID == id {
			return r
		}
	}
	return nil
}

func (m *memInvestigations) SaveInvestigationProgress(_ context.Context, id string, p store.InvestigationProgress) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil && r.Status == store.InvRunning {
		r.Steps, r.Facts, r.CallsUsed = p.Steps, p.Facts, p.CallsUsed
		m.saves++
	}
	return nil
}

func (m *memInvestigations) FinishInvestigation(_ context.Context, id string, res store.InvestigationResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil && r.Status == store.InvRunning {
		r.Status, r.Reason, r.Model, r.Steps, r.Facts, r.CallsUsed = res.Status, res.Reason, res.Model, res.Steps, res.Facts, res.CallsUsed
		if len(res.Report) > 0 {
			r.Report = res.Report
		}
		now := time.Now()
		r.FinishedAt = &now
	}
	return nil
}

func (m *memInvestigations) ListInvestigations(_ context.Context, projectID, discID string, limit int) ([]store.Investigation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Investigation
	for i := len(m.rows) - 1; i >= 0; i-- {
		if r := m.rows[i]; r.ProjectID == projectID && r.DiscrepancyID == discID && len(out) < limit {
			out = append(out, *r)
		}
	}
	return out, nil
}

func (m *memInvestigations) GetInvestigation(_ context.Context, projectID, id string) (store.Investigation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil && r.ProjectID == projectID {
		return *r, nil
	}
	return store.Investigation{}, store.ErrNotFound
}

func (m *memInvestigations) InvestigationCallsToday(context.Context) (int, error) { return 0, nil }

func (m *memInvestigations) status(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.find(id).Status
}

// scopedDocuments filters like the real store: a project sees only its own documents, and each document
// has its own pages.
type scopedDocuments struct {
	*extDocuments
	pagesBy map[string][]string
}

func (s *scopedDocuments) ListDocuments(_ context.Context, projectID string) ([]store.Document, error) {
	var out []store.Document
	for _, d := range s.docs {
		if d.ProjectID == projectID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *scopedDocuments) ListPages(_ context.Context, projectID, id string) ([]store.Page, error) {
	if d, ok := s.docs[id]; !ok || d.ProjectID != projectID {
		return nil, store.ErrNotFound
	}
	var out []store.Page
	for i, t := range s.pagesBy[id] {
		out = append(out, store.Page{PageNumber: i + 1, Text: t})
	}
	return out, nil
}

// scriptModel answers each call from a script of functions of the prompt.
type scriptModel struct {
	mu      sync.Mutex
	script  []func(prompt string) string
	prompts []string
	panicOn int // 1-based call that panics; 0 never
	delay   time.Duration
}

func (s *scriptModel) GenerateJSON(_ context.Context, req llm.Request) (llm.Response, error) {
	s.mu.Lock()
	s.prompts = append(s.prompts, req.Prompt)
	i := len(s.prompts)
	s.mu.Unlock()
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	if s.panicOn == i {
		panic("the model client blew up")
	}
	if i > len(s.script) {
		return llm.Response{}, errors.New("the script ran out")
	}
	return llm.Response{Text: s.script[i-1](req.Prompt), Model: "fake-model"}, nil
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

var labelRE = regexp.MustCompile(`(?m)^(F\d+) .*$`)

// idIn finds the label of the fact whose line in the prompt contains the words.
func idIn(prompt, words string) string {
	for _, m := range labelRE.FindAllString(prompt, -1) {
		if strings.Contains(m, words) {
			return strings.SplitN(m, " ", 2)[0]
		}
	}
	return "F0"
}

// ---- the fixture: scenario B with quotes, pages and prices ----

const invProject = testProject

type invEnv struct {
	router http.Handler
	docs   *scopedDocuments
	disc   *fakeDiscrepancies
	invs   *memInvestigations
	model  *scriptModel
	discID string
}

func invFixture() (map[string]store.Document, map[string]store.Extraction, map[string][]string) {
	docs, ext := purchaseB("verified")
	m := map[string]store.Document{}
	for _, d := range docs {
		m[d.ID] = d
	}
	row := func(desc string, qty, price string, excerpt string) store.LineItem {
		p := 1
		it := store.LineItem{LineNumber: 1, Description: desc, Unit: "lengths", Quantity: &qty, SourcePage: &p, SourceExcerpt: excerpt, Source: "ai", Verified: true}
		if price != "" {
			it.UnitPrice = &price
		}
		return it
	}
	setRows := func(id string, items ...store.LineItem) {
		e := ext[id]
		e.Items = items
		ext[id] = e
	}
	setRows("po", row("12mm rebar, 12m", "100.0000", "9500.0000", "1  12mm rebar, 12m   100  lengths  9,500.00"))
	setRows("dn", row("12mm rebar, 12m", "100.0000", "", "1  12mm rebar, 12m   100  lengths"))
	setRows("grn", row("12mm rebar, 12m", "92.0000", "", "1  12mm rebar, 12m    92  lengths"))
	setRows("inv", row("12mm rebar, 12m", "100.0000", "9500.0000", "1  12mm rebar, 12m   100  lengths   9,500.00"))
	g := ext["grn"]
	p := 1
	g.Fields = append(g.Fields, store.Field{Name: "remarks", Value: "Counted at offloading by the store keeper.", Source: "ai", Verified: true, SourcePage: &p,
		SourceExcerpt: "Remarks   Counted at offloading   by the store keeper."})
	ext["grn"] = g
	pages := map[string][]string{
		"po":  {"PURCHASE ORDER\nOrder no PO-B\n1  12mm rebar, 12m   100  lengths  9,500.00"},
		"dn":  {"DELIVERY NOTE\nDN-B  Order PO-B\n1  12mm rebar, 12m   100  lengths"},
		"grn": {"RECEIVING REPORT\nGRN-B  Order PO-B  Delivery DN-B\n1  12mm rebar, 12m    92  lengths\nRemarks   Counted at offloading   by the store keeper."},
		"inv": {"INVOICE\nINV-B  Order PO-B\n1  12mm rebar, 12m   100  lengths   9,500.00"},
	}
	return m, ext, pages
}

func newInvEnv(t *testing.T, readOnly bool, model *scriptModel, investigator bool) *invEnv {
	t.Helper()
	docMap, ext, pages := invFixture()
	fd := &fakeDocuments{docs: docMap}
	sd := &scopedDocuments{extDocuments: &extDocuments{fakeDocuments: fd, ext: ext}, pagesBy: pages}
	fk := newFakeDiscrepancies()
	mi := &memInvestigations{}
	deps := Deps{
		Projects:       &fakeProjects{getValue: store.Project{ID: invProject, Name: "P", ReadOnly: readOnly}},
		Documents:      sd,
		Files:          mustLocal(t, t.TempDir()),
		Matches:        &fakeMatchStore{},
		Discrepancies:  fk,
		Investigations: mi,
		Now:            func() time.Time { return testToday },
	}
	if investigator {
		deps.Investigator = &Investigator{Generator: model, Config: agent.Config{MaxCalls: 6, Timeout: 10 * time.Second}, DailyCalls: 10}
	}
	e := &invEnv{router: NewRouter(deps), docs: sd, disc: fk, invs: mi, model: model}
	// Reconciling records the finding, as a person's first look at the page would.
	rec := call(e.router, "GET", base()+"/reconciliation", "")
	var v reconciliationView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Purchases) == 0 || len(v.Purchases[0].Findings) == 0 {
		t.Fatalf("fixture: %d %s", rec.Code, rec.Body)
	}
	e.discID = v.Purchases[0].Findings[0].DiscrepancyID
	return e
}

func (e *invEnv) url(suffix string) string {
	return base() + "/discrepancies/" + e.discID + "/investigations" + suffix
}

// wait polls until the investigation is no longer running.
func (e *invEnv) wait(t *testing.T, id string) investigationView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec := call(e.router, "GET", base()+"/investigations/"+id, "")
		var v investigationView
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if v.Status != store.InvRunning {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the investigation never finished")
	return investigationView{}
}

// theUsualRun is what a good model does on scenario B: look, open the receiving report, search, then report.
func theUsualRun() *scriptModel {
	return &scriptModel{script: []func(string) string{
		func(string) string {
			return js(map[string]any{"action": "use_tools", "tool_calls": []any{
				map[string]any{"tool": "get_finding", "reason": "see what the program found"},
				map[string]any{"tool": "get_purchase", "reason": "see the purchase"}}})
		},
		func(string) string {
			return js(map[string]any{"action": "use_tools", "tool_calls": []any{
				map[string]any{"tool": "get_document", "reason": "the lower figure comes from here", "document_id": "grn"},
				map[string]any{"tool": "search_documents", "reason": "is damage mentioned anywhere", "query": "damaged"}}})
		},
		func(p string) string {
			diff := idIn(p, "The difference between the two figures")
			money := idIn(p, "comes to at the invoice's own unit price")
			remark := idIn(p, "remarks: Counted at offloading")
			search := idIn(p, "searched all")
			return js(map[string]any{"action": "finish", "report": map[string]any{
				"summary": "The program found a difference of {" + diff + "} between invoiced and received.",
				"claims": []any{
					map[string]any{"classification": "established_fact", "text": "The difference is {" + diff + "}, worth {" + money + "} at the invoice price.", "fact_ids": []string{diff, money}},
					map[string]any{"classification": "established_fact", "text": `The receiving report's only remark is "Counted at offloading by the store keeper".`, "fact_ids": []string{remark}},
					map[string]any{"classification": "evidence_gap", "text": "No page mentions damage or rejection.", "fact_ids": []string{search}},
					map[string]any{"classification": "suggested_action", "text": "Ask the store keeper what the count at offloading covered.", "fact_ids": []string{}},
				}}})
		},
	}}
}

// ---- tests ----

func TestAPersonStartsAnInvestigationAndWatchesItFinish(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	rec := call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var started investigationView
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if started.Status != store.InvRunning || started.ID == "" || started.OutOfDate || started.DiscrepancyID != e.discID {
		t.Fatalf("started = %+v", started)
	}
	if got := e.invs.started; len(got) != 1 || got[0] != e.discID+"/6/10" {
		t.Errorf("the budget given to the store = %v", got)
	}

	done := e.wait(t, started.ID)
	if done.Status != store.InvCompleted || done.CallsUsed != 3 || done.Model != "fake-model" || done.FinishedAt == nil || done.OutOfDate {
		t.Fatalf("done = %+v reason %q", done, done.Reason)
	}
	var steps []agent.Step
	_ = json.Unmarshal(done.Steps, &steps)
	var tools []string
	for _, s := range steps {
		tools = append(tools, s.Tool)
	}
	if strings.Join(tools, ",") != "get_finding,get_purchase,get_document,search_documents" {
		t.Errorf("steps = %v", tools)
	}
	var rep agent.Report
	if err := json.Unmarshal(done.Report, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Removed) != 0 || len(rep.Claims) != 4 {
		t.Fatalf("report = %+v", rep)
	}
	if !strings.Contains(rep.Summary, "difference of 8 lengths") || rep.Exposure == nil || rep.Exposure.Amount != "76000" || rep.Exposure.Filename != "04-inv.pdf" {
		t.Errorf("summary %q exposure %+v", rep.Summary, rep.Exposure)
	}
	// The remark's source is the receiving report's page, copied by the program.
	q := rep.Claims[1].Sources[0]
	if q.Filename != "03-grn.pdf" || q.Page != 1 || !strings.Contains(q.Quote, "Counted at offloading") {
		t.Errorf("source = %+v", q)
	}
	if e.invs.saves < 4 {
		t.Errorf("progress was saved %d times; each step is saved as it happens", e.invs.saves)
	}
	// The agent changed nothing about the finding: no status change, no note.
	if d := e.disc.find(e.discID); d.Status != store.StatusNeedsReview {
		t.Errorf("an investigation must not change the status: %s", d.Status)
	}
	if len(e.disc.events[e.discID]) != 0 {
		t.Errorf("an investigation must not write notes: %+v", e.disc.events[e.discID])
	}
}

func TestWhatTheModelIsShownIsTheProjectsOwnRecords(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	started := startOK(t, e)
	e.wait(t, started)
	p := e.model.prompts[1] // turn two: after get_finding and get_purchase
	for _, want := range []string{"[program] The difference between the two figures", "value: 8 lengths", "comes to at the invoice's own unit price of 9500", "value: 76000",
		"Total received for 12mm rebar, 12m", "value: 92 lengths", "the receiving report GRN-B", "document id grn", "[document, 04-inv.pdf page 1]"} {
		if !strings.Contains(p, want) {
			t.Errorf("turn two lacks %q:\n%s", want, p)
		}
	}
	// Turn three has the page-level facts it asked for.
	p3 := e.model.prompts[2]
	for _, want := range []string{"remarks: Counted at offloading by the store keeper.", `searched all 4 pages of the project's 4 documents for "damaged": no page matches`} {
		if !strings.Contains(p3, want) {
			t.Errorf("turn three lacks %q:\n%s", want, p3)
		}
	}
}

func startOK(t *testing.T, e *invEnv) string {
	t.Helper()
	rec := call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var v investigationView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	return v.ID
}

func TestTheSharedDemoCannotBeInvestigatedByAVisitor(t *testing.T) {
	e := newInvEnv(t, true, theUsualRun(), true)
	rec := call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusForbidden || len(e.invs.rows) != 0 || len(e.model.prompts) != 0 {
		t.Errorf("%d rows %d model calls %d", rec.Code, len(e.invs.rows), len(e.model.prompts))
	}
	// A visitor can still read what is stored.
	if rec := call(e.router, "GET", e.url(""), ""); rec.Code != 200 {
		t.Errorf("%d", rec.Code)
	}
}

func TestWithoutAModelTheServerCannotStartButCanShow(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	if rec := call(e.router, "POST", e.url(""), ""); rec.Code != http.StatusNotImplemented {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	rec := call(e.router, "GET", e.url(""), "")
	var l investigationList
	_ = json.Unmarshal(rec.Body.Bytes(), &l)
	if rec.Code != 200 || l.CanStart || l.Investigations == nil || len(l.Investigations) != 0 {
		t.Errorf("%d %+v %s", rec.Code, l, rec.Body)
	}
}

func TestBusyAndCapAreSaidInPlainWords(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	e.invs.busyErr = store.ErrInvestigationBusy
	rec := call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Another investigation is running") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	e.invs.busyErr, e.invs.capErr = nil, store.ErrInvestigationCap
	rec = call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "24 hours") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if len(e.model.prompts) != 0 {
		t.Error("a refused start must not call the model")
	}
	e.invs.capErr, e.invs.failStart = nil, errors.New("database exploded: password=hunter2")
	rec = call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "hunter2") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestOnlyOneInvestigationRunsAtATime(t *testing.T) {
	m := theUsualRun()
	m.delay = 150 * time.Millisecond
	e := newInvEnv(t, false, m, true)
	id := startOK(t, e)
	if rec := call(e.router, "POST", e.url(""), ""); rec.Code != http.StatusConflict {
		t.Errorf("a second start while one runs: %d", rec.Code)
	}
	e.wait(t, id)
	if rec := call(e.router, "POST", e.url(""), ""); rec.Code == http.StatusConflict {
		t.Errorf("after it finished another may start: %d", rec.Code)
	}
}

func TestInvestigationRoutesForUnknownThings(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	for _, c := range []struct{ method, path string }{
		{"POST", base() + "/discrepancies/nope/investigations"},
		{"GET", base() + "/discrepancies/nope/investigations"},
		{"GET", base() + "/investigations/nope"},
	} {
		if rec := call(e.router, c.method, c.path, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d", c.method, c.path, rec.Code)
		}
	}
	if len(e.model.prompts) != 0 || len(e.invs.rows) != 0 {
		t.Error("nothing may start for an unknown finding")
	}
}

func TestAFindingTheDataNoLongerProducesCannotBeInvestigated(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	// The documents are corrected so the finding disappears: the received quantity now equals the invoiced.
	q := "100.0000"
	g := e.docs.ext["grn"]
	g.Items[0].Quantity = &q
	e.docs.ext["grn"] = g
	rec := call(e.router, "POST", e.url(""), "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no longer in the project") || len(e.invs.rows) != 0 {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestAStoredInvestigationGoesOutOfDateWhenTheConfirmedDataChanges(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	id := startOK(t, e)
	e.wait(t, id)

	fresh := func() investigationView {
		rec := call(e.router, "GET", base()+"/investigations/"+id, "")
		var v investigationView
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return v
	}
	if fresh().OutOfDate {
		t.Fatal("unchanged data: not out of date")
	}
	// A person deciding about the finding is not new data.
	call(e.router, "PUT", base()+"/discrepancies/"+e.discID+"/status", `{"status":"under_investigation","note":"asked the store keeper"}`)
	call(e.router, "POST", base()+"/discrepancies/"+e.discID+"/notes", `{"note":"waiting"}`)
	if fresh().OutOfDate {
		t.Error("a status change or a note made the investigation look out of date")
	}
	// A correction to a confirmed document is.
	g := e.docs.ext["grn"]
	g.Fields[0].Value = "GRN-B-REVISED"
	e.docs.ext["grn"] = g
	if !fresh().OutOfDate {
		t.Error("a changed document must make the investigation out of date")
	}
	// The list says the same.
	rec := call(e.router, "GET", e.url(""), "")
	var l investigationList
	_ = json.Unmarshal(rec.Body.Bytes(), &l)
	if len(l.Investigations) != 1 || !l.Investigations[0].OutOfDate || !l.CanStart {
		t.Errorf("%+v", l)
	}
}

func TestARunningInvestigationShowsItsStepsAsTheyHappen(t *testing.T) {
	m := theUsualRun()
	m.delay = 120 * time.Millisecond
	e := newInvEnv(t, false, m, true)
	id := startOK(t, e)
	seen := map[int]bool{}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rec := call(e.router, "GET", base()+"/investigations/"+id, "")
		var v investigationView
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		var steps []agent.Step
		_ = json.Unmarshal(v.Steps, &steps)
		seen[len(steps)] = true
		if v.Status == store.InvRunning && len(steps) == 4 && v.CallsUsed != 2 {
			t.Errorf("four steps are two model calls, and the running count says %d", v.CallsUsed)
		}
		if v.Status == store.InvRunning && len(steps) == 2 && v.CallsUsed != 1 {
			t.Errorf("two steps are one model call, and the running count says %d", v.CallsUsed)
		}
		if v.Status == store.InvRunning && v.OutOfDate {
			t.Error("a running investigation is never out of date")
		}
		if v.Status != store.InvRunning {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !seen[2] || !seen[4] || (!seen[1] && !seen[0]) {
		t.Errorf("progress was not visible step by step: saw %v", seen)
	}
}

func TestAModelThatPanicsLeavesAFailedInvestigationNotAStuckOne(t *testing.T) {
	m := theUsualRun()
	m.panicOn = 2
	e := newInvEnv(t, false, m, true)
	id := startOK(t, e)
	v := e.wait(t, id)
	if v.Status != store.InvFailed || v.Reason == "" || strings.Contains(v.Reason, "blew up") {
		t.Errorf("%+v", v)
	}
	if v.CallsUsed != 6 {
		t.Errorf("after a panic the whole budget counts against the daily cap, got %d", v.CallsUsed)
	}
	var steps []agent.Step
	_ = json.Unmarshal(v.Steps, &steps)
	if len(steps) != 2 {
		t.Errorf("what was done before the failure is kept: %d steps", len(steps))
	}
	if rec := call(e.router, "POST", e.url(""), ""); rec.Code != http.StatusAccepted {
		t.Errorf("the next investigation can start: %d", rec.Code)
	}
}

func TestInvestigationsAreListedForTheirOwnFinding(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	id := startOK(t, e)
	e.wait(t, id)
	rec := call(e.router, "GET", e.url(""), "")
	var l investigationList
	_ = json.Unmarshal(rec.Body.Bytes(), &l)
	if len(l.Investigations) != 1 || l.Investigations[0].ID != id || !l.CanStart {
		t.Errorf("%+v", l)
	}
	// Another project's id with this investigation's id finds nothing.
	if rec := call(e.router, "GET", "/api/projects/"+"another"+"/investigations/"+id, ""); rec.Code != http.StatusNotFound {
		t.Errorf("%d", rec.Code)
	}
}

// ---- the source: what the agent can read ----

func sourceFor(t *testing.T, e *invEnv) *investigationSource {
	t.Helper()
	h := &handlers{deps: Deps{Documents: e.docs, Matches: &fakeMatchStore{}, Discrepancies: e.disc, Investigations: e.invs, Now: func() time.Time { return testToday }}}
	s, err := h.newInvestigationSource(context.Background(), invProject, e.discID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTheSourceGivesOnlyTheProjectsOwnDocuments(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	other := store.Document{ID: "foreign", ProjectID: "another-project", OriginalFilename: "secret.pdf", Status: "verified"}
	e.docs.docs["foreign"] = other
	e.docs.pagesBy["foreign"] = []string{"SECRET page of another project"}
	s := sourceFor(t, e)
	ctx := context.Background()

	if _, err := s.Document(ctx, "foreign"); !errors.Is(err, agent.ErrOutOfScope) {
		t.Errorf("document: %v", err)
	}
	if _, err := s.Page(ctx, "foreign", 1); !errors.Is(err, agent.ErrOutOfScope) {
		t.Errorf("page: %v", err)
	}
	if _, err := s.Page(ctx, "grn", 7); !errors.Is(err, agent.ErrNoPage) {
		t.Errorf("a missing page: %v", err)
	}
	pages, err := s.Pages(ctx)
	if err != nil || len(pages) != 4 {
		t.Fatalf("pages %d %v", len(pages), err)
	}
	for _, p := range pages {
		if strings.Contains(p.Text, "SECRET") || p.DocumentID == "foreign" {
			t.Errorf("a search could see another project's page: %+v", p)
		}
	}
}

func TestTheSourceReportsTheFindingAndPurchaseFromTheReconciliation(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	s := sourceFor(t, e)
	ctx := context.Background()
	f, _ := s.Finding(ctx)
	if f.ID != e.discID || f.Kind != "quantity_mismatch" || f.Difference != "8" || f.Status != store.StatusNeedsReview || f.PurchaseLabel == "" {
		t.Errorf("finding = %+v", f)
	}
	if f.AtStake == nil || f.AtStake.Amount != "76000" || f.AtStake.UnitPrice != "9500" || f.AtStake.Filename != "04-inv.pdf" {
		t.Errorf("at stake = %+v", f.AtStake)
	}
	hasGRN := false
	for _, ev := range f.Evidence {
		hasGRN = hasGRN || (ev.DocumentID == "grn" && ev.DocType == "receiving_report" && ev.Value == "92")
	}
	if !hasGRN {
		t.Errorf("evidence = %+v", f.Evidence)
	}
	p, _ := s.Purchase(ctx)
	if !p.Complete || len(p.Documents) != 4 || len(p.Rows) != 1 || *p.Rows[0].Received != "92" || *p.Rows[0].Ordered != "100" || len(p.Held) != 0 {
		t.Errorf("purchase = %+v", p)
	}
}

func TestADocumentNotYetConfirmedShowsNoValuesToTheAgent(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	d := e.docs.docs["dn"]
	d.Status = "ready_for_review"
	e.docs.docs["dn"] = d
	s := sourceFor(t, e)
	info, err := s.Document(context.Background(), "dn")
	if err != nil || len(info.Fields) != 0 || len(info.Rows) != 0 || info.Status != "ready_for_review" {
		t.Errorf("%+v %v", info, err)
	}
	p, _ := s.Purchase(context.Background())
	if p.Complete || len(p.Held) == 0 || !strings.Contains(p.Held[0], "waiting for a person to confirm") {
		t.Errorf("purchase = %+v", p)
	}
}

func TestAPersonsCorrectionIsLabelledAsTheirs(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	g := e.docs.ext["grn"]
	orig := "91.0000"
	g.Items[0].Source = "user_corrected"
	g.Fields[len(g.Fields)-1].Source, g.Fields[len(g.Fields)-1].OriginalValue = "user_corrected", &orig
	e.docs.ext["grn"] = g
	info, _ := sourceFor(t, e).Document(context.Background(), "grn")
	if !info.Rows[0].ByPerson || info.Rows[0].Page != 1 {
		t.Errorf("row = %+v", info.Rows[0])
	}
	last := info.Fields[len(info.Fields)-1]
	if !last.ByPerson || last.OriginalValue != "91.0000" {
		t.Errorf("field = %+v", last)
	}
	for _, f := range info.Fields {
		if f.Name == "reference" && f.ByPerson {
			t.Error("a value nobody changed is not marked as a person's")
		}
	}
}

func TestTheAgentSeesPeoplesNotesAndEarlierReportsButNoSystemEvents(t *testing.T) {
	e := newInvEnv(t, false, theUsualRun(), true)
	call(e.router, "POST", base()+"/discrepancies/"+e.discID+"/notes", `{"note":"Rang the store keeper"}`)
	call(e.router, "PUT", base()+"/discrepancies/"+e.discID+"/status", `{"status":"under_investigation","note":"asked"}`)
	e.disc.events[e.discID] = append(e.disc.events[e.discID], store.DiscrepancyEvent{EventType: "detected", Note: "8 lengths differ"})
	id := startOK(t, e)
	e.wait(t, id)

	s := sourceFor(t, e)
	h, err := s.History(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Notes) != 2 || h.Notes[0].Kind != "note" || h.Notes[0].Text != "Rang the store keeper" || h.Notes[1].Kind != "status" || !strings.Contains(h.Notes[1].Text, "under investigation") {
		t.Errorf("notes = %+v", h.Notes)
	}
	if len(h.Earlier) != 1 || h.Earlier[0].ID != id || h.Earlier[0].Stale || !strings.Contains(h.Earlier[0].Summary, "difference of 8 lengths") {
		t.Errorf("earlier = %+v", h.Earlier)
	}
	// A run that is still going is not "earlier".
	e.invs.rows[0].Status = store.InvRunning
	if h, _ := sourceFor(t, e).History(context.Background()); len(h.Earlier) != 0 {
		t.Errorf("earlier = %+v", h.Earlier)
	}
}

func TestStartingAnInvestigationIsLimitedLikeReadingADocument(t *testing.T) {
	r, _ := http.NewRequest("POST", "/api/projects/p/discrepancies/d/investigations", nil)
	if !isExpensive(r) {
		t.Error("starting an investigation spends up to six model calls: it must be rate limited as expensive")
	}
	for _, c := range [][2]string{{"GET", "/api/projects/p/discrepancies/d/investigations"}, {"GET", "/api/projects/p/investigations/i"}, {"POST", "/api/projects/p/discrepancies/d/notes"}} {
		r, _ := http.NewRequest(c[0], c[1], nil)
		if isExpensive(r) {
			t.Errorf("%s %s is not expensive", c[0], c[1])
		}
	}
}

// A document that contradicts the purchase is held out of the figures; the agent is told which and why.
func TestADocumentHeldOutOfTheFiguresIsSaidToTheAgent(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	g := e.docs.ext["dn"]
	for i := range g.Fields {
		if g.Fields[i].Name == "supplier_name" {
			g.Fields[i].Value = "Northgate Cement Ltd"
		}
	}
	e.docs.ext["dn"] = g
	s := sourceFor(t, e)
	p, _ := s.Purchase(context.Background())
	held := strings.Join(p.Held, " | ")
	if p.Complete || !strings.Contains(held, "The delivery note DN-B is held out of the figures") || len(p.Documents) != 4 {
		t.Errorf("purchase = %+v", p)
	}
	if p.Rows[0].Dispatched != nil {
		t.Errorf("a held document's quantity must not be in the totals: %+v", p.Rows[0])
	}
}

// With two findings in a project, each investigation is about its own.
func TestEachFindingIsInvestigatedOnItsOwn(t *testing.T) {
	e := newInvEnv(t, false, nil, false)
	// The invoice now charges 9,600 where the order said 9,500: a second finding, on the same purchase.
	price := "9600.0000"
	inv := e.docs.ext["inv"]
	inv.Items[0].UnitPrice = &price
	e.docs.ext["inv"] = inv
	rec := call(e.router, "GET", base()+"/reconciliation", "")
	var v reconciliationView
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	byKind := map[string]string{}
	for _, f := range v.Purchases[0].Findings {
		byKind[f.Kind] = f.DiscrepancyID
	}
	if byKind["quantity_mismatch"] == "" || byKind["price_mismatch"] == "" {
		t.Fatalf("the fixture should have two findings: %v", byKind)
	}
	for kind, id := range byKind {
		e.discID = id
		f, err := sourceFor(t, e).Finding(context.Background())
		if err != nil || f.Kind != kind || f.ID != id {
			t.Errorf("%s: got %+v, %v", kind, f, err)
		}
	}
}
