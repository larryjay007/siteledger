package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"siteledger/internal/store"
)

// row builds a stored material row with the page and text it was read from.
func row(desc, unit, qty string) store.LineItem {
	return store.LineItem{
		ID: "row-" + desc + qty, Description: desc, Unit: unit, Quantity: ptr(qty),
		SourcePage: ptr(1), SourceExcerpt: desc + "    " + qty + "   " + unit,
	}
}

// purchaseB is scenario B as stored: ordered 100, dispatched 100, received 92, invoiced 100.
// status is the status given to every document.
func purchaseB(status string) ([]store.Document, map[string]store.Extraction) {
	type r struct {
		d  store.Document
		ex store.Extraction
	}
	bar := "12mm rebar, 12m"
	var rows []r
	add := func(d store.Document, ex store.Extraction) { rows = append(rows, r{d, ex}) }
	common := map[string]string{"supplier_name": "Okafor Steel Ltd", "project": "Lekki Phase 2"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range common {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	add(mdoc("po", "01-po.pdf", "purchase_order", status, with(map[string]string{"reference": "PO-B", "document_date": "2026-12-03"}), row(bar, "lengths", "100.0000")))
	add(mdoc("dn", "02-dn.pdf", "delivery_note", status, with(map[string]string{"reference": "DN-B", "po_reference": "PO-B", "document_date": "2026-12-07"}), row(bar, "lengths", "100.0000")))
	add(mdoc("grn", "03-grn.pdf", "receiving_report", status, with(map[string]string{"reference": "GRN-B", "po_reference": "PO-B", "delivery_note_reference": "DN-B", "document_date": "2026-12-07"}), row(bar, "lengths", "92.0000")))
	add(mdoc("inv", "04-inv.pdf", "invoice", status, with(map[string]string{"reference": "INV-B", "po_reference": "PO-B", "document_date": "2026-12-08"}), row(bar, "lengths", "100.0000")))
	var docs []store.Document
	ext := map[string]store.Extraction{}
	for _, x := range rows {
		docs = append(docs, x.d)
		ext[x.d.ID] = x.ex
	}
	return docs, ext
}

func reconcileFixture(docs []store.Document, ext map[string]store.Extraction) reconciliationView {
	return buildReconciliation(buildMatches(docs, ext, nil), docs, ext)
}

func TestReconciliationReportsTheEightLengths(t *testing.T) {
	docs, ext := purchaseB("verified")
	v := reconcileFixture(docs, ext)
	if len(v.Purchases) != 1 {
		t.Fatalf("purchases = %+v", v.Purchases)
	}
	p := v.Purchases[0]
	if !p.Complete || len(p.Waiting) != 0 || len(p.Questions) != 0 {
		t.Errorf("complete=%v waiting=%v questions=%v", p.Complete, p.Waiting, p.Questions)
	}
	if len(p.Findings) != 1 {
		t.Fatalf("findings = %+v", p.Findings)
	}
	f := p.Findings[0]
	if f.Kind != "quantity_mismatch" || f.Priority != "high" || *f.Expected != "92" || *f.Actual != "100" || *f.Difference != "8" || f.Unit != "lengths" {
		t.Errorf("finding = %+v", f)
	}
	if !strings.Contains(f.Summary, "Needs review") {
		t.Errorf("summary = %q", f.Summary)
	}
	// Each figure is traceable to its document, page and text.
	docsInEvidence := map[string]bool{}
	for _, e := range f.Evidence {
		docsInEvidence[e.DocumentID] = true
		if e.Page != 1 || !strings.Contains(e.Excerpt, e.Value) || e.Field != "quantity" {
			t.Errorf("evidence = %+v", e)
		}
	}
	if !docsInEvidence["grn"] || !docsInEvidence["inv"] || len(f.Evidence) != 2 {
		t.Errorf("evidence documents = %v", docsInEvidence)
	}
	// The row shows all four totals as exact text, trailing zeros gone.
	r := p.Rows[0]
	if *r.Ordered != "100" || *r.Dispatched != "100" || *r.Received != "92" || *r.Invoiced != "100" {
		t.Errorf("row = %+v", r)
	}
}

func TestOnlyConfirmedDocumentsAreReconciledAndTheRestAreListed(t *testing.T) {
	docs, ext := purchaseB("verified")
	for i := range docs {
		if docs[i].ID == "inv" {
			docs[i].Status = "ready_for_review" // read, but not confirmed by a person
		}
	}
	p := reconcileFixture(docs, ext).Purchases[0]
	if p.Complete {
		t.Error("a purchase with an unconfirmed document must not claim to be complete")
	}
	if len(p.Waiting) != 1 || p.Waiting[0].DocumentID != "inv" {
		t.Errorf("waiting = %+v", p.Waiting)
	}
	if p.Rows[0].Invoiced != nil {
		t.Errorf("an unconfirmed invoice was counted: %+v", p.Rows[0])
	}
	for _, f := range p.Findings {
		for _, e := range f.Evidence {
			if e.DocumentID == "inv" {
				t.Errorf("an unconfirmed invoice was used as evidence: %+v", f)
			}
		}
	}
}

func TestQuantitiesTravelAsExactTextNotJSONNumbers(t *testing.T) {
	sand := "washed sand"
	docs := []store.Document{}
	ext := map[string]store.Extraction{}
	for _, x := range []struct {
		id, typ, ref, po string
		items            []store.LineItem
	}{
		{"po", "purchase_order", "PO-S", "", []store.LineItem{row(sand, "tonnes", "0.3000")}},
		{"g1", "receiving_report", "G-1", "PO-S", []store.LineItem{row(sand, "tonnes", "0.1000")}},
		{"g2", "receiving_report", "G-2", "PO-S", []store.LineItem{row(sand, "tonnes", "0.2000")}},
	} {
		f := map[string]string{"reference": x.ref}
		if x.po != "" {
			f["po_reference"] = x.po
		}
		d, e := mdoc(x.id, x.id+".pdf", x.typ, "verified", f, x.items...)
		docs = append(docs, d)
		ext[x.id] = e
	}
	v := reconcileFixture(docs, ext)
	body, _ := json.Marshal(v)
	if !strings.Contains(string(body), `"received":"0.3"`) {
		t.Errorf("0.1 + 0.2 should be exactly 0.3 and travel as text: %s", body)
	}
	if strings.Contains(string(body), `"received":0`) {
		t.Errorf("a quantity was sent as a JSON number: %s", body)
	}
	for _, f := range v.Purchases[0].Findings {
		if f.Kind == "quantity_mismatch" {
			t.Errorf("0.1 + 0.2 was treated as different from 0.3: %+v", f)
		}
	}
}

func TestAScheduledBalanceIsOutstandingWithItsDate(t *testing.T) {
	bar := "12mm rebar, 12m"
	var docs []store.Document
	ext := map[string]store.Extraction{}
	for _, x := range []struct {
		id, typ string
		fields  map[string]string
		qty     string
	}{
		{"po", "purchase_order", map[string]string{"reference": "PO-C"}, "100.0000"},
		{"dn", "delivery_note", map[string]string{"reference": "DN-C", "po_reference": "PO-C", "scheduled_delivery_date": "2026-12-18"}, "60.0000"},
		{"grn", "receiving_report", map[string]string{"reference": "G-C", "po_reference": "PO-C"}, "60.0000"},
	} {
		d, e := mdoc(x.id, x.id+".pdf", x.typ, "verified", x.fields, row(bar, "lengths", x.qty))
		docs = append(docs, d)
		ext[x.id] = e
	}

	p := reconcileFixture(docs, ext).Purchases[0]
	if len(p.Outstanding) != 1 || p.Outstanding[0].Quantity != "40" || p.Outstanding[0].Scheduled == nil || *p.Outstanding[0].Scheduled != "2026-12-18" {
		t.Fatalf("outstanding = %+v", p.Outstanding)
	}
	for _, f := range p.Findings {
		if f.Kind == "quantity_mismatch" {
			t.Errorf("a scheduled balance was reported as a mismatch: %+v", f)
		}
	}
}

func TestEmptyResultsAreListsNotNull(t *testing.T) {
	body, _ := json.Marshal(buildReconciliation(matchesView{Transactions: []transactionView{}}, nil, nil))
	if string(body) != `{"purchases":[]}` {
		t.Errorf("body = %s", body)
	}
	// A clean purchase has no findings, no outstanding items and no questions: all must be [].
	docs, ext := purchaseB("verified")
	ext["inv"] = store.Extraction{Fields: ext["inv"].Fields, Items: []store.LineItem{row("12mm rebar, 12m", "lengths", "92.0000")}}
	body, _ = json.Marshal(reconcileFixture(docs, ext))
	for _, field := range []string{`"waiting":null`, `"questions":null`, `"outstanding":null`, `"findings":null`, `"rows":null`, `"evidence":null`} {
		if strings.Contains(string(body), field) {
			t.Errorf("response contains %s: %s", field, body)
		}
	}
}

func TestGetReconciliationHandler(t *testing.T) {
	h, _ := newMatchEnv(t)
	rec := call(h, "GET", "/api/projects/"+testProject+"/reconciliation", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var v reconciliationView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	// The matches fixture has two purchases; only some of its documents are confirmed.
	if len(v.Purchases) != 2 {
		t.Errorf("purchases = %+v", v.Purchases)
	}
	for _, p := range v.Purchases {
		if p.Complete && len(p.Waiting) > 0 {
			t.Errorf("complete although documents are waiting: %+v", p)
		}
	}

	h2 := NewRouter(Deps{
		Projects:  &fakeProjects{getErr: store.ErrNotFound},
		Documents: &extDocuments{fakeDocuments: &fakeDocuments{}},
		Files:     mustLocal(t, t.TempDir()),
		Matches:   &fakeMatchStore{},
	})
	if rec := call(h2, "GET", "/api/projects/"+testProject+"/reconciliation", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown project: status = %d, want 404", rec.Code)
	}
}

// A delivery note for a different size of the same bar must travel the whole way, from the stored
// row to the answer, without being added to the order's row.
func TestADifferentSizeOfTheSameBarIsNotAddedToTheOrdersRow(t *testing.T) {
	sized := func(desc, size, qty string) store.LineItem {
		it := row(desc, "lengths", qty)
		it.Specification = size
		return it
	}
	common := map[string]string{"supplier_name": "Okafor Steel Ltd", "project": "Lekki Phase 2"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range common {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	poD, poE := mdoc("po", "01-po.pdf", "purchase_order", "verified", with(map[string]string{"reference": "PO-S"}), sized("Reinforcement bar", "12mm", "100.0000"))
	dnD, dnE := mdoc("dn", "02-dn.pdf", "delivery_note", "verified", with(map[string]string{"reference": "DN-S", "po_reference": "PO-S"}), sized("Reinforcement bar", "16mm", "100.0000"))
	grnD, grnE := mdoc("grn", "03-grn.pdf", "receiving_report", "verified", with(map[string]string{"reference": "GRN-S", "po_reference": "PO-S"}), sized("Reinforcement bar", "12mm", "100.0000"))
	docs := []store.Document{poD, dnD, grnD}
	ext := map[string]store.Extraction{poD.ID: poE, dnD.ID: dnE, grnD.ID: grnE}

	v := reconcileFixture(docs, ext)
	if len(v.Purchases) != 1 {
		t.Fatalf("purchases = %+v", v.Purchases)
	}
	p := v.Purchases[0]
	if len(p.Rows) != 2 {
		t.Fatalf("rows = %+v, want the 12mm and the 16mm bar as two rows", p.Rows)
	}
	for _, r := range p.Rows {
		switch {
		case strings.Contains(r.Material, "12mm"):
			if r.Dispatched != nil || r.Ordered == nil || *r.Ordered != "100" {
				t.Errorf("12mm row = %+v", r)
			}
		case strings.Contains(r.Material, "16mm"):
			if r.Ordered != nil || r.Dispatched == nil || *r.Dispatched != "100" {
				t.Errorf("16mm row = %+v", r)
			}
		default:
			t.Errorf("a row that does not say its size: %+v", r)
		}
	}
	if !strings.Contains(strings.Join(p.Questions, " "), "16mm") {
		t.Errorf("questions = %v, want one about the 16mm bar", p.Questions)
	}
}

// The printed line total must travel from the stored row to the finding: this is the whole path
// short of the database. Before it did, the total was read, checked once as a warning, and then lost.
func TestAPrintedLineTotalThatDisagreesBecomesAnEvidenceLinkedFinding(t *testing.T) {
	priced := func(id, qty, price, total string, verified bool) store.LineItem {
		it := row("12mm rebar, 12m", "lengths", qty)
		it.ID, it.LineNumber, it.Verified = id, 1, verified
		it.UnitPrice, it.Total = ptr(price), ptr(total)
		it.SourcePage = ptr(2)
		it.SourceExcerpt = "1   12mm rebar, 12m   " + qty + "  lengths   " + price + "   " + total
		return it
	}
	build := func(inv store.LineItem) reconciliationView {
		poD, poE := mdoc("po", "01-po.pdf", "purchase_order", "verified", map[string]string{"reference": "PO-A"}, priced("po-1", "100.0000", "9500.0000", "950000.0000", true))
		inD, inE := mdoc("inv", "04-invoice.pdf", "invoice", "verified", map[string]string{"reference": "INV-A", "po_reference": "PO-A"}, inv)
		return reconcileFixture([]store.Document{poD, inD}, map[string]store.Extraction{poD.ID: poE, inD.ID: inE})
	}

	v := build(priced("inv-1", "100.0000", "9500.0000", "960000.0000", true))
	var amount []findingView
	for _, f := range v.Purchases[0].Findings {
		if f.Kind == "amount_mismatch" {
			amount = append(amount, f)
		}
	}
	if len(amount) != 1 {
		t.Fatalf("findings = %+v, want exactly one amount_mismatch", v.Purchases[0].Findings)
	}
	f := amount[0]
	if *f.Expected != "950000" || *f.Actual != "960000" || *f.Difference != "10000" || !strings.Contains(f.Summary, "Needs review") {
		t.Errorf("finding = %+v", f)
	}
	fields := map[string]string{}
	for _, e := range f.Evidence {
		fields[e.Field] = e.Value
		if e.DocumentID != "inv" || e.LineItemID != "inv-1" || e.Page != 2 || !strings.Contains(e.Excerpt, "960000.0000") {
			t.Errorf("evidence does not point at the stored row: %+v", e)
		}
	}
	if len(f.Evidence) != 3 || fields["quantity"] != "100" || fields["unit price"] != "9500" || fields["line total"] != "960000" {
		t.Errorf("evidence = %+v", f.Evidence)
	}

	// It is recorded for the person to decide on, under its own kind.
	recs := findingsToRecord(v)
	var found bool
	for _, r := range recs {
		if r.Kind == "amount_mismatch" && r.Fingerprint == f.Fingerprint && strings.Contains(string(r.Evidence), "line total") {
			found = true
		}
	}
	if !found {
		t.Errorf("the finding was not handed to the store: %+v", recs)
	}

	// The same row, but not confirmed by a person, or with no printed total: nothing is invented.
	unconfirmed := priced("inv-1", "100.0000", "9500.0000", "960000.0000", false)
	noTotal := priced("inv-1", "100.0000", "9500.0000", "960000.0000", true)
	noTotal.Total = nil
	for name, it := range map[string]store.LineItem{"unconfirmed row": unconfirmed, "no printed total": noTotal} {
		for _, g := range build(it).Purchases[0].Findings {
			if g.Kind == "amount_mismatch" {
				t.Errorf("%s: a finding was made: %+v", name, g)
			}
		}
	}
}
