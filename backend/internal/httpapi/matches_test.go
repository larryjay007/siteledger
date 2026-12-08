package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"siteledger/internal/store"
)

// ---- fixtures ----

func ptr[T any](v T) *T { return &v }

// mdoc builds a stored document and its extraction. fields is a flat list of name, value
// pairs; dates are given as "2026-12-04" and stored normalised.
func mdoc(id, filename, typ, status string, fields map[string]string, items ...store.LineItem) (store.Document, store.Extraction) {
	d := store.Document{ID: id, ProjectID: testProject, OriginalFilename: filename, Status: status, UploadedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)}
	if typ != "" {
		d.DocType = ptr(typ)
	}
	ex := store.Extraction{Items: items}
	for name, v := range fields {
		f := store.Field{Name: name, Value: v, Source: "ai"}
		if name == "document_date" || name == "scheduled_delivery_date" {
			f.Normalized = v
		}
		ex.Fields = append(ex.Fields, f)
	}
	return d, ex
}

func rebar(qty string) store.LineItem {
	return store.LineItem{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: ptr(qty)}
}

// scenarioD: an order and its delivery note, an invoice with NO references, and a second,
// unrelated purchase that already has its invoice.
func scenarioD() ([]store.Document, map[string]store.Extraction) {
	type row struct {
		d  store.Document
		ex store.Extraction
	}
	rows := []row{}
	add := func(d store.Document, ex store.Extraction) { rows = append(rows, row{d, ex}) }

	add(mdoc("po-d", "01-purchase-order.pdf", "purchase_order", "verified",
		map[string]string{"reference": "PO-D", "supplier_name": "Okafor Steel Limited", "project": "Lekki Phase 2", "document_date": "2026-12-01"}, rebar("100.0000")))
	add(mdoc("dn-d", "02-delivery-note.pdf", "delivery_note", "ready_for_review",
		map[string]string{"reference": "DN-D", "po_reference": "PO-D", "supplier_name": "Okafor Steel Limited", "project": "Lekki Phase 2", "document_date": "2026-12-03"}, rebar("100.0000")))
	add(mdoc("inv-d", "04-invoice.pdf", "invoice", "ready_for_review",
		map[string]string{"reference": "INV-D", "supplier_name": "Okafor Steel", "project": "Lekki Phase 2", "document_date": "2026-12-04"}, rebar("100.0000")))
	add(mdoc("po-a", "11-purchase-order.pdf", "purchase_order", "ready_for_review",
		map[string]string{"reference": "PO-A", "supplier_name": "Okafor Steel Limited", "project": "Lekki Phase 2", "document_date": "2026-12-02"}, rebar("100.0000")))
	add(mdoc("inv-a", "14-invoice.pdf", "invoice", "ready_for_review",
		map[string]string{"reference": "INV-A", "po_reference": "PO-A", "supplier_name": "OKAFOR STEEL LIMITED", "project": "Lekki Phase 2", "document_date": "2026-12-05"}, rebar("100.0000")))
	// Not matched yet, each for its own plain reason.
	add(mdoc("busy", "20-reading.pdf", "", "processing", nil))
	add(mdoc("untyped", "21-untyped.pdf", "unknown", "ready_for_review", nil))
	add(mdoc("broken", "22-broken.pdf", "", "failed", nil))

	var docs []store.Document
	ext := map[string]store.Extraction{}
	for _, r := range rows {
		docs = append(docs, r.d)
		ext[r.d.ID] = r.ex
	}
	return docs, ext
}

func idsOf(t transactionView) []string {
	var ids []string
	for _, d := range t.Documents {
		ids = append(ids, d.DocumentID)
	}
	return ids
}

func txByLabel(v matchesView, label string) *transactionView {
	for i := range v.Transactions {
		if v.Transactions[i].Label == label {
			return &v.Transactions[i]
		}
	}
	return nil
}

// ---- buildMatches ----

func TestBuildMatchesGroupsSuggestsAndExplainsWhatIsNotReady(t *testing.T) {
	docs, ext := scenarioD()
	v := buildMatches(docs, ext, nil)

	d := txByLabel(v, "PO-D")
	if d == nil || strings.Join(idsOf(*d), ",") != "po-d,dn-d" {
		t.Fatalf("purchase D = %+v; want the order then its delivery note", d)
	}
	a := txByLabel(v, "PO-A")
	if a == nil || strings.Join(idsOf(*a), ",") != "po-a,inv-a" {
		t.Fatalf("purchase A = %+v", a)
	}
	if d.Documents[0].Basis != "reference" || d.Documents[0].Strength != "strong" || !d.Documents[0].Verified {
		t.Errorf("the verified order: %+v", d.Documents[0])
	}
	if d.Documents[1].Verified {
		t.Error("an unconfirmed delivery note was shown as verified")
	}

	// The invoice that quotes nothing waits for a person, with the right purchase first.
	if len(v.NeedsDecision) != 1 || v.NeedsDecision[0].DocumentID != "inv-d" {
		t.Fatalf("needsDecision = %+v", v.NeedsDecision)
	}
	c := v.NeedsDecision[0].Candidates
	if c[0].TransactionKey != d.Key || c[0].Strength != "possible" || c[0].TransactionLabel != "PO-D" {
		t.Errorf("best candidate = %+v", c[0])
	}
	if v.NeedsDecision[0].Reference != "INV-D" || v.NeedsDecision[0].Type != "invoice" {
		t.Errorf("the suggestion should identify the document: %+v", v.NeedsDecision[0].matchDoc)
	}

	// Documents that cannot be matched yet say why, in words a person can act on.
	reasons := map[string]string{}
	for _, n := range v.NotReady {
		reasons[n.DocumentID] = n.Reason
	}
	if len(reasons) != 3 || !strings.Contains(reasons["busy"], "Still being read") ||
		!strings.Contains(reasons["untyped"], "kind of document") || !strings.Contains(reasons["broken"], "could not be read") {
		t.Errorf("notReady = %v", reasons)
	}
	if len(v.Unmatched) != 0 {
		t.Errorf("unmatched = %+v", v.Unmatched)
	}
}

func TestAConfirmedSuggestionJoinsThePurchaseAndKeepsItsReasons(t *testing.T) {
	docs, ext := scenarioD()
	key := txByLabel(buildMatches(docs, ext, nil), "PO-D").Key

	v := buildMatches(docs, ext, []store.MatchDecision{{DocumentID: "inv-d", TransactionKey: key, Decision: "confirmed"}})
	d := txByLabel(v, "PO-D")
	if got := strings.Join(idsOf(*d), ","); got != "po-d,dn-d,inv-d" {
		t.Fatalf("purchase D = %s", got)
	}
	inv := d.Documents[2]
	if inv.Basis != "confirmed" || inv.Strength != "confirmed" {
		t.Errorf("link = %+v", inv)
	}
	if len(inv.Reasons) < 2 || !strings.HasPrefix(inv.Reasons[0], "You confirmed") ||
		!strings.Contains(strings.Join(inv.Reasons, " "), "no invoice yet") {
		t.Errorf("a confirmed link should say so and still show why it was suggested: %v", inv.Reasons)
	}
	if len(v.NeedsDecision) != 0 {
		t.Errorf("needsDecision = %+v after confirming", v.NeedsDecision)
	}
}

func TestARejectedSuggestionIsNotOfferedAgain(t *testing.T) {
	docs, ext := scenarioD()
	key := txByLabel(buildMatches(docs, ext, nil), "PO-D").Key

	v := buildMatches(docs, ext, []store.MatchDecision{{DocumentID: "inv-d", TransactionKey: key, Decision: "rejected"}})
	for _, s := range v.NeedsDecision {
		for _, c := range s.Candidates {
			if s.DocumentID == "inv-d" && c.TransactionKey == key {
				t.Errorf("a rejected purchase was suggested again: %+v", c)
			}
		}
	}
	// It is not forced into the purchase either.
	if got := strings.Join(idsOf(*txByLabel(v, "PO-D")), ","); got != "po-d,dn-d" {
		t.Errorf("purchase D = %s", got)
	}
}

func TestADecisionAboutAPurchaseThatNoLongerExistsIsIgnored(t *testing.T) {
	docs, ext := scenarioD()
	v := buildMatches(docs, ext, []store.MatchDecision{{DocumentID: "inv-d", TransactionKey: "po:GONE", Decision: "confirmed"}})
	if len(v.NeedsDecision) != 1 || v.NeedsDecision[0].DocumentID != "inv-d" {
		t.Errorf("a stale confirmation should leave the document waiting: %+v", v)
	}
}

func TestCorrectingAReferenceRegroupsWithoutAnyStoredGroup(t *testing.T) {
	docs, ext := scenarioD()
	// The delivery note was misread as PO-X; a person corrects it to PO-D.
	ex := ext["dn-d"]
	for i := range ex.Fields {
		if ex.Fields[i].Name == "po_reference" {
			ex.Fields[i].Value = "PO-X"
		}
	}
	ext["dn-d"] = ex
	before := buildMatches(docs, ext, nil)
	if txByLabel(before, "PO-X") == nil || len(idsOf(*txByLabel(before, "PO-D"))) != 1 {
		t.Fatalf("before the correction: %+v", before.Transactions)
	}
	for i := range ex.Fields {
		if ex.Fields[i].Name == "po_reference" {
			ex.Fields[i].Value = "PO-D"
		}
	}
	ext["dn-d"] = ex
	after := buildMatches(docs, ext, nil)
	if got := strings.Join(idsOf(*txByLabel(after, "PO-D")), ","); got != "po-d,dn-d" || txByLabel(after, "PO-X") != nil {
		t.Errorf("after the correction: %+v", after.Transactions)
	}
}

func TestMissingValuesStayMissingAndNeverCrash(t *testing.T) {
	// No supplier, no date, no quantity, an unparseable quantity: nothing is invented.
	d, ex := mdoc("x", "x.pdf", "invoice", "ready_for_review", map[string]string{"reference": "INV-1"},
		store.LineItem{Description: "bolts"}, store.LineItem{Description: "nuts", Quantity: ptr("not a number")})
	m := toMatchDoc(d, ex)
	if m.Supplier != "" || !m.Date.IsZero() || m.Items[0].Quantity != nil || m.Items[1].Quantity != nil {
		t.Errorf("toMatchDoc invented something: %+v", m)
	}
	if v := buildMatches([]store.Document{d}, map[string]store.Extraction{"x": ex}, nil); len(v.Unmatched) != 1 {
		t.Errorf("a lone invoice with nothing to go on should be unmatched: %+v", v)
	}
}

// ---- handlers ----

type fakeMatchStore struct {
	decisions []store.MatchDecision
	saved     []store.MatchDecision
	deleted   []string
	err       error
}

func (f *fakeMatchStore) ListMatchDecisions(context.Context, string) ([]store.MatchDecision, error) {
	return append([]store.MatchDecision{}, f.decisions...), f.err
}

func (f *fakeMatchStore) SaveMatchDecision(_ context.Context, _, docID, key, decision string) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, store.MatchDecision{DocumentID: docID, TransactionKey: key, Decision: decision})
	f.decisions = append(f.decisions, store.MatchDecision{DocumentID: docID, TransactionKey: key, Decision: decision})
	return nil
}

func (f *fakeMatchStore) DeleteMatchDecision(_ context.Context, _, docID, key string) error {
	if f.err != nil {
		return f.err
	}
	f.deleted = append(f.deleted, docID+"|"+key)
	return nil
}

// extDocuments gives the documents fake per-document extractions.
type extDocuments struct {
	*fakeDocuments
	ext map[string]store.Extraction
}

func (e *extDocuments) GetExtraction(_ context.Context, _, id string) (store.Extraction, error) {
	return e.ext[id], nil
}

func newMatchEnv(t *testing.T) (http.Handler, *fakeMatchStore) {
	t.Helper()
	docs, ext := scenarioD()
	fd := &fakeDocuments{docs: map[string]store.Document{}}
	for _, d := range docs {
		fd.docs[d.ID] = d
	}
	ms := &fakeMatchStore{}
	return NewRouter(Deps{
		Projects:  &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
		Documents: &extDocuments{fakeDocuments: fd, ext: ext},
		Files:     mustLocal(t, t.TempDir()),
		Matches:   ms,
	}), ms
}

func call(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGetMatchesReturnsThePicture(t *testing.T) {
	h, _ := newMatchEnv(t)
	rec := call(h, "GET", "/api/projects/"+testProject+"/matches", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var v matchesView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Transactions) != 2 || len(v.NeedsDecision) != 1 || len(v.NotReady) != 3 {
		t.Errorf("view = %+v", v)
	}
	// The JSON uses empty lists, not null, so the page never has to guard against null.
	if strings.Contains(rec.Body.String(), ":null") {
		t.Errorf("the response contains null: %s", rec.Body)
	}
}

func TestGetMatchesForAnUnknownProjectIsNotFound(t *testing.T) {
	h2 := NewRouter(Deps{
		Projects:  &fakeProjects{getErr: store.ErrNotFound},
		Documents: &extDocuments{fakeDocuments: &fakeDocuments{}},
		Files:     mustLocal(t, t.TempDir()),
		Matches:   &fakeMatchStore{},
	})
	if rec := call(h2, "GET", "/api/projects/"+testProject+"/matches", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestDecidingAMatch(t *testing.T) {
	h, ms := newMatchEnv(t)
	var v matchesView
	json.Unmarshal(call(h, "GET", "/api/projects/"+testProject+"/matches", "").Body.Bytes(), &v)
	key := txByLabel(v, "PO-D").Key
	url := "/api/projects/" + testProject + "/matches/decisions"

	body := `{"documentId":"inv-d","transactionKey":"` + key + `","decision":"confirmed"}`
	rec := call(h, "PUT", url, body)
	if rec.Code != http.StatusOK || len(ms.saved) != 1 || ms.saved[0].Decision != "confirmed" {
		t.Fatalf("confirm: status %d, saved %+v, body %s", rec.Code, ms.saved, rec.Body)
	}
	// The answer is the new picture, with the invoice now inside the purchase.
	var after matchesView
	json.Unmarshal(rec.Body.Bytes(), &after)
	if len(after.NeedsDecision) != 0 || len(idsOf(*txByLabel(after, "PO-D"))) != 3 {
		t.Errorf("the response should show the invoice inside the purchase: %+v", after)
	}

	bad := map[string]struct {
		body string
		code int
	}{
		"unknown decision":           {`{"documentId":"inv-d","transactionKey":"` + key + `","decision":"maybe"}`, 400},
		"missing document":           {`{"transactionKey":"` + key + `","decision":"confirmed"}`, 400},
		"missing purchase":           {`{"documentId":"inv-d","decision":"confirmed"}`, 400},
		"a purchase that is not one": {`{"documentId":"inv-d","transactionKey":"po:NOPE","decision":"confirmed"}`, 409},
		"unknown field":              {`{"documentId":"inv-d","transactionKey":"` + key + `","decision":"confirmed","extra":1}`, 400},
		"not json":                   {`nope`, 400},
	}
	before := len(ms.saved)
	for name, c := range bad {
		if rec := call(h, "PUT", url, c.body); rec.Code != c.code {
			t.Errorf("%s: status = %d, want %d (%s)", name, rec.Code, c.code, rec.Body)
		}
	}
	if len(ms.saved) != before {
		t.Errorf("a refused request still saved something: %+v", ms.saved[before:])
	}

	// A store that says "not found" becomes a 404, any other failure a plain 500.
	ms.err = store.ErrNotFound
	if rec := call(h, "DELETE", url+"?documentId=inv-d&transactionKey="+key, ""); rec.Code != http.StatusNotFound {
		t.Errorf("delete of a missing decision: %d", rec.Code)
	}
}

func TestUndoingADecision(t *testing.T) {
	h, ms := newMatchEnv(t)
	rec := call(h, "DELETE", "/api/projects/"+testProject+"/matches/decisions?documentId=inv-d&transactionKey=po:POD", "")
	if rec.Code != http.StatusOK || len(ms.deleted) != 1 || ms.deleted[0] != "inv-d|po:POD" {
		t.Errorf("status %d, deleted %v", rec.Code, ms.deleted)
	}
}

func TestMatchRoutesAreOffWithoutAStore(t *testing.T) {
	r := NewRouter(Deps{
		Projects:  &fakeProjects{getValue: store.Project{ID: testProject}},
		Documents: &fakeDocuments{},
		Files:     mustLocal(t, t.TempDir()),
	})
	if rec := call(r, "GET", "/api/projects/"+testProject+"/matches", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404 when matching is not configured", rec.Code)
	}
}
