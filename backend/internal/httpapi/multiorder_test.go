package httpapi

import (
	"strings"
	"testing"

	"siteledger/internal/store"
)

// One supplier invoice covering several purchase orders, end to end: documents as stored, through
// matching and reconciliation. Every name and number is made up.

type moFixture struct {
	docs []store.Document
	ext  map[string]store.Extraction
}

func (f *moFixture) add(id, typ, status string, fields map[string]string, items ...store.LineItem) {
	if fields["supplier_name"] == "" {
		fields["supplier_name"] = "Okafor Cement Ltd"
	}
	if fields["project"] == "" {
		fields["project"] = "Lekki Phase 2"
	}
	d, e := mdoc(id, id+".pdf", typ, status, fields, items...)
	f.docs = append(f.docs, d)
	if f.ext == nil {
		f.ext = map[string]store.Extraction{}
	}
	f.ext[id] = e
}

func bags(desc, qty, po string) store.LineItem {
	it := row(desc, "bags", qty)
	it.ID = "row-" + po + "-" + qty // a stable id per row, so evidence can be checked
	it.POReference = po
	it.UnitPrice = ptr("1000.0000")
	return it
}

// twoOrders: PO-101 (100 bags) and PO-102 (50 bags), each with a delivery note and receiving report.
func twoOrders(recv102 string) *moFixture {
	f := &moFixture{}
	for _, o := range []struct{ n, qty, recv string }{{"101", "100", "100"}, {"102", "50", recv102}} {
		po := "PO-" + o.n
		f.add("po"+o.n, "purchase_order", "verified", map[string]string{"reference": po, "document_date": "2026-12-01"}, bags("Portland cement 50kg", o.qty, ""))
		f.add("dn"+o.n, "delivery_note", "verified", map[string]string{"reference": "DN-" + o.n, "po_reference": po, "document_date": "2026-12-03"}, bags("Portland cement 50kg", o.qty, ""))
		f.add("grn"+o.n, "receiving_report", "verified", map[string]string{"reference": "GRN-" + o.n, "po_reference": po, "document_date": "2026-12-04"}, bags("Portland cement 50kg", o.recv, ""))
	}
	return f
}

func (f *moFixture) reconcile() reconciliationView {
	return buildReconciliation(buildMatches(f.docs, f.ext, nil), f.docs, f.ext, testToday)
}

func purchaseOf(t *testing.T, v reconciliationView, label string) purchaseReconciliation {
	t.Helper()
	for _, p := range v.Purchases {
		if p.Label == label {
			return p
		}
	}
	t.Fatalf("no purchase %q in %d purchases", label, len(v.Purchases))
	return purchaseReconciliation{}
}

func kindsOf(p purchaseReconciliation) []string {
	var k []string
	for _, f := range p.Findings {
		k = append(k, f.Kind)
	}
	return k
}

func invoicedOf(p purchaseReconciliation) *string {
	for _, r := range p.Rows {
		return r.Invoiced
	}
	return nil
}

func TestAnInvoiceCoveringTwoOrdersIsSplitByItsRows(t *testing.T) {
	f := twoOrders("50")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", "PO-102"))
	v := f.reconcile()
	if len(v.Purchases) != 2 {
		t.Fatalf("purchases = %d, want the two real orders", len(v.Purchases))
	}
	for label, want := range map[string]string{"PO-101": "100", "PO-102": "50"} {
		p := purchaseOf(t, v, label)
		if got := invoicedOf(p); got == nil || *got != want {
			t.Errorf("%s invoiced = %v, want %s", label, got, want)
		}
		if len(p.Findings) != 0 || !p.Complete || len(p.Questions) != 0 {
			t.Errorf("%s should be clean: findings %v complete %v questions %v", label, kindsOf(p), p.Complete, p.Questions)
		}
	}
}

func TestEachOrderGetsAFindingAboutItsOwnRowsOnly(t *testing.T) {
	// 40 bags arrived on PO-102 but the invoice bills 50: that is a finding on PO-102, built from the invoice's
	// PO-102 row, and nothing about the PO-101 row.
	f := twoOrders("40")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", "PO-102"))
	v := f.reconcile()
	if got := kindsOf(purchaseOf(t, v, "PO-101")); len(got) != 0 {
		t.Errorf("PO-101 should be clean, got %v", got)
	}
	p := purchaseOf(t, v, "PO-102")
	if len(p.Findings) != 1 || p.Findings[0].Kind != "quantity_mismatch" {
		t.Fatalf("PO-102 findings = %+v", p.Findings)
	}
	var onInvoice bool
	for _, e := range p.Findings[0].Evidence {
		if e.DocumentID == "inv" {
			onInvoice = true
			if e.LineItemID != "row-PO-102-50" {
				t.Errorf("the evidence points at row %q of the invoice, want the PO-102 row", e.LineItemID)
			}
		}
	}
	if !onInvoice {
		t.Errorf("the finding does not point at the invoice: %+v", p.Findings[0].Evidence)
	}
}

func TestAHeaderListWithNoRowOrdersIsHeldNotInventedOrGuessed(t *testing.T) {
	f := twoOrders("50")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101, PO-102", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", ""), bags("Portland cement 50kg", "50", ""))
	v := f.reconcile()
	if len(v.Purchases) != 2 {
		t.Fatalf("an extra purchase appeared: %d", len(v.Purchases))
	}
	for _, label := range []string{"PO-101", "PO-102"} {
		p := purchaseOf(t, v, label)
		if got := invoicedOf(p); got != nil {
			t.Errorf("%s counted part of an invoice nobody has split: %v", label, *got)
		}
		if p.Complete {
			t.Errorf("%s is reported complete while its invoice is held", label)
		}
		for _, k := range kindsOf(p) {
			t.Errorf("%s: a held invoice produced a %s finding", label, k) // not quantity, not "no invoice yet"
		}
		if len(p.Questions) != 1 || !strings.Contains(p.Questions[0], "names several purchase orders") ||
			!strings.Contains(p.Questions[0], "Purchase order of this row") || strings.Contains(p.Questions[0], "which the goods") {
			t.Errorf("%s question = %v", label, p.Questions)
		}
	}
}

func TestFillingInTheRowOrdersReleasesTheInvoice(t *testing.T) {
	f := twoOrders("50")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101, PO-102", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", ""), bags("Portland cement 50kg", "50", ""))
	if p := purchaseOf(t, f.reconcile(), "PO-101"); p.Complete {
		t.Fatal("precondition: held")
	}
	// The person gives each row its order on the review page and confirms again.
	items := f.ext["inv"].Items
	items[0].POReference, items[1].POReference = "PO-101", "PO-102"
	v := f.reconcile()
	for label, want := range map[string]string{"PO-101": "100", "PO-102": "50"} {
		p := purchaseOf(t, v, label)
		if got := invoicedOf(p); got == nil || *got != want || !p.Complete || len(p.Findings) != 0 {
			t.Errorf("%s after the person assigned the rows: invoiced %v complete %v findings %v", label, got, p.Complete, kindsOf(p))
		}
	}
}

func TestAnUnconfirmedMultiOrderInvoiceCountsNowhere(t *testing.T) {
	f := twoOrders("50")
	f.add("inv", "invoice", "ready_for_review", map[string]string{"reference": "INV-9", "po_reference": "PO-101", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", "PO-102"))
	v := f.reconcile()
	for _, label := range []string{"PO-101", "PO-102"} {
		p := purchaseOf(t, v, label)
		if got := invoicedOf(p); got != nil {
			t.Errorf("%s counted an invoice nobody confirmed: %v", label, *got)
		}
		if len(p.Waiting) != 1 || p.Waiting[0].DocumentID != "inv" {
			t.Errorf("%s waiting = %+v", label, p.Waiting)
		}
	}
}

func TestARowNamingAnOrderThatIsNotInTheProjectHoldsTheInvoice(t *testing.T) {
	f := twoOrders("50")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", "PO-777"))
	v := f.reconcile()
	p := purchaseOf(t, v, "PO-101")
	if got := invoicedOf(p); got != nil || p.Complete || len(p.Questions) != 1 || !strings.Contains(p.Questions[0], "PO-777") {
		t.Errorf("PO-101: invoiced %v complete %v questions %v", got, p.Complete, p.Questions)
	}
}

func TestPurchaseOrdersOnDifferentProjectsAreCheckedSeparately(t *testing.T) {
	f := twoOrders("50")
	for i := range f.docs {
		if strings.HasSuffix(f.docs[i].ID, "102") {
			ex := f.ext[f.docs[i].ID]
			for j := range ex.Fields {
				if ex.Fields[j].Name == "project" {
					ex.Fields[j].Value = "Ajah Block C"
				}
			}
			f.ext[f.docs[i].ID] = ex
		}
	}
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", "PO-102"))
	v := f.reconcile()
	if got := invoicedOf(purchaseOf(t, v, "PO-101")); got == nil || *got != "100" {
		t.Errorf("the agreeing order should count its rows: %v", got)
	}
	p := purchaseOf(t, v, "PO-102")
	if got := invoicedOf(p); got != nil || len(p.Questions) != 1 || !strings.Contains(p.Questions[0], "Lekki Phase 2") {
		t.Errorf("the other project must hold its part: invoiced %v questions %v", got, p.Questions)
	}
}

func TestDifferentMaterialsOnOneInvoiceGoToTheirOwnOrders(t *testing.T) {
	f := &moFixture{}
	f.add("po1", "purchase_order", "verified", map[string]string{"reference": "PO-101", "document_date": "2026-12-01"}, bags("Portland cement 50kg", "100", ""))
	sand := row("River sand", "tonnes", "20")
	sand.ID = "row-sand"
	f.add("po2", "purchase_order", "verified", map[string]string{"reference": "PO-102", "document_date": "2026-12-02"}, sand)
	isand := row("River sand", "tonnes", "20")
	isand.POReference = "PO-102"
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101, PO-102", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), isand)
	v := f.reconcile()
	if len(v.Purchases) != 2 {
		t.Fatalf("purchases = %d", len(v.Purchases))
	}
	if got := invoicedOf(purchaseOf(t, v, "PO-101")); got == nil || *got != "100" {
		t.Errorf("cement invoiced = %v", got)
	}
	if got := invoicedOf(purchaseOf(t, v, "PO-102")); got == nil || *got != "20" {
		t.Errorf("sand invoiced = %v", got)
	}
}

func TestSeveralInvoicesForOneOrderAndAnOrdinaryInvoiceAreUnchanged(t *testing.T) {
	f := &moFixture{}
	f.add("po1", "purchase_order", "verified", map[string]string{"reference": "PO-101", "document_date": "2026-12-01"}, bags("Portland cement 50kg", "100", ""))
	f.add("invA", "invoice", "verified", map[string]string{"reference": "INV-A", "po_reference": "PO-101", "document_date": "2026-12-10"}, bags("Portland cement 50kg", "60", ""))
	f.add("invB", "invoice", "verified", map[string]string{"reference": "INV-B", "po_reference": "PO-101", "document_date": "2026-12-11"}, bags("Portland cement 50kg", "40", ""))
	v := f.reconcile()
	p := purchaseOf(t, v, "PO-101")
	if got := invoicedOf(p); got == nil || *got != "100" || len(p.Questions) != 0 {
		t.Errorf("two invoices for one order: invoiced %v questions %v", got, p.Questions)
	}
	for _, k := range kindsOf(p) {
		if k != "missing_document" {
			t.Errorf("unexpected finding %s", k)
		}
	}
}

func TestTheMatchViewShowsAnInvoiceInEachOrderItIsSplitBetween(t *testing.T) {
	f := twoOrders("50")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", "PO-102"))
	m := buildMatches(f.docs, f.ext, nil)
	if len(m.Transactions) != 2 || len(m.Unmatched) != 0 || len(m.NeedsDecision) != 0 {
		t.Fatalf("view = %d transactions, %d unmatched, %d needing a decision", len(m.Transactions), len(m.Unmatched), len(m.NeedsDecision))
	}
	for _, tx := range m.Transactions {
		var found bool
		for _, d := range tx.Documents {
			if d.DocumentID == "inv" {
				found = true
				if d.Strength != "strong" || len(d.Reasons) < 2 || !strings.Contains(strings.Join(d.Reasons, " "), "Names several purchase orders") {
					t.Errorf("%s: the invoice link says %q %v", tx.Label, d.Strength, d.Reasons)
				}
			}
		}
		if !found {
			t.Errorf("%s does not show the invoice", tx.Label)
		}
	}
}

func TestAnInvoiceWhoseOrdersAreNotInTheProjectIsListedAsUnmatched(t *testing.T) {
	f := &moFixture{}
	f.add("po9", "purchase_order", "verified", map[string]string{"reference": "PO-900", "document_date": "2026-12-01"}, bags("Portland cement 50kg", "10", ""))
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "po_reference": "PO-101, PO-102", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", ""), bags("Portland cement 50kg", "50", ""))
	m := buildMatches(f.docs, f.ext, nil)
	if len(m.Transactions) != 1 || len(m.Unmatched) != 1 || m.Unmatched[0].DocumentID != "inv" {
		t.Errorf("transactions %d, unmatched %+v: a list of unknown orders must not make a purchase", len(m.Transactions), m.Unmatched)
	}
	if n := m.Unmatched[0].Note; !strings.Contains(n, "PO-101, PO-102") || !strings.Contains(n, "none of them is a purchase order in this project") {
		t.Errorf("the person is not told why: %q", n)
	}
}

func TestOneLabelledRowWithNoHeaderOrderDoesNotPutTheWholeInvoiceOnThatOrder(t *testing.T) {
	// Found on the live site: the person cleared one row's order, and the whole invoice (150) was counted on
	// the other row's order.
	f := twoOrders("50")
	f.add("inv", "invoice", "verified", map[string]string{"reference": "INV-9", "document_date": "2026-12-10"},
		bags("Portland cement 50kg", "100", "PO-101"), bags("Portland cement 50kg", "50", ""))
	v := f.reconcile()
	p := purchaseOf(t, v, "PO-101")
	if got := invoicedOf(p); got != nil {
		t.Errorf("PO-101 counted %s of an invoice with an unassigned row", *got)
	}
	if p.Complete || len(p.Questions) != 1 || !strings.Contains(p.Questions[0], "only some of its rows name a purchase order (PO-101)") ||
		!strings.Contains(p.Questions[0], "does not say which") {
		t.Errorf("PO-101: complete %v questions %v", p.Complete, p.Questions)
	}
	for _, k := range kindsOf(p) {
		if k == "quantity_mismatch" || k == "price_mismatch" || k == "amount_mismatch" {
			t.Errorf("a held invoice produced %s", k)
		}
	}
}
