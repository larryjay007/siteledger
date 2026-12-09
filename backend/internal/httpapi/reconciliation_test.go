package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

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
	return buildReconciliation(buildMatches(docs, ext, nil), docs, ext, testToday)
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
	body, _ := json.Marshal(buildReconciliation(matchesView{Transactions: []transactionView{}}, nil, nil, testToday))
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

// ---- a document that contradicts its purchase is held out, not counted ----

// clashFixture is a purchase of 100 lengths whose invoice quotes the purchase order but is from a
// different supplier than the order, so the matcher marks it conflicting. All names are made up.
// invoiceSupplier and invoiceStatus are what the test varies; invoiceRef "" makes the invoice quote nothing.
func clashFixture(invoiceSupplier, invoiceStatus string, invoicePORef string) ([]store.Document, map[string]store.Extraction) {
	priced := func(qty, price string) store.LineItem {
		it := row("12mm rebar, 12m", "lengths", qty)
		it.UnitPrice = ptr(price)
		return it
	}
	fields := func(supplier string, extra map[string]string) map[string]string {
		m := map[string]string{"supplier_name": supplier, "project": "Lekki Phase 2"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	poD, poE := mdoc("po", "01-po.pdf", "purchase_order", "verified", fields("Okafor Steel Ltd", map[string]string{"reference": "PO-S"}), priced("100.0000", "9500.0000"))
	dnD, dnE := mdoc("dn", "02-dn.pdf", "delivery_note", "verified", fields("Okafor Steel Ltd", map[string]string{"reference": "DN-S", "po_reference": "PO-S"}), row("12mm rebar, 12m", "lengths", "100.0000"))
	grnD, grnE := mdoc("grn", "03-grn.pdf", "receiving_report", "verified", fields("Okafor Steel Ltd", map[string]string{"reference": "GRN-S", "po_reference": "PO-S", "delivery_note_reference": "DN-S"}), row("12mm rebar, 12m", "lengths", "100.0000"))
	extra := map[string]string{"reference": "INV-S"}
	if invoicePORef != "" {
		extra["po_reference"] = invoicePORef
	}
	// 150 lengths at 12000: if it were counted it would be a quantity finding and a price finding.
	inD, inE := mdoc("inv", "04-invoice.pdf", "invoice", invoiceStatus, fields(invoiceSupplier, extra), priced("150.0000", "12000.0000"))
	docs := []store.Document{poD, dnD, grnD, inD}
	return docs, map[string]store.Extraction{poD.ID: poE, dnD.ID: dnE, grnD.ID: grnE, inD.ID: inE}
}

func TestAVerifiedInvoiceFromAnotherSupplierIsHeldOutAndSaidSo(t *testing.T) {
	docs, ext := clashFixture("Northgate Cement Ltd", "verified", "PO-S")

	// The matcher still finds the contradiction and still lists the document in the purchase.
	m := buildMatches(docs, ext, nil)
	var link *linkView
	for i := range m.Transactions[0].Documents {
		if m.Transactions[0].Documents[i].DocumentID == "inv" {
			link = &m.Transactions[0].Documents[i]
		}
	}
	if link == nil || link.Strength != "conflicting" || len(link.Conflicts) == 0 {
		t.Fatalf("the matcher's view of the invoice = %+v", link)
	}

	p := reconcileFixture(docs, ext).Purchases[0]
	if len(p.Rows) != 1 || p.Rows[0].Invoiced != nil {
		t.Fatalf("the invoice's 150 reached the totals: %+v", p.Rows)
	}
	if *p.Rows[0].Ordered != "100" || *p.Rows[0].Dispatched != "100" || *p.Rows[0].Received != "100" {
		t.Errorf("the other documents' figures changed: %+v", p.Rows[0])
	}
	for _, f := range p.Findings {
		if f.Kind == "quantity_mismatch" || f.Kind == "price_mismatch" || f.Kind == "amount_mismatch" {
			t.Errorf("the held invoice produced a finding: %+v", f)
		}
		if f.Kind == "missing_document" && strings.Contains(f.Summary, "no invoice") {
			t.Errorf("an invoice that exists was called missing: %+v", f)
		}
	}
	// It is visible, with the reason, in the "questions" block the page already shows; it is not "waiting".
	q := strings.Join(p.Questions, " ")
	for _, want := range []string{"04-invoice.pdf", "is not counted", "Northgate Cement Ltd", "Okafor Steel Ltd"} {
		if !strings.Contains(q, want) {
			t.Errorf("the explanation lacks %q: %v", want, p.Questions)
		}
	}
	if len(p.Waiting) != 0 || p.Complete {
		t.Errorf("waiting=%+v complete=%v: a held document is neither waiting for confirmation nor a complete purchase", p.Waiting, p.Complete)
	}
	for _, banned := range []string{"fraud", "misconduct", "theft", "cheat"} {
		if strings.Contains(strings.ToLower(q), banned) {
			t.Errorf("the explanation accuses someone: %q", banned)
		}
	}
	// Nothing was discarded: the document is still in the project's matches with its reasons.
	if len(link.Reasons) == 0 {
		t.Errorf("the match reasons were lost: %+v", link)
	}
}

func TestCorrectingTheContradictionAndConfirmingAgainBringsTheDocumentBack(t *testing.T) {
	// The existing workflow: the supplier was misread. The person corrects it on the review page, the
	// document is confirmed again, and the matcher no longer finds a contradiction.
	docs, ext := clashFixture("Okafor Steel Ltd", "verified", "PO-S")
	p := reconcileFixture(docs, ext).Purchases[0]
	if p.Rows[0].Invoiced == nil || *p.Rows[0].Invoiced != "150" {
		t.Fatalf("a consistent invoice was not counted: %+v", p.Rows[0])
	}
	if !p.Complete || strings.Contains(strings.Join(p.Questions, " "), "is not counted") {
		t.Errorf("complete=%v questions=%v", p.Complete, p.Questions)
	}
	// Its real discrepancies are back too, because it is a normal document again.
	var kinds []string
	for _, f := range p.Findings {
		kinds = append(kinds, f.Kind)
	}
	if !strings.Contains(strings.Join(kinds, ","), "quantity_mismatch") || !strings.Contains(strings.Join(kinds, ","), "price_mismatch") {
		t.Errorf("findings = %v, want the quantity and price differences the invoice really shows", kinds)
	}
}

func TestAPersonsConfirmedMatchCannotLiftAContradictedDocument(t *testing.T) {
	docs, ext := clashFixture("Northgate Cement Ltd", "verified", "PO-S")
	// A confirmation is for a document that quotes nothing. Recorded anyway, it must not override a printed reference that disagrees.
	decisions := []store.MatchDecision{{DocumentID: "inv", TransactionKey: "po:POS", Decision: "confirmed"}}
	m := buildMatches(docs, ext, decisions)
	v := buildReconciliation(m, docs, ext, testToday)
	p := v.Purchases[0]
	if p.Rows[0].Invoiced != nil {
		t.Errorf("a confirmed decision brought a contradicted invoice into the totals: %+v", p.Rows[0])
	}
	if !strings.Contains(strings.Join(p.Questions, " "), "is not counted") {
		t.Errorf("questions = %v", p.Questions)
	}
}

func TestAReferenceLessInvoiceTheUserConfirmedIsStillCounted(t *testing.T) {
	// The ordinary workflow for a document that quotes nothing: the matcher suggests, the person confirms,
	// and the document counts. This must not have changed.
	docs, ext := clashFixture("Okafor Steel Ltd", "verified", "")
	m := buildMatches(docs, ext, nil)
	if len(m.NeedsDecision) != 1 {
		t.Fatalf("the reference-less invoice should be suggested for a decision: %+v", m)
	}
	// Before the person decides it is not in the purchase and not counted.
	if p := buildReconciliation(m, docs, ext, testToday).Purchases[0]; p.Rows[0].Invoiced != nil {
		t.Errorf("an undecided invoice was counted: %+v", p.Rows[0])
	}
	decisions := []store.MatchDecision{{DocumentID: "inv", TransactionKey: "po:POS", Decision: "confirmed"}}
	m = buildMatches(docs, ext, decisions)
	p := buildReconciliation(m, docs, ext, testToday).Purchases[0]
	if p.Rows[0].Invoiced == nil || *p.Rows[0].Invoiced != "150" {
		t.Fatalf("a confirmed match was not counted: %+v", p.Rows[0])
	}
	if strings.Contains(strings.Join(p.Questions, " "), "is not counted") {
		t.Errorf("a confirmed document was held out: %v", p.Questions)
	}
}

func TestConfirmedHeldAndWaitingAreThreeDifferentStates(t *testing.T) {
	// Not confirmed by anyone, and also contradicting: it is waiting, and is not described as held.
	docs, ext := clashFixture("Northgate Cement Ltd", "ready_for_review", "PO-S")
	p := reconcileFixture(docs, ext).Purchases[0]
	if len(p.Waiting) != 1 || p.Waiting[0].DocumentID != "inv" {
		t.Errorf("waiting = %+v", p.Waiting)
	}
	if strings.Contains(strings.Join(p.Questions, " "), "is not counted in this purchase") {
		t.Errorf("an unconfirmed document was described as held out: %v", p.Questions)
	}
	if p.Rows[0].Invoiced != nil {
		t.Errorf("an unconfirmed document was counted: %+v", p.Rows[0])
	}
}

// Two documents that carry the same invoice number but show different prices must not be counted, and
// the person must be told so in the place findings already appear. Made-up data throughout.
func TestTwoInvoicesWithOneNumberAndDifferentPricesAreHeldOutAndReported(t *testing.T) {
	docs, ext := clashFixture("Okafor Steel Ltd", "verified", "PO-S") // its invoice: 150 lengths at 12000
	priced := func(qty, price string) store.LineItem {
		it := row("12mm rebar, 12m", "lengths", qty)
		it.UnitPrice = ptr(price)
		return it
	}
	d2, e2 := mdoc("inv2", "05-invoice-copy.pdf", "invoice", "verified",
		map[string]string{"supplier_name": "Okafor Steel Ltd", "project": "Lekki Phase 2", "reference": "INV-S", "po_reference": "PO-S"}, priced("150.0000", "12500.0000"))
	docs, ext = append(docs, d2), func() map[string]store.Extraction { ext[d2.ID] = e2; return ext }()

	p := reconcileFixture(docs, ext).Purchases[0]
	if p.Rows[0].Invoiced != nil {
		t.Fatalf("a copy nobody can vouch for reached the invoiced total: %+v", p.Rows[0])
	}
	if p.Complete {
		t.Errorf("the purchase is reported complete while its invoice is held out")
	}
	var dup *findingView
	for i, f := range p.Findings {
		switch f.Kind {
		case "possible_duplicate":
			dup = &p.Findings[i]
		case "quantity_mismatch", "price_mismatch", "amount_mismatch":
			t.Errorf("a held copy produced %s: %+v", f.Kind, f)
		}
	}
	if dup == nil || dup.Priority != "high" || !strings.HasSuffix(dup.Fingerprint, "|conflict") {
		t.Fatalf("findings = %+v, want one high-priority conflicting-copies finding", p.Findings)
	}
	for _, want := range []string{"INV-S", "04-invoice.pdf", "05-invoice-copy.pdf", "unit price", "12000", "12500", "none of them is counted", "Needs review"} {
		if !strings.Contains(dup.Summary, want) {
			t.Errorf("the summary lacks %q: %s", want, dup.Summary)
		}
	}
	// Both documents are in the evidence, down to the row and field.
	docsSeen, priceFields := map[string]bool{}, 0
	for _, e := range dup.Evidence {
		docsSeen[e.DocumentID] = true
		if e.Field == "unit price" && e.Excerpt != "" && e.LineItemID != "" {
			priceFields++
		}
	}
	if !docsSeen["inv"] || !docsSeen["inv2"] || priceFields != 2 {
		t.Errorf("evidence = %+v", dup.Evidence)
	}
	// It is recorded for a person to decide on.
	var recorded bool
	for _, r := range findingsToRecord(reconcileFixture(docs, ext)) {
		if r.Fingerprint == dup.Fingerprint && r.Kind == "possible_duplicate" {
			recorded = true
		}
	}
	if !recorded {
		t.Errorf("the finding was not handed to the store")
	}
	// The documents are still in the project: nothing was removed.
	if len(docs) != 5 {
		t.Errorf("documents = %d", len(docs))
	}
}

// "Today" is passed in, so these tests do not depend on the date they run on.
var testToday = time.Date(2026, 12, 10, 14, 30, 0, 0, time.UTC)

// partDelivered is scenario C: 100 ordered, 60 dispatched and received, and the delivery note's remarks
// promise the balance on the given day (empty: no promise is printed anywhere).
func partDelivered(promised string) ([]store.Document, map[string]store.Extraction) {
	bar := "12mm rebar, 12m"
	var docs []store.Document
	ext := map[string]store.Extraction{}
	for _, x := range []struct {
		id, typ string
		fields  map[string]string
		qty     string
	}{
		{"po", "purchase_order", map[string]string{"reference": "PO-C"}, "100.0000"},
		{"dn", "delivery_note", map[string]string{"reference": "DN-C", "po_reference": "PO-C"}, "60.0000"},
		{"grn", "receiving_report", map[string]string{"reference": "G-C", "po_reference": "PO-C"}, "60.0000"},
	} {
		if x.id == "dn" && promised != "" {
			x.fields["scheduled_delivery_date"] = promised
		}
		d, e := mdoc(x.id, x.id+".pdf", x.typ, "verified", x.fields, row(bar, "lengths", x.qty))
		for i := range e.Fields {
			if e.Fields[i].Name == "scheduled_delivery_date" {
				page := 1
				e.Fields[i].SourcePage = &page
				e.Fields[i].SourceExcerpt = "Part delivery. Balance of 40 lengths to follow on 18 Dec 2026."
			}
		}
		docs = append(docs, d)
		ext[x.id] = e
	}
	return docs, ext
}

func TestABalanceIsOverdueOnlyOnceItsPromisedDayHasPassed(t *testing.T) {
	cases := []struct {
		today   string
		overdue bool
	}{
		{"2026-12-10", false}, // well before
		{"2026-12-17", false}, // the day before
		{"2026-12-18", false}, // the promised day itself is not late yet
		{"2026-12-19", true},  // the day after
		{"2027-03-01", true},
	}
	for _, c := range cases {
		today, _ := time.Parse("2006-01-02", c.today)
		today = today.Add(13*time.Hour + 5*time.Minute) // the time of day must not matter
		docs, ext := partDelivered("2026-12-18")
		p := buildReconciliation(buildMatches(docs, ext, nil), docs, ext, today).Purchases[0]
		if len(p.Outstanding) != 1 {
			t.Fatalf("today %s: outstanding = %+v", c.today, p.Outstanding)
		}
		o := p.Outstanding[0]
		if o.Overdue != c.overdue {
			t.Errorf("today %s: overdue = %v, want %v", c.today, o.Overdue, c.overdue)
		}
		// Whatever the date, a promised balance is never reported as a mismatch or a shortage.
		for _, f := range p.Findings {
			if f.Kind == "quantity_mismatch" {
				t.Errorf("today %s: a promised balance was reported as a mismatch: %+v", c.today, f)
			}
		}
	}
}

func TestAPromisedDateComesWithTheWordsItWasReadFrom(t *testing.T) {
	docs, ext := partDelivered("2026-12-18")
	o := reconcileFixture(docs, ext).Purchases[0].Outstanding[0]
	f := o.ScheduledFrom
	if f == nil || f.Filename != "dn.pdf" || f.Page != 1 || !strings.Contains(f.Excerpt, "Balance of 40 lengths to follow on 18 Dec 2026") {
		t.Errorf("the date's source = %+v, want the delivery note, page 1 and its words", f)
	}
}

func TestABalanceWithNoPromisedDateIsNeverOverdue(t *testing.T) {
	docs, ext := partDelivered("")
	today := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	o := buildReconciliation(buildMatches(docs, ext, nil), docs, ext, today).Purchases[0].Outstanding[0]
	if o.Overdue || o.Scheduled != nil || o.ScheduledFrom != nil {
		t.Errorf("outstanding = %+v: with no date given nothing can be late, and there is no source to show", o)
	}
}

// The clock reaches the answer a visitor gets, not only the pure function: the same stored documents are
// "not late" on one day and "overdue" on the next, with nothing else changed.
func TestTheServersClockDecidesWhetherAPromisedBalanceIsOverdue(t *testing.T) {
	docs, ext := partDelivered("2026-12-18")
	fd := &fakeDocuments{docs: map[string]store.Document{}}
	for _, d := range docs {
		fd.docs[d.ID] = d
	}
	for _, c := range []struct {
		now     time.Time
		overdue bool
	}{
		{time.Date(2026, 12, 18, 23, 59, 0, 0, time.UTC), false},
		{time.Date(2026, 12, 19, 0, 1, 0, 0, time.UTC), true},
	} {
		now := c.now
		router := NewRouter(Deps{
			Projects:  &fakeProjects{getValue: store.Project{ID: testProject, Name: "P"}},
			Documents: &extDocuments{fakeDocuments: fd, ext: ext},
			Files:     mustLocal(t, t.TempDir()),
			Matches:   &fakeMatchStore{},
			Now:       func() time.Time { return now },
		})
		rec := serve(router, http.MethodGet, "/api/projects/"+testProject+"/reconciliation", "")
		var v reconciliationView
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Purchases) != 1 || len(v.Purchases[0].Outstanding) != 1 {
			t.Fatalf("at %v: %d %s (%v)", c.now, rec.Code, rec.Body.String(), err)
		}
		if got := v.Purchases[0].Outstanding[0].Overdue; got != c.overdue {
			t.Errorf("at %v: overdue = %v, want %v", c.now, got, c.overdue)
		}
	}
}

// What the difference comes to is shown with the invoice it is priced from; and it is worked out for the
// page, not recorded: the stored finding (its summary, figures and evidence) is unchanged by it, so a
// person's history on a finding does not gain a "figures changed" line just because the page learned
// to show an amount.
func TestTheEightLengthsComeToTheInvoicesPriceAndNothingStoredChanges(t *testing.T) {
	docs, ext := purchaseB("verified")
	// The invoice prints a unit price on its row.
	inv := ext["inv"]
	inv.Items[0].UnitPrice = ptr("9500.0000")
	ext["inv"] = inv

	p := reconcileFixture(docs, ext).Purchases[0]
	var f *findingView
	for i := range p.Findings {
		if p.Findings[i].Kind == "quantity_mismatch" {
			f = &p.Findings[i]
		}
	}
	if f == nil || f.AtStake == nil {
		t.Fatalf("the finding should carry an amount: %+v", p.Findings)
	}
	a := f.AtStake
	if a.Amount != "76000" || a.UnitPrice != "9500" || a.Filename != "04-inv.pdf" || a.DocumentID != "inv" || a.Page != 1 {
		t.Errorf("at stake = %+v, want 76000 at 9500 from the invoice, page 1", a)
	}

	// Stored form: the same as it was without a price.
	withPrice := findingsToRecord(reconciliationView{Purchases: []purchaseReconciliation{p}})
	docs2, ext2 := purchaseB("verified")
	without := findingsToRecord(reconcileFixture(docs2, ext2))
	if len(withPrice) != len(without) {
		t.Fatalf("findings recorded: %d with a price, %d without", len(withPrice), len(without))
	}
	for i := range withPrice {
		a, b := withPrice[i], without[i]
		if a.Summary != b.Summary || a.Fingerprint != b.Fingerprint || string(a.Evidence) != string(b.Evidence) {
			t.Errorf("a price changed what is stored for the finding:\nwith:    %+v\nwithout: %+v", a, b)
		}
	}
}

func TestNoAmountIsShownWhenTheInvoiceGivesNoPrice(t *testing.T) {
	docs, ext := purchaseB("verified")
	for _, f := range reconcileFixture(docs, ext).Purchases[0].Findings {
		if f.AtStake != nil {
			t.Errorf("an amount was shown without a price on the invoice: %+v", f.AtStake)
		}
	}
}

// linked gives a document its own reference, and every document but the order the order's reference, so
// the matcher puts them in one purchase.
func linked(id, typ string) map[string]string {
	if typ == "purchase_order" {
		return map[string]string{"reference": "PO-W"}
	}
	return map[string]string{"reference": id + "-ref", "po_reference": "PO-W"}
}

// The wordings reach the page: each different wording with its documents; and a list, never null, when
// the words are all the same.
func TestTheRowShowsWhichWordingsWereTreatedAsOneMaterial(t *testing.T) {
	var docs []store.Document
	ext := map[string]store.Extraction{}
	for _, x := range []struct{ id, typ, desc string }{
		{"po", "purchase_order", "12mm rebar, 12m"},
		{"dn", "delivery_note", "Y12 reinforcement bar 12m"},
		{"inv", "invoice", "Y12 reinforcement bar 12m"},
	} {
		d, e := mdoc(x.id, x.id+".pdf", x.typ, "verified", linked(x.id, x.typ), row(x.desc, "lengths", "100.0000"))
		docs, ext[x.id] = append(docs, d), e
	}
	rows := reconcileFixture(docs, ext).Purchases[0].Rows
	if len(rows) != 1 || len(rows[0].Wordings) != 2 || rows[0].Wordings[1].Description != "Y12 reinforcement bar 12m" || len(rows[0].Wordings[1].Sources) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	body, _ := json.Marshal(rows[0])
	if !strings.Contains(string(body), `"sources":[{"documentId":"dn","filename":"dn.pdf","page":1}`) {
		t.Errorf("json = %s", body)
	}

	same := []store.Document{}
	sameExt := map[string]store.Extraction{}
	for _, x := range []struct{ id, typ string }{{"po", "purchase_order"}, {"dn", "delivery_note"}} {
		d, e := mdoc(x.id, x.id+".pdf", x.typ, "verified", linked(x.id, x.typ), row("12mm rebar, 12m", "lengths", "100.0000"))
		same, sameExt[x.id] = append(same, d), e
	}
	body, _ = json.Marshal(reconcileFixture(same, sameExt).Purchases[0].Rows[0])
	if !strings.Contains(string(body), `"wordings":[]`) {
		t.Errorf("wordings must be an empty list when all the same: %s", body)
	}
}
