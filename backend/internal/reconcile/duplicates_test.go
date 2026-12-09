package reconcile

import (
	"sort"
	"strings"
	"testing"
)

// Two copies of one invoice number are built from rows like these. All names and amounts are made up.
func copyOf(id, ref string, rows ...Item) Doc {
	d := doc(id, inv, ref, rows...)
	d.Filename = id + ".pdf"
	return d
}

func rebar(line int, qty, price, total string) Item {
	return priced(line, "12mm rebar, 12m", qty, price, total)
}
func wire(line int, qty, price, total string) Item {
	return priced(line, "Binding wire, 25kg roll", qty, price, total)
}

// purchaseWith is a clean purchase of 100 lengths at 9500, with the given invoice documents added. If a
// wrong invoice were counted, it would create a quantity, price or amount finding.
func purchaseWith(invoices ...Doc) []Doc {
	docs := []Doc{
		doc("po", po, "PO-1", withPrice(item("12mm rebar, 12m", "lengths", "100"), "9500")),
		doc("dn", dn, "DN-1", item("12mm rebar, 12m", "lengths", "100")),
		doc("grn", grn, "GRN-1", item("12mm rebar, 12m", "lengths", "100")),
	}
	return append(docs, invoices...)
}

func findingsOfKind(r Result, kind string) []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

func isConflict(f Finding) bool { return strings.HasSuffix(f.Fingerprint, "|conflict") }

// assertHeldOut checks everything that must be true when the copies conflict, whatever they conflict about.
func assertHeldOut(t *testing.T, r Result, ids ...string) Finding {
	t.Helper()
	dups := findingsOfKind(r, PossibleDuplicate)
	if len(dups) != 1 || !isConflict(dups[0]) || dups[0].Priority != "high" {
		t.Fatalf("want one high-priority conflicting-copies finding, got %+v", dups)
	}
	if row := rowFor(r, "rebar"); row == nil || row.Invoiced != nil {
		t.Errorf("a conflicting copy reached the invoiced total: %+v", row)
	}
	held := map[string]bool{}
	for _, h := range r.Excluded {
		held[h.DocumentID] = true
	}
	evidenceOf := map[string]bool{}
	for _, e := range dups[0].Evidence {
		evidenceOf[e.DocumentID] = true
	}
	for _, id := range ids {
		if !held[id] {
			t.Errorf("%s was not held out: %+v", id, r.Excluded)
		}
		if !evidenceOf[id] {
			t.Errorf("%s is not named in the finding's evidence: %+v", id, dups[0].Evidence)
		}
	}
	// No invoice-based finding is made from copies nobody can vouch for, and an invoice that exists is not "missing".
	for _, f := range r.Findings {
		switch f.Kind {
		case QuantityMismatch, PriceMismatch, AmountMismatch:
			t.Errorf("a conflicting copy produced %s: %+v", f.Kind, f)
		case MissingDocument:
			if strings.Contains(f.Summary, "no invoice") {
				t.Errorf("an invoice that exists was reported missing: %+v", f)
			}
		}
	}
	s := dups[0].Summary
	for _, want := range []string{"different information", "none of them is counted", "kept", "Needs review"} {
		if !strings.Contains(s, want) {
			t.Errorf("the summary lacks %q: %s", want, s)
		}
	}
	for _, banned := range []string{"fraud", "forged", "fake", "misconduct", "cheat", "theft", "dishonest", "suspicious"} {
		if strings.Contains(strings.ToLower(s), banned) {
			t.Errorf("the summary accuses someone (%q): %s", banned, s)
		}
	}
	return dups[0]
}

func TestIdenticalDuplicateInvoicesAreCountedOnce(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"), wire(2, "4", "28000", "112000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9500", "950000"), wire(2, "4", "28000", "112000"))
	r := run(purchaseWith(a, b))

	dups := findingsOfKind(r, PossibleDuplicate)
	if len(dups) != 1 || isConflict(dups[0]) || dups[0].Priority != "medium" {
		t.Fatalf("findings = %+v, want one ordinary possible-duplicate finding", dups)
	}
	if !strings.Contains(dups[0].Summary, "counted once") || len(dups[0].Evidence) != 2 {
		t.Errorf("summary=%q evidence=%d", dups[0].Summary, len(dups[0].Evidence))
	}
	if row := rowFor(r, "rebar"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("invoiced = %+v, want 100 (counted once, not 200)", row)
	}
	if len(r.Excluded) != 0 {
		t.Errorf("equivalent copies were held out: %+v", r.Excluded)
	}
}

func TestSameNumberSameQuantitiesDifferentUnitPricesIsAConflict(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9900", "950000"))
	f := assertHeldOut(t, run(purchaseWith(a, b)), "a", "b")
	if !strings.Contains(f.Summary, "unit price") || !strings.Contains(f.Summary, "9500") || !strings.Contains(f.Summary, "9900") || !strings.Contains(f.Summary, "a.pdf") || !strings.Contains(f.Summary, "b.pdf") {
		t.Errorf("the summary does not say what differs: %s", f.Summary)
	}
	// Evidence reaches the very rows and fields that differ, in both documents.
	var priceOnA, priceOnB bool
	for _, e := range f.Evidence {
		if e.Field == "unit price" && e.DocumentID == "a" && e.Value == "9500" && e.LineItemID == a.Items[0].ID && e.Excerpt != "" {
			priceOnA = true
		}
		if e.Field == "unit price" && e.DocumentID == "b" && e.Value == "9900" && e.LineItemID == b.Items[0].ID && e.Excerpt != "" {
			priceOnB = true
		}
	}
	if !priceOnA || !priceOnB {
		t.Errorf("evidence lacks the differing unit prices of both copies: %+v", f.Evidence)
	}
}

func TestSameNumberDifferentPrintedLineTotalsIsAConflict(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9500", "960000"))
	f := assertHeldOut(t, run(purchaseWith(a, b)), "a", "b")
	if !strings.Contains(f.Summary, "line total") || !strings.Contains(f.Summary, "950000") || !strings.Contains(f.Summary, "960000") {
		t.Errorf("summary = %s", f.Summary)
	}
}

func TestSameNumberDifferentQuantitiesIsAConflict(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "92", "9500", "874000"))
	f := assertHeldOut(t, run(purchaseWith(a, b)), "a", "b")
	if !strings.Contains(f.Summary, "quantity") || !strings.Contains(f.Summary, "100") || !strings.Contains(f.Summary, "92") {
		t.Errorf("summary = %s", f.Summary)
	}
}

func TestSameNumberDifferentSpecificationOrUnitIsAConflict(t *testing.T) {
	// The same words and the same figures, but a different specification: a different material.
	withSpec := func(it Item, s string) Item { it.Specification = s; return it }
	a := copyOf("a", "INV-1", withSpec(priced(1, "Reinforcement bar", "100", "9500", "950000"), "12mm"))
	b := copyOf("b", "INV-1", withSpec(priced(1, "Reinforcement bar", "100", "9500", "950000"), "16mm"))
	r := run([]Doc{
		doc("po", po, "PO-1", withPrice(spec(item("Reinforcement bar", "lengths", "100"), "12mm"), "9500")),
		a, b,
	})
	dups := findingsOfKind(r, PossibleDuplicate)
	if len(dups) != 1 || !isConflict(dups[0]) || !strings.Contains(dups[0].Summary, "specification") || !strings.Contains(dups[0].Summary, "12mm") || !strings.Contains(dups[0].Summary, "16mm") {
		t.Fatalf("different specifications: %+v", dups)
	}
	for _, row := range r.Rows {
		if row.Invoiced != nil {
			t.Errorf("a conflicting copy reached the totals: %+v", row)
		}
	}

	// A different unit with the same words and figures.
	u1 := copyOf("a", "INV-2", rebar(1, "100", "9500", "950000"))
	u2 := copyOf("b", "INV-2", rebar(1, "100", "9500", "950000"))
	u2.Items[0].Unit = "rolls"
	f := assertHeldOut(t, run(purchaseWith(u1, u2)), "a", "b")
	if !strings.Contains(f.Summary, "unit of") || !strings.Contains(f.Summary, "rolls") {
		t.Errorf("a different unit was not named: %s", f.Summary)
	}
}

func TestEquivalentInvoicesWithRowsInADifferentOrderAreCountedOnce(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"), wire(2, "4", "28000", "112000"))
	b := copyOf("b", "INV-1", wire(1, "4", "28000", "112000"), rebar(2, "100", "9500", "950000"))
	r := run(purchaseWith(a, b))
	dups := findingsOfKind(r, PossibleDuplicate)
	if len(dups) != 1 || isConflict(dups[0]) {
		t.Fatalf("the same rows in another order were treated as a conflict: %+v", dups)
	}
	if row := rowFor(r, "rebar"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("invoiced = %+v", row)
	}
	// Two rows of one material with different quantities, listed the other way round.
	c := copyOf("c", "INV-2", rebar(1, "100", "9500", "950000"), rebar(2, "50", "9500", "475000"))
	d := copyOf("d", "INV-2", rebar(1, "50", "9500", "475000"), rebar(2, "100", "9500", "950000"))
	if !sameInvoiceData(c, d) {
		t.Errorf("two rows of one material in a different order were not recognised as the same")
	}
}

func TestPairingFindsACompletePairingWhenTheFirstChoiceIsWrong(t *testing.T) {
	// Left 0 fits right 0 and right 1; left 1 fits only right 0. Taking right 0 for left 0 first leaves
	// left 1 with nothing, so a first-partner-found rule fails; a proper pairing does not.
	fits := map[[2]int]bool{{0, 0}: true, {0, 1}: true, {1, 0}: true}
	if !pairsOneToOne(2, func(i, j int) bool { return fits[[2]int{i, j}] }) {
		t.Errorf("a complete pairing exists and was not found")
	}
	// And when there is none, it says so.
	none := map[[2]int]bool{{0, 0}: true, {1, 0}: true}
	if pairsOneToOne(2, func(i, j int) bool { return none[[2]int{i, j}] }) {
		t.Errorf("two rows cannot both pair with the same row")
	}
}

func TestADifferentNumberOfRowsIsAConflict(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"), wire(2, "4", "28000", "112000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9500", "950000"))
	f := assertHeldOut(t, run(purchaseWith(a, b)), "a", "b")
	if !strings.Contains(f.Summary, "Binding wire") || !strings.Contains(f.Summary, "no matching row") {
		t.Errorf("the extra row is not named: %s", f.Summary)
	}
}

func TestAMissingFigureOnOneCopyIsNotAssumedToBeTheSame(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "", "950000")) // the price could not be read on this copy
	f := assertHeldOut(t, run(purchaseWith(a, b)), "a", "b")
	if !strings.Contains(f.Summary, "not shown") {
		t.Errorf("a missing figure is not described as missing: %s", f.Summary)
	}
	// A figure missing from both copies does not differ.
	c := copyOf("c", "INV-2", rebar(1, "100", "", ""))
	d := copyOf("d", "INV-2", rebar(1, "100", "", ""))
	if !sameInvoiceData(c, d) {
		t.Errorf("two copies that both lack a figure were called different")
	}
}

func TestConflictingCopiesGiveTheSameResultInAnyDocumentOrder(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9900", "990000"))
	c := copyOf("c", "INV-1", rebar(1, "100", "9500", "950000")) // agrees with a, disagrees with b
	perms := [][]Doc{{a, b, c}, {a, c, b}, {b, a, c}, {b, c, a}, {c, a, b}, {c, b, a}}

	type outcome struct {
		summary, fingerprint, priority string
		held                           string
		evidence                       int
	}
	var first outcome
	for n, p := range perms {
		r := run(purchaseWith(p...))
		f := assertHeldOut(t, r, "a", "b", "c") // all three held: nothing says which price is right
		var ids []string
		for _, h := range r.Excluded {
			ids = append(ids, h.DocumentID)
		}
		sort.Strings(ids)
		got := outcome{f.Summary, f.Fingerprint, f.Priority, strings.Join(ids, ","), len(f.Evidence)}
		if n == 0 {
			first = got
		} else if got != first {
			t.Errorf("order %d changed the result:\n got  %+v\n want %+v", n, got, first)
		}
	}
}

func TestEquivalentCopiesGiveTheSameResultInAnyDocumentOrder(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9500", "950000"))
	c := copyOf("c", "INV-1", rebar(1, "100", "9500", "950000"))
	var summary string
	for n, p := range [][]Doc{{a, b, c}, {c, b, a}, {b, c, a}} {
		r := run(purchaseWith(p...))
		dups := findingsOfKind(r, PossibleDuplicate)
		if len(dups) != 1 || isConflict(dups[0]) || len(dups[0].Evidence) != 3 {
			t.Fatalf("order %d: %+v", n, dups)
		}
		if row := rowFor(r, "rebar"); row == nil || !eq(row.Invoiced, rat("100")) {
			t.Errorf("order %d: invoiced = %+v", n, row)
		}
		if n == 0 {
			summary = dups[0].Summary
		} else if dups[0].Summary != summary {
			t.Errorf("order %d changed the summary: %q vs %q", n, dups[0].Summary, summary)
		}
	}
}

func TestUnrelatedInvoiceNumbersAndInvoicesWithNoNumberBehaveAsBefore(t *testing.T) {
	// Different numbers are different invoices: both are counted, and nothing is said about duplicates.
	r := run(purchaseWith(
		copyOf("a", "INV-1", rebar(1, "60", "9500", "570000")),
		copyOf("b", "INV-2", rebar(1, "40", "9500", "380000")),
	))
	if row := rowFor(r, "rebar"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("two different invoices: invoiced = %+v, want 100", row)
	}
	if len(findingsOfKind(r, PossibleDuplicate)) != 0 || len(r.Excluded) != 0 {
		t.Errorf("unrelated invoices were treated as copies: %v %+v", kinds(r), r.Excluded)
	}
	// Invoices that show no number cannot be told to be copies, so both count, as before.
	r = run(purchaseWith(
		copyOf("c", "", rebar(1, "50", "9500", "475000")),
		copyOf("d", "", rebar(1, "50", "9500", "475000")),
	))
	if row := rowFor(r, "rebar"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("invoices with no number: invoiced = %+v, want 100", row)
	}
	if len(findingsOfKind(r, PossibleDuplicate)) != 0 {
		t.Errorf("invoices with no number were called duplicates")
	}
	// The same number written differently is still the same number.
	r = run(purchaseWith(
		copyOf("e", "INV-2026/3380", rebar(1, "100", "9500", "950000")),
		copyOf("f", "inv 2026 3380", rebar(1, "100", "9500", "950000")),
	))
	if dups := findingsOfKind(r, PossibleDuplicate); len(dups) != 1 || isConflict(dups[0]) {
		t.Errorf("the same number written two ways: %+v", dups)
	}
}

func TestAnUnresolvedConflictBlocksOnlyTheInvoiceNotTheOtherDocuments(t *testing.T) {
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9900", "990000"))
	r := run(purchaseWith(a, b))
	row := rowFor(r, "rebar")
	if row == nil || !eq(row.Ordered, rat("100")) || !eq(row.Dispatched, rat("100")) || !eq(row.Received, rat("100")) {
		t.Errorf("the other documents' figures changed: %+v", row)
	}
	if len(r.Waiting) != 0 {
		t.Errorf("a confirmed document was listed as waiting for confirmation: %+v", r.Waiting)
	}
}

func TestOnceThePersonCorrectsACopyTheInvoiceCountsAgain(t *testing.T) {
	// The existing workflow: the person fixes the misread figure on the review page and confirms again.
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9900", "950000"))
	assertHeldOut(t, run(purchaseWith(a, b)), "a", "b")

	b.Items[0].UnitPrice = rat("9500")
	r := run(purchaseWith(a, b))
	dups := findingsOfKind(r, PossibleDuplicate)
	if len(dups) != 1 || isConflict(dups[0]) {
		t.Fatalf("after the correction: %+v", dups)
	}
	if row := rowFor(r, "rebar"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("after the correction invoiced = %+v, want 100", row)
	}
	if len(r.Excluded) != 0 {
		t.Errorf("still held out: %+v", r.Excluded)
	}
}

func TestTheConflictFindingHasItsOwnFingerprint(t *testing.T) {
	// A person's decision on harmless duplicates must not silently cover a later conflict.
	same := findingsOfKind(run(purchaseWith(
		copyOf("a", "INV-1", rebar(1, "100", "9500", "950000")), copyOf("b", "INV-1", rebar(1, "100", "9500", "950000")))), PossibleDuplicate)[0]
	conflict := findingsOfKind(run(purchaseWith(
		copyOf("a", "INV-1", rebar(1, "100", "9500", "950000")), copyOf("b", "INV-1", rebar(1, "100", "9900", "950000")))), PossibleDuplicate)[0]
	if same.Fingerprint == conflict.Fingerprint {
		t.Errorf("both share the fingerprint %q", same.Fingerprint)
	}
}

func TestHeldOutInvoicesAreNeitherPresentNorMissing(t *testing.T) {
	// Two copies of one invoice number that disagree, and nothing else in the purchase. Neither copy is
	// counted, so the purchase must not say "there is an invoice but no receiving report / purchase
	// order": the conflict finding is the one thing to say about them.
	a := copyOf("a", "INV-1", rebar(1, "100", "9500", "950000"))
	b := copyOf("b", "INV-1", rebar(1, "100", "9900", "950000"))
	r := run([]Doc{a, b})
	if got := findingsOfKind(r, MissingDocument); len(got) != 0 {
		t.Errorf("held-out invoices produced missing-document findings: %+v", got)
	}
	if len(findingsOfKind(r, PossibleDuplicate)) != 1 {
		t.Errorf("the conflict finding is gone: %v", kinds(r))
	}

	// With a delivery note and receiving report, held-out invoices are not "no invoice yet" either:
	// an invoice has arrived, it is just not counted.
	r = run(purchaseWith(a, b))
	if got := findingsOfKind(r, MissingDocument); len(got) != 0 {
		t.Errorf("held-out invoices were reported as a missing invoice: %+v", got)
	}

	// Control: a single, counted invoice on its own still gets both findings, and none gets "no invoice".
	r = run([]Doc{copyOf("c", "INV-2", rebar(1, "100", "9500", "950000"))})
	if got := findingsOfKind(r, MissingDocument); len(got) != 2 {
		t.Errorf("a lone invoice should still report a missing receiving report and purchase order: %+v", got)
	}
	// Control: the same purchase without any invoice still says the invoice has not arrived.
	r = run(purchaseWith())
	if got := findingsOfKind(r, MissingDocument); len(got) != 1 || !strings.Contains(got[0].Summary, "no invoice") {
		t.Errorf("no invoice at all should still be reported: %+v", got)
	}
}
