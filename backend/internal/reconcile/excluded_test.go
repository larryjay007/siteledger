package reconcile

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// held marks a confirmed document as contradicted by the rest of the purchase.
func held(d Doc, why string) Doc {
	d.Excluded = why
	return d
}

const supplierClash = `Supplier "Northgate Cement Ltd" does not match "Okafor Steel Ltd" on the purchase order`

// price is a row with a unit price, in the style of the other tests.
func withPrice(it Item, price string) Item {
	it.UnitPrice = rat(price)
	return it
}

func baseDocs() []Doc {
	return []Doc{
		doc("po", po, "PO-1", withPrice(item("12mm rebar", "lengths", "100"), "9500")),
		doc("dn", dn, "DN-1", item("12mm rebar", "lengths", "100")),
		doc("grn", grn, "GRN-1", item("12mm rebar", "lengths", "100")),
	}
}

func TestAHeldInvoiceDoesNotAffectInvoicedQuantities(t *testing.T) {
	bad := doc("inv", inv, "INV-1", withPrice(item("12mm rebar", "lengths", "150"), "12000"))
	with := run(append(baseDocs(), held(bad, supplierClash)))
	without := run(baseDocs())

	row := rowFor(with, "rebar")
	if row == nil || row.Invoiced != nil {
		t.Fatalf("the held invoice's 150 reached the totals: %+v", row)
	}
	if !eq(row.Ordered, rat("100")) || !eq(row.Dispatched, rat("100")) || !eq(row.Received, rat("100")) {
		t.Errorf("the other documents' figures changed: %+v", row)
	}
	// With the invoice held out the purchase reads exactly as it would had the invoice never been uploaded.
	a, b := rowFor(without, "rebar"), row
	if !eq(a.Ordered, b.Ordered) || !eq(a.Dispatched, b.Dispatched) || !eq(a.Received, b.Received) || (a.Invoiced == nil) != (b.Invoiced == nil) {
		t.Errorf("rows differ with and without the held invoice: %+v vs %+v", a, b)
	}
}

func TestAHeldInvoiceCannotCreateAQuantityOrPriceFinding(t *testing.T) {
	// 150 invoiced against 100 received would be a quantity finding, and 12000 against 9500 a price finding.
	// A third thing it might create: an arithmetic finding from its own row.
	bad := item("12mm rebar", "lengths", "150")
	bad.UnitPrice, bad.Total, bad.Verified, bad.Line = rat("12000"), rat("999"), true, 1
	r := run(append(baseDocs(), held(doc("inv", inv, "INV-1", bad), supplierClash)))
	for _, f := range r.Findings {
		t.Errorf("the held invoice produced a finding: %+v", f)
	}
	// And it is not reported as a missing invoice: there is one, it is held out.
	for _, f := range r.Findings {
		if f.Kind == MissingDocument {
			t.Errorf("an invoice that exists was reported missing: %+v", f)
		}
	}
}

func TestAHeldDeliveryNoteCannotAffectDispatchedQuantities(t *testing.T) {
	docs := baseDocs()
	docs[1] = held(doc("dn", dn, "DN-1", item("12mm rebar", "lengths", "60")), supplierClash) // would say 60 dispatched against 100 received
	r := run(docs)
	row := rowFor(r, "rebar")
	if row == nil || row.Dispatched != nil {
		t.Fatalf("the held delivery note's 60 reached the totals: %+v", row)
	}
	// The purchase reads as if the delivery note had never been uploaded: no quantity finding of its own.
	// (The one finding it has, that no invoice has arrived, is true of the purchase either way.)
	without := run([]Doc{docs[0], docs[2]})
	if strings.Join(kinds(r), ",") != strings.Join(kinds(without), ",") {
		t.Errorf("findings with the held note %v differ from without it %v", kinds(r), kinds(without))
	}
	for _, f := range r.Findings {
		if f.Kind == QuantityMismatch || f.Kind == PriceMismatch {
			t.Errorf("the held delivery note produced %+v", f)
		}
	}
}

func TestAHeldDocumentIsStillVisibleWithItsReason(t *testing.T) {
	d := held(doc("inv", inv, "INV-1", item("12mm rebar", "lengths", "150")), supplierClash)
	d.Filename = "04-invoice.pdf"
	r := run(append(baseDocs(), d))
	if len(r.Excluded) != 1 || r.Excluded[0].DocumentID != "inv" || r.Excluded[0].Reason != supplierClash || r.Excluded[0].Filename != "04-invoice.pdf" {
		t.Fatalf("excluded = %+v", r.Excluded)
	}
	q := strings.Join(r.Questions, " ")
	for _, want := range []string{"04-invoice.pdf", "INV-1", "is not counted", "Northgate Cement Ltd", "Okafor Steel Ltd", "review page", "confirm the document again"} {
		if !strings.Contains(q, want) {
			t.Errorf("the question lacks %q: %s", want, q)
		}
	}
	// Plain words, no accusation.
	for _, banned := range []string{"fraud", "theft", "misconduct", "cheat", "dishonest", "suspicious", "fake", "forged"} {
		if strings.Contains(strings.ToLower(q), banned) {
			t.Errorf("the question accuses someone (%q): %s", banned, q)
		}
	}
	if len(r.Waiting) != 0 {
		t.Errorf("a confirmed document was listed as waiting for confirmation: %+v", r.Waiting)
	}
}

func TestANormalConfirmedDocumentIsStillCounted(t *testing.T) {
	r := run(append(baseDocs(), doc("inv", inv, "INV-1", withPrice(item("12mm rebar", "lengths", "100"), "9500"))))
	row := rowFor(r, "rebar")
	if row == nil || !eq(row.Invoiced, rat("100")) {
		t.Fatalf("a normal invoice was not counted: %+v", row)
	}
	if len(r.Excluded) != 0 || len(r.Findings) != 0 || len(r.Questions) != 0 {
		t.Errorf("a clean purchase produced excluded=%v findings=%v questions=%v", r.Excluded, kinds(r), r.Questions)
	}
}

func TestUnconfirmedAndHeldAreDifferentStates(t *testing.T) {
	waitingInv := doc("inv1", inv, "INV-1", item("12mm rebar", "lengths", "100"))
	waitingInv.Verified = false
	heldDN := held(doc("dn2", dn, "DN-2", item("12mm rebar", "lengths", "100")), supplierClash)
	r := run(append(baseDocs(), waitingInv, heldDN))

	if len(r.Waiting) != 1 || r.Waiting[0].DocumentID != "inv1" {
		t.Errorf("the unconfirmed one should be waiting: %+v", r.Waiting)
	}
	if len(r.Excluded) != 1 || r.Excluded[0].DocumentID != "dn2" {
		t.Errorf("the confirmed but contradicted one should be held: %+v", r.Excluded)
	}
	// A document nobody has confirmed is "waiting" even when it also contradicts: confirming comes first.
	unconfirmedAndClashing := held(doc("inv3", inv, "INV-3", item("12mm rebar", "lengths", "100")), supplierClash)
	unconfirmedAndClashing.Verified = false
	r = run(append(baseDocs(), unconfirmedAndClashing))
	if len(r.Waiting) != 1 || len(r.Excluded) != 0 {
		t.Errorf("waiting=%+v excluded=%+v: an unconfirmed document is waiting, not held", r.Waiting, r.Excluded)
	}
	for _, q := range r.Questions {
		if strings.Contains(q, "is not counted in this purchase") {
			t.Errorf("an unconfirmed document got the 'held' explanation: %s", q)
		}
	}
}

func TestTheExplanationSurvivesAFilenameThatStartsWithANonASCIILetter(t *testing.T) {
	d := held(Doc{ID: "inv", Filename: "école-facture.pdf", Type: "", Verified: true, Items: []Item{item("12mm rebar", "lengths", "100")}}, supplierClash)
	r := run(append(baseDocs(), d))
	if len(r.Questions) != 1 || !strings.HasPrefix(r.Questions[0], "École-facture.pdf is not counted") {
		t.Errorf("questions = %q", r.Questions)
	}
	if !utf8.ValidString(r.Questions[0]) {
		t.Errorf("the explanation is not valid text: %q", r.Questions[0])
	}
}
