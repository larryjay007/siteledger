package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"siteledger/internal/store"
)

// fakeDiscrepancies behaves like the real store as far as the handlers can tell: it keeps a
// status per fingerprint across syncs. The real store's SQL is tested in the store package.
type fakeDiscrepancies struct {
	byFP   map[string]*store.Discrepancy
	order  []string
	events map[string][]store.DiscrepancyEvent
	syncs  int
	err    error
}

func newFakeDiscrepancies() *fakeDiscrepancies {
	return &fakeDiscrepancies{byFP: map[string]*store.Discrepancy{}, events: map[string][]store.DiscrepancyEvent{}}
}

func (f *fakeDiscrepancies) all() []store.Discrepancy {
	var out []store.Discrepancy
	for _, fp := range f.order {
		out = append(out, *f.byFP[fp])
	}
	return out
}

func (f *fakeDiscrepancies) find(id string) *store.Discrepancy {
	for _, d := range f.byFP {
		if d.ID == id {
			return d
		}
	}
	return nil
}

func (f *fakeDiscrepancies) SyncDiscrepancies(_ context.Context, _ string, found []store.Finding) ([]store.Discrepancy, error) {
	f.syncs++
	if f.err != nil {
		return nil, f.err
	}
	seen := map[string]bool{}
	for _, x := range found {
		seen[x.Fingerprint] = true
		d, ok := f.byFP[x.Fingerprint]
		if !ok {
			d = &store.Discrepancy{ID: "disc-" + x.Fingerprint, Fingerprint: x.Fingerprint, Status: store.StatusNeedsReview, DetectedAt: time.Now()}
			f.byFP[x.Fingerprint] = d
			f.order = append(f.order, x.Fingerprint)
		}
		d.TransactionKey, d.TransactionLabel, d.Kind, d.Priority, d.Summary = x.TransactionKey, x.TransactionLabel, x.Kind, x.Priority, x.Summary
		d.Material, d.Unit, d.Expected, d.Actual, d.Difference, d.Evidence, d.Active = x.Material, x.Unit, x.Expected, x.Actual, x.Difference, x.Evidence, true
	}
	for fp, d := range f.byFP {
		if !seen[fp] {
			d.Active = false
		}
	}
	return f.all(), nil
}

func (f *fakeDiscrepancies) ListDiscrepancies(context.Context, string) ([]store.Discrepancy, error) {
	return f.all(), f.err
}

func (f *fakeDiscrepancies) GetDiscrepancy(_ context.Context, _, id string) (store.Discrepancy, []store.DiscrepancyEvent, error) {
	d := f.find(id)
	if d == nil {
		return store.Discrepancy{}, nil, store.ErrNotFound
	}
	return *d, f.events[id], nil
}

func (f *fakeDiscrepancies) SetDiscrepancyStatus(_ context.Context, _, id, status, note string) (store.Discrepancy, error) {
	if !store.ValidStatus(status) {
		return store.Discrepancy{}, store.ErrBadStatus
	}
	d := f.find(id)
	if d == nil {
		return store.Discrepancy{}, store.ErrNotFound
	}
	if d.Status == status {
		return store.Discrepancy{}, store.ErrNoChange
	}
	from := d.Status
	d.Status = status
	f.events[id] = append(f.events[id], store.DiscrepancyEvent{EventType: "status_changed", FromStatus: &from, ToStatus: &status, Note: strings.TrimSpace(note)})
	return *d, nil
}

func (f *fakeDiscrepancies) AddDiscrepancyNote(_ context.Context, _, id, note string) error {
	if f.find(id) == nil {
		return store.ErrNotFound
	}
	if strings.TrimSpace(note) == "" {
		return store.ErrEmptyNote
	}
	f.events[id] = append(f.events[id], store.DiscrepancyEvent{EventType: "note", Note: note})
	return nil
}

func (f *fakeDiscrepancies) ListRecentDiscrepancyEvents(context.Context, string, int) ([]store.RecentEvent, error) {
	return nil, f.err
}

// newDiscrepancyEnv serves scenario B with every document confirmed.
func newDiscrepancyEnv(t *testing.T) (http.Handler, *fakeDiscrepancies) {
	t.Helper()
	docs, ext := purchaseB("verified")
	fd := &fakeDocuments{docs: map[string]store.Document{}}
	for _, d := range docs {
		fd.docs[d.ID] = d
	}
	fk := newFakeDiscrepancies()
	return NewRouter(Deps{
		Projects:      &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
		Documents:     &extDocuments{fakeDocuments: fd, ext: ext},
		Files:         mustLocal(t, t.TempDir()),
		Matches:       &fakeMatchStore{},
		Discrepancies: fk,
	}), fk
}

func base() string { return "/api/projects/" + testProject }

func TestReconciliationRecordsFindingsAndShowsTheirStatus(t *testing.T) {
	h, fk := newDiscrepancyEnv(t)
	rec := call(h, "GET", base()+"/reconciliation", "")
	var v reconciliationView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 200 {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	f := v.Purchases[0].Findings[0]
	if f.DiscrepancyID == "" || f.Status != "needs_review" {
		t.Fatalf("finding = %+v", f)
	}
	if len(fk.all()) != 1 || *fk.all()[0].Difference != "8" {
		t.Fatalf("recorded = %+v", fk.all())
	}

	// A person decides; the next reconciliation shows their status, not a fresh needs_review.
	if rec := call(h, "PUT", base()+"/discrepancies/"+f.DiscrepancyID+"/status", `{"status":"explained","note":"Eight lengths were returned"}`); rec.Code != 200 {
		t.Fatalf("status change: %d %s", rec.Code, rec.Body)
	}
	call(h, "GET", base()+"/reconciliation", "")
	rec = call(h, "GET", base()+"/reconciliation", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &v)
	if got := v.Purchases[0].Findings[0].Status; got != "explained" {
		t.Errorf("status after re-running = %q, want explained", got)
	}
}

func TestChangingAStatus(t *testing.T) {
	h, _ := newDiscrepancyEnv(t)
	var v reconciliationView
	_ = json.Unmarshal(call(h, "GET", base()+"/reconciliation", "").Body.Bytes(), &v)
	id := v.Purchases[0].Findings[0].DiscrepancyID
	url := base() + "/discrepancies/" + id + "/status"

	rec := call(h, "PUT", url, `{"status":"under_investigation","note":"  asked the storekeeper "}`)
	var d discrepancyDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != 200 {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if d.Discrepancy.Status != "under_investigation" || len(d.Events) != 1 || d.Events[0].Note != "asked the storekeeper" ||
		*d.Events[0].FromStatus != "needs_review" || *d.Events[0].ToStatus != "under_investigation" {
		t.Errorf("detail = %+v", d)
	}

	for name, tc := range map[string]struct {
		path, body string
		want       int
	}{
		"same status":    {url, `{"status":"under_investigation"}`, http.StatusConflict},
		"unknown status": {url, `{"status":"fraud"}`, http.StatusBadRequest},
		"no status":      {url, `{}`, http.StatusBadRequest},
		"malformed body": {url, `{`, http.StatusBadRequest},
		"note too long":  {url, `{"status":"resolved","note":"` + strings.Repeat("x", 2001) + `"}`, http.StatusBadRequest},
		"unknown id":     {base() + "/discrepancies/nope/status", `{"status":"resolved"}`, http.StatusNotFound},
	} {
		if rec := call(h, "PUT", tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, tc.want, rec.Body)
		}
	}
	// None of the refusals changed anything.
	rec = call(h, "GET", base()+"/discrepancies/"+id, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &d)
	if d.Discrepancy.Status != "under_investigation" || len(d.Events) != 1 {
		t.Errorf("after refusals: %+v", d)
	}
}

func TestAddingANote(t *testing.T) {
	h, _ := newDiscrepancyEnv(t)
	var v reconciliationView
	_ = json.Unmarshal(call(h, "GET", base()+"/reconciliation", "").Body.Bytes(), &v)
	id := v.Purchases[0].Findings[0].DiscrepancyID
	url := base() + "/discrepancies/" + id + "/notes"

	rec := call(h, "POST", url, `{"note":"Driver confirms a short delivery."}`)
	var d discrepancyDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &d)
	if rec.Code != 200 || d.Discrepancy.Status != "needs_review" || len(d.Events) != 1 || d.Events[0].EventType != "note" {
		t.Errorf("%d %+v", rec.Code, d)
	}
	if rec := call(h, "POST", url, `{"note":"   "}`); rec.Code != http.StatusBadRequest {
		t.Errorf("empty note: %d", rec.Code)
	}
	if rec := call(h, "POST", base()+"/discrepancies/nope/notes", `{"note":"x"}`); rec.Code != http.StatusNotFound {
		t.Errorf("unknown id: %d", rec.Code)
	}
}

func TestListingDiscrepanciesHasEvidenceAndNoNulls(t *testing.T) {
	h, _ := newDiscrepancyEnv(t)
	rec := call(h, "GET", base()+"/discrepancies", "")
	var l discrepancyList
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil || rec.Code != 200 || len(l.Discrepancies) != 1 {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	d := l.Discrepancies[0]
	if d.PurchaseLabel == "" || d.Kind != "quantity_mismatch" || d.Priority != "high" || *d.Difference != "8" || !d.Active {
		t.Errorf("discrepancy = %+v", d)
	}
	// "Show me the evidence": the page and the text, stored with the finding.
	if len(d.Evidence) != 2 {
		t.Fatalf("evidence = %+v", d.Evidence)
	}
	for _, e := range d.Evidence {
		if e.Page != 1 || e.Excerpt == "" || e.DocumentID == "" {
			t.Errorf("evidence = %+v", e)
		}
	}
	// The saved record can be read again by id, with its history.
	one := call(h, "GET", base()+"/discrepancies/"+d.ID, "")
	if one.Code != 200 || !strings.Contains(one.Body.String(), `"events":[]`) {
		t.Errorf("detail: %d %s", one.Code, one.Body)
	}
}

func TestFindingsStillWorkWhenRecordingIsOff(t *testing.T) {
	docs, ext := purchaseB("verified")
	fd := &fakeDocuments{docs: map[string]store.Document{}}
	for _, d := range docs {
		fd.docs[d.ID] = d
	}
	h := NewRouter(Deps{
		Projects:  &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
		Documents: &extDocuments{fakeDocuments: &fakeDocuments{docs: fd.docs}, ext: ext},
		Files:     mustLocal(t, t.TempDir()),
		Matches:   &fakeMatchStore{},
	})
	rec := call(h, "GET", base()+"/reconciliation", "")
	var v reconciliationView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 200 || len(v.Purchases[0].Findings) != 1 {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if f := v.Purchases[0].Findings[0]; f.DiscrepancyID != "" || f.Status != "" {
		t.Errorf("a finding that was not recorded has an id: %+v", f)
	}
	if rec := call(h, "GET", base()+"/discrepancies", ""); rec.Code != http.StatusNotFound {
		t.Errorf("discrepancies route with recording off: %d", rec.Code)
	}
}

func TestDiscrepancyRoutesForAnUnknownProject(t *testing.T) {
	fk := newFakeDiscrepancies()
	h := NewRouter(Deps{
		Projects:      &fakeProjects{getErr: store.ErrNotFound},
		Documents:     &extDocuments{fakeDocuments: &fakeDocuments{}},
		Files:         mustLocal(t, t.TempDir()),
		Matches:       &fakeMatchStore{},
		Discrepancies: fk,
	})
	for _, c := range []struct{ method, path, body string }{
		{"GET", "/discrepancies", ""},
		{"GET", "/discrepancies/x", ""},
		{"PUT", "/discrepancies/x/status", `{"status":"resolved"}`},
		{"POST", "/discrepancies/x/notes", `{"note":"n"}`},
		{"GET", "/dashboard", ""},
	} {
		if rec := call(h, c.method, base()+c.path, c.body); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", c.method, c.path, rec.Code)
		}
	}
	if fk.syncs != 0 {
		t.Error("findings were recorded for a project that does not exist")
	}
}

func TestDashboardCounts(t *testing.T) {
	docs := []store.Document{
		{ID: "1", Status: "verified"}, {ID: "2", Status: "verified"}, {ID: "3", Status: "ready_for_review"},
		{ID: "4", Status: "failed"}, {ID: "5", Status: "processing"},
	}
	rec := reconciliationView{Purchases: []purchaseReconciliation{
		{Complete: true, Outstanding: []outstandingView{{}, {}}},
		{Complete: false},
	}}
	mk := func(status, priority string, active bool) store.Discrepancy {
		return store.Discrepancy{Status: status, Priority: priority, Active: active}
	}
	recorded := []store.Discrepancy{
		mk("needs_review", "high", true), mk("needs_review", "low", true), mk("under_investigation", "medium", true),
		mk("explained", "high", true), mk("resolved", "high", true), mk("unable_to_determine", "high", true),
		mk("needs_review", "high", false), // no longer found: counted apart, never as open
	}
	v := buildDashboard(docs, rec, recorded, nil)

	if v.Documents.Total != 5 || v.Documents.Confirmed != 2 || v.Documents.Waiting != 1 || v.Documents.Failed != 1 {
		t.Errorf("documents = %+v", v.Documents)
	}
	if v.Purchases.Total != 2 || v.Purchases.Complete != 1 || v.Outstanding != 2 {
		t.Errorf("purchases = %+v, outstanding = %d", v.Purchases, v.Outstanding)
	}
	d := v.Discrepancies
	if d.Open != 3 || d.ByStatus != (statusCounts{NeedsReview: 2, UnderInvestigation: 1, Explained: 1, Resolved: 1, UnableToDetermine: 1}) {
		t.Errorf("discrepancies = %+v", d)
	}
	if d.OpenByRank != (priorityCounts{High: 1, Medium: 1, Low: 1}) || d.NoLongerFound != 1 {
		t.Errorf("by priority = %+v, no longer found = %d", d.OpenByRank, d.NoLongerFound)
	}
	body, _ := json.Marshal(v)
	if strings.Contains(string(body), `"recent":null`) {
		t.Errorf("recent must be a list: %s", body)
	}
}

func TestDashboardHandler(t *testing.T) {
	h, _ := newDiscrepancyEnv(t)
	rec := call(h, "GET", base()+"/dashboard", "")
	var v dashboardView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 200 {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if v.Documents.Confirmed != 4 || v.Purchases.Total != 1 || v.Discrepancies.Open != 1 || v.Discrepancies.OpenByRank.High != 1 {
		t.Errorf("dashboard = %+v", v)
	}
}

// The dashboard's money figure adds up only the OPEN findings that carry an amount, exactly, and says how
// many open findings it leaves out. Decided findings and findings no longer produced never count.
func TestDashboardAddsUpOnlyTheOpenAmountsAndSaysWhatItLeavesOut(t *testing.T) {
	finding := func(fp, amount string) findingView {
		f := findingView{Fingerprint: fp}
		if amount != "" {
			f.AtStake = &atStakeView{Amount: amount}
		}
		return f
	}
	rec := reconciliationView{Purchases: []purchaseReconciliation{
		{Findings: []findingView{finding("a", "76000"), finding("b", "0.1"), finding("c", "999"), finding("d", ""), finding("e", "5000")}},
		{Findings: []findingView{finding("f", "0.2")}},
	}}
	mk := func(fp, status string, active bool) store.Discrepancy {
		return store.Discrepancy{Fingerprint: fp, Status: status, Priority: "high", Active: active}
	}
	recorded := []store.Discrepancy{
		mk("a", "needs_review", true),
		mk("b", "under_investigation", true),
		mk("f", "needs_review", true),
		mk("c", "resolved", true),      // decided: not open
		mk("d", "needs_review", true),  // open but no amount
		mk("e", "needs_review", false), // no longer found
	}
	oa := buildDashboard(nil, rec, recorded, nil).Discrepancies.OpenAmount
	// 76000 + 0.1 + 0.2, exactly: a float would give 76000.30000000000291.
	if oa.Total == nil || *oa.Total != "76000.3" || oa.Priced != 3 || oa.Unpriced != 1 {
		t.Errorf("open amount = %+v (total %v), want 76000.3 over 3 findings with 1 left out", oa, oa.Total)
	}
	none := buildDashboard(nil, reconciliationView{}, []store.Discrepancy{mk("d", "needs_review", true)}, nil).Discrepancies.OpenAmount
	if none.Total != nil || none.Priced != 0 || none.Unpriced != 1 {
		t.Errorf("with nothing priced the total must be absent, not 0: %+v", none)
	}
}

// The page jumps to one open finding: the most important, and of equal importance the first in order.
func TestDashboardNamesTheFirstOpenFindingToLookAt(t *testing.T) {
	rec := reconciliationView{Purchases: []purchaseReconciliation{
		{Findings: []findingView{{Fingerprint: "low-1"}, {Fingerprint: "med-1"}}},
		{Findings: []findingView{{Fingerprint: "high-done"}, {Fingerprint: "high-1"}, {Fingerprint: "high-2"}, {Fingerprint: "high-gone"}}},
	}}
	mk := func(id, fp, priority, status string, active bool) store.Discrepancy {
		return store.Discrepancy{ID: id, Fingerprint: fp, Priority: priority, Status: status, Active: active}
	}
	recorded := []store.Discrepancy{
		mk("id-low", "low-1", "low", "needs_review", true),
		mk("id-med", "med-1", "medium", "needs_review", true),
		mk("id-done", "high-done", "high", "resolved", true),      // decided: not to look at
		mk("id-gone", "high-gone", "high", "needs_review", false), // no longer found
		mk("id-h2", "high-2", "high", "under_investigation", true),
		mk("id-h1", "high-1", "high", "needs_review", true),
	}
	if got := buildDashboard(nil, rec, recorded, nil).Discrepancies.FirstOpenID; got != "id-h1" {
		t.Errorf("first open = %q, want the first high one in order (id-h1)", got)
	}
	// With the high ones decided, the medium comes first.
	recorded[4].Status, recorded[5].Status = "resolved", "explained"
	if got := buildDashboard(nil, rec, recorded, nil).Discrepancies.FirstOpenID; got != "id-med" {
		t.Errorf("first open = %q, want id-med", got)
	}
	// Nothing open: empty, never a stale id.
	recorded[0].Status, recorded[1].Status = "resolved", "resolved"
	if got := buildDashboard(nil, rec, recorded, nil).Discrepancies.FirstOpenID; got != "" {
		t.Errorf("first open = %q, want none", got)
	}
}
