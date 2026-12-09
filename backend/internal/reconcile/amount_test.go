package reconcile

import (
	"strings"
	"testing"
)

// priced builds a confirmed row that shows all three figures: quantity, unit price and the line
// total printed on it. Pass "" for a figure the row does not show. The excerpt is the row as printed,
// so evidence can be checked against it.
func priced(line int, desc, qty, price, total string) Item {
	it := Item{ID: "row-" + desc + "-" + string(rune('0'+line)), Description: desc, Unit: "lengths", Line: line, Verified: true, Page: 1,
		Excerpt: desc + "  " + qty + "  " + price + "  " + total}
	if qty != "" {
		it.Quantity = rat(qty)
	}
	if price != "" {
		it.UnitPrice = rat(price)
	}
	if total != "" {
		it.Total = rat(total)
	}
	return it
}

func amountFindingsOf(r Result) []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Kind == AmountMismatch {
			out = append(out, f)
		}
	}
	return out
}

func TestAmountThatEqualsQuantityTimesPriceIsNotAFinding(t *testing.T) {
	r := run([]Doc{doc("inv", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "950000"))})
	if got := amountFindingsOf(r); len(got) != 0 {
		t.Errorf("a row whose arithmetic is right produced %+v", got)
	}
}

func TestAmountThatDiffersIsOneNeutralFindingWithTheFigures(t *testing.T) {
	r := run([]Doc{doc("inv", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "960000"))})
	got := amountFindingsOf(r)
	if len(got) != 1 {
		t.Fatalf("got %d amount findings, want exactly 1: %+v", len(got), r.Findings)
	}
	f := got[0]
	if !eq(f.Expected, rat("950000")) || !eq(f.Actual, rat("960000")) || !eq(f.Difference, rat("10000")) {
		t.Errorf("expected/printed/difference = %v / %v / %v, want 950000 / 960000 / 10000", f.Expected, f.Actual, f.Difference)
	}
	if f.Priority != "high" {
		t.Errorf("an invoice line printed higher than its arithmetic should be high priority, got %q", f.Priority)
	}
	for _, want := range []string{"Needs review", "the invoice INV-1", "row 1", "950000", "960000", "10000", "discount"} {
		if !strings.Contains(f.Summary, want) {
			t.Errorf("summary %q lacks %q", f.Summary, want)
		}
	}
	for _, banned := range []string{"fraud", "theft", "stole", "overcharg", "mislead", "cheat", "dishonest", "misconduct"} {
		if strings.Contains(strings.ToLower(f.Summary), banned) {
			t.Errorf("summary accuses someone (%q): %s", banned, f.Summary)
		}
	}
}

func TestAPrintedTotalBelowTheArithmeticIsMediumNotHigh(t *testing.T) {
	r := run([]Doc{doc("inv", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "940000"))})
	got := amountFindingsOf(r)
	if len(got) != 1 || got[0].Priority != "medium" || !eq(got[0].Difference, rat("10000")) {
		t.Errorf("findings = %+v", got)
	}
	// On an order it is a reason to look, too, but not the case that costs money.
	r = run([]Doc{doc("po", po, "PO-1", priced(1, "12mm rebar", "100", "9500", "960000"))})
	if got := amountFindingsOf(r); len(got) != 1 || got[0].Priority != "medium" {
		t.Errorf("an order line = %+v", got)
	}
}

func TestAmountArithmeticIsExactNotFloatingPoint(t *testing.T) {
	// 0.1 x 3 is exactly 0.3. With floating point it is 0.30000000000000004, and 0.3 would be flagged.
	exact := [][3]string{
		{"3", "0.1", "0.3"},
		{"0.1", "0.2", "0.02"},
		{"1.1", "1.1", "1.21"},
		{"0.3333", "3", "0.9999"},
		{"2.5", "1250.75", "3126.875"},
		{"7", "19.99", "139.93"},
	}
	for _, c := range exact {
		r := run([]Doc{doc("inv", inv, "INV-1", priced(1, "wire", c[0], c[1], c[2]))})
		if got := amountFindingsOf(r); len(got) != 0 {
			t.Errorf("%s x %s = %s is exact but was flagged: %+v", c[0], c[1], c[2], got)
		}
	}
	// A real one-unit difference in the last decimal place is still caught: nothing is rounded away.
	r := run([]Doc{doc("inv", inv, "INV-1", priced(1, "wire", "3", "0.1", "0.31"))})
	got := amountFindingsOf(r)
	if len(got) != 1 || !eq(got[0].Expected, rat("0.3")) || !eq(got[0].Difference, rat("0.01")) {
		t.Fatalf("0.1 x 3 against 0.31 = %+v", got)
	}
	// Quantity and price carry four decimals each, so the product can carry eight, and it is shown whole.
	r = run([]Doc{doc("inv", inv, "INV-1", priced(1, "wire", "0.3333", "0.3333", "0.1111"))})
	got = amountFindingsOf(r)
	if len(got) != 1 || Q(got[0].Expected) != "0.11108889" || Q(got[0].Difference) != "0.00001111" {
		t.Fatalf("0.3333 x 0.3333 against 0.1111 = %+v", got)
	}
	if !strings.Contains(got[0].Summary, "0.11108889") {
		t.Errorf("the exact product is not in the summary: %s", got[0].Summary)
	}
}

func TestAMissingValueNeverMakesAFinding(t *testing.T) {
	rows := map[string]Item{
		"no quantity":   priced(1, "12mm rebar", "", "9500", "960000"),
		"no unit price": priced(1, "12mm rebar", "100", "", "960000"),
		"no line total": priced(1, "12mm rebar", "100", "9500", ""),
		"only a total":  priced(1, "12mm rebar", "", "", "960000"),
	}
	for name, it := range rows {
		r := run([]Doc{doc("inv", inv, "INV-1", it)})
		if got := amountFindingsOf(r); len(got) != 0 {
			t.Errorf("%s: an arithmetic finding was invented from missing data: %+v", name, got)
		}
	}
	// A zero is a value, not a missing one: 0 x 9500 is 0, and a printed 960000 is a real difference.
	r := run([]Doc{doc("inv", inv, "INV-1", priced(1, "12mm rebar", "0", "9500", "960000"))})
	if got := amountFindingsOf(r); len(got) != 1 {
		t.Errorf("a quantity of zero is a figure and must be compared: %+v", got)
	}
}

func TestAnUnconfirmedDocumentOrRowNeverMakesAFinding(t *testing.T) {
	bad := priced(1, "12mm rebar", "100", "9500", "960000")

	d := doc("inv", inv, "INV-1", bad)
	d.Verified = false
	r := run([]Doc{d})
	if got := amountFindingsOf(r); len(got) != 0 {
		t.Errorf("an unconfirmed document produced %+v", got)
	}
	if len(r.Waiting) != 1 {
		t.Errorf("the unconfirmed document should be waiting: %+v", r.Waiting)
	}

	// A confirmed document with a row whose values were not confirmed.
	bad.Verified = false
	r = run([]Doc{doc("inv", inv, "INV-1", bad)})
	if got := amountFindingsOf(r); len(got) != 0 {
		t.Errorf("an unconfirmed row produced %+v", got)
	}
}

func TestAmountEvidencePointsAtAllThreeSourceValues(t *testing.T) {
	it := priced(2, "12mm rebar", "100", "9500", "960000")
	it.Page = 3
	it.Excerpt = "2   12mm rebar, 12m   100  lengths   9,500.00   960,000.00"
	d := doc("inv-doc", inv, "INV-1", priced(1, "binding wire", "4", "100", "400"), it)
	d.Filename = "04-invoice.pdf"
	r := run([]Doc{d})
	got := amountFindingsOf(r)
	if len(got) != 1 {
		t.Fatalf("findings = %+v", r.Findings)
	}
	want := map[string]string{"quantity": "100", "unit price": "9500", "line total": "960000"}
	if len(got[0].Evidence) != 3 {
		t.Fatalf("evidence = %+v, want 3 entries", got[0].Evidence)
	}
	for _, e := range got[0].Evidence {
		v, ok := want[e.Field]
		if !ok || e.Value != v {
			t.Errorf("evidence %+v: unexpected field or value", e)
		}
		delete(want, e.Field)
		if e.DocumentID != "inv-doc" || e.Filename != "04-invoice.pdf" || e.LineItemID != it.ID || e.Page != 3 || e.Excerpt != it.Excerpt {
			t.Errorf("evidence does not point at the row it came from: %+v", e)
		}
	}
	if len(want) != 0 {
		t.Errorf("evidence is missing %v", want)
	}
}

func TestTwoWrongRowsAreTwoFindingsWithDistinctFingerprints(t *testing.T) {
	// Two rows of the very same material, both wrong, on one document: not one finding, and not one fingerprint.
	r := run([]Doc{doc("inv", inv, "INV-1",
		priced(1, "12mm rebar", "100", "9500", "960000"),
		priced(2, "12mm rebar", "50", "9500", "470000"),
		priced(3, "binding wire", "4", "100", "400"), // right: no finding
	)})
	got := amountFindingsOf(r)
	if len(got) != 2 {
		t.Fatalf("got %d amount findings, want 2: %+v", len(got), got)
	}
	if got[0].Fingerprint == got[1].Fingerprint {
		t.Errorf("two rows share the fingerprint %q", got[0].Fingerprint)
	}
	if !eq(got[0].Difference, rat("10000")) || !eq(got[1].Difference, rat("5000")) {
		t.Errorf("differences = %v, %v, want 10000 and 5000", got[0].Difference, got[1].Difference)
	}
}

func TestAmountFingerprintsAreStableAcrossRuns(t *testing.T) {
	build := func() []Doc {
		return []Doc{
			doc("po", po, "PO-1", priced(1, "12mm rebar", "100", "9500", "950000")),
			doc("inv", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "960000")),
		}
	}
	a, b := amountFindingsOf(run(build())), amountFindingsOf(run(build()))
	if len(a) != 1 || len(b) != 1 || a[0].Fingerprint != b[0].Fingerprint || a[0].Fingerprint == "" {
		t.Fatalf("fingerprints differ between runs: %+v vs %+v", a, b)
	}
	// Reading the document again gives the rows new ids but the same positions: still the same finding.
	again := build()
	again[1].Items[0].ID = "a-new-id-after-a-re-read"
	if c := amountFindingsOf(run(again)); len(c) != 1 || c[0].Fingerprint != a[0].Fingerprint {
		t.Errorf("a re-read changed the fingerprint: %+v", c)
	}
	// The figures changing does not change which finding it is.
	changed := build()
	changed[1].Items[0].Total = rat("970000")
	if c := amountFindingsOf(run(changed)); len(c) != 1 || c[0].Fingerprint != a[0].Fingerprint || !eq(c[0].Difference, rat("20000")) {
		t.Errorf("a changed figure produced a different finding: %+v", c)
	}
}

func TestADuplicateInvoiceDoesNotDoubleAnAmountFinding(t *testing.T) {
	// The same invoice arriving twice is counted once (and reported as a possible duplicate), so its
	// bad arithmetic is one finding, not two.
	r := run([]Doc{
		doc("inv1", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "960000")),
		doc("inv2", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "960000")),
	})
	if got := amountFindingsOf(r); len(got) != 1 {
		t.Errorf("got %d amount findings, want 1: %+v", len(got), got)
	}
}

func TestAmountFindingsDoNotChangeTheQuantityPicture(t *testing.T) {
	// The same purchase with and without prices must give the same rows and quantity findings.
	plain := []Doc{
		doc("po", po, "PO-1", item("12mm rebar", "lengths", "100")),
		doc("grn", grn, "GRN-1", item("12mm rebar", "lengths", "92")),
		doc("inv", inv, "INV-1", item("12mm rebar", "lengths", "100")),
	}
	withPrices := []Doc{
		doc("po", po, "PO-1", priced(1, "12mm rebar", "100", "9500", "950000")),
		doc("grn", grn, "GRN-1", item("12mm rebar", "lengths", "92")),
		doc("inv", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "950000")),
	}
	a, b := run(plain), run(withPrices)
	if len(a.Findings) != 1 || len(b.Findings) != 1 || a.Findings[0].Fingerprint != b.Findings[0].Fingerprint || !eq(b.Findings[0].Difference, rat("8")) {
		t.Errorf("quantity findings changed: %v vs %v", kinds(a), kinds(b))
	}
}

// Reconcile only hands confirmed documents to the arithmetic check, and the check refuses an
// unconfirmed one on its own too, so it stays safe if it is ever called from somewhere else.
func TestTheAmountCheckItselfRefusesAnUnconfirmedDocument(t *testing.T) {
	d := doc("inv", inv, "INV-1", priced(1, "12mm rebar", "100", "9500", "960000"))
	if got := amountMismatches([]Doc{d}); len(got) != 1 {
		t.Fatalf("a confirmed document with a wrong row gave %d findings, want 1", len(got))
	}
	d.Verified = false
	if got := amountMismatches([]Doc{d}); len(got) != 0 {
		t.Errorf("an unconfirmed document gave %+v", got)
	}
}
