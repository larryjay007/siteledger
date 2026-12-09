package reconcile

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---- fixtures ----

func rat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic("bad number in test: " + s)
	}
	return r
}

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// item builds a row; id and excerpt are made up from the description so evidence is traceable.
func item(desc, unit, qty string) Item {
	return Item{ID: "row:" + desc + ":" + qty, Description: desc, Unit: unit, Quantity: rat(qty), Page: 1, Excerpt: desc + " " + qty}
}

func doc(id, typ, ref string, items ...Item) Doc {
	return Doc{ID: id, Filename: id + ".pdf", Type: typ, Reference: ref, Verified: true, Items: items}
}

const (
	po  = "purchase_order"
	dn  = "delivery_note"
	grn = "receiving_report"
	inv = "invoice"
)

// The scenarios come from the committed manifest, so the reconciler is held to the same
// answer key the product is demonstrated with.
type manifest struct {
	Scenarios []struct {
		ID        string `json:"id"`
		Documents []struct {
			File      string `json:"file"`
			Type      string `json:"type"`
			Reference string `json:"reference"`
			Lines     []struct {
				Description string  `json:"description"`
				Quantity    float64 `json:"quantity"`
				Unit        string  `json:"unit"`
			} `json:"lines"`
		} `json:"documents"`
		Expected struct {
			Outstanding []struct {
				Scheduled string `json:"scheduled"`
			} `json:"outstanding"`
		} `json:"expected"`
	} `json:"scenarios"`
}

// scenario builds one scenario's documents, all verified. Scenario E also gets its two
// copies of the invoice. The scheduled date of scenario C goes on its delivery note.
func scenario(t *testing.T, id string) []Doc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "samples", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, sc := range m.Scenarios {
		if sc.ID != id {
			continue
		}
		var docs []Doc
		for _, d := range sc.Documents {
			typ := d.Type
			if typ == "dispatch_note" {
				typ = dn
			}
			x := Doc{ID: id + "/" + d.File, Filename: d.File, Type: typ, Reference: d.Reference, Verified: true}
			for _, l := range d.Lines {
				q := new(big.Rat).SetFloat64(l.Quantity)
				x.Items = append(x.Items, Item{ID: x.ID + ":" + l.Description, Description: l.Description, Unit: l.Unit, Quantity: q, Page: 1, Excerpt: l.Description})
			}
			if typ == dn && len(sc.Expected.Outstanding) > 0 {
				x.Scheduled, _ = time.Parse("2006-01-02", sc.Expected.Outstanding[0].Scheduled)
			}
			docs = append(docs, x)
		}
		if id == "E" {
			for _, d := range docs {
				if d.Type == inv {
					a, b := d, d
					a.ID, a.Filename = "E/05-invoice-identical-copy.pdf", "05-invoice-identical-copy.pdf"
					b.ID, b.Filename = "E/06-invoice-resaved-copy.pdf", "06-invoice-resaved-copy.pdf"
					docs = append(docs, a, b)
					break
				}
			}
		}
		return docs
	}
	t.Fatalf("no scenario %s", id)
	return nil
}

func run(docs []Doc) Result { return Reconcile("po:TEST", "PO-TEST", docs) }

func kinds(r Result) []string {
	var k []string
	for _, f := range r.Findings {
		k = append(k, f.Kind)
	}
	return k
}

func rowFor(r Result, word string) *Row {
	for i := range r.Rows {
		if strings.Contains(strings.ToLower(r.Rows[i].Material), word) {
			return &r.Rows[i]
		}
	}
	return nil
}

func eq(a, b *big.Rat) bool { return a != nil && b != nil && a.Cmp(b) == 0 }

// ---- the five scenarios ----

func TestScenarioANormalTransactionHasNothingToReview(t *testing.T) {
	r := run(scenario(t, "A"))
	if len(r.Findings) != 0 || len(r.Outstanding) != 0 || len(r.Questions) != 0 {
		t.Fatalf("a normal transaction produced %+v", r)
	}
	rebar := rowFor(r, "reinforcement")
	if rebar == nil || !eq(rebar.Ordered, rat("100")) || !eq(rebar.Dispatched, rat("100")) || !eq(rebar.Received, rat("100")) || !eq(rebar.Invoiced, rat("100")) {
		t.Errorf("rebar row = %+v", rebar)
	}
	if wire := rowFor(r, "wire"); wire == nil || !eq(wire.Invoiced, rat("4")) || !eq(wire.Received, rat("4")) {
		t.Errorf("wire row = %+v", wire)
	}
}

func TestScenarioBQuantityDifferenceIsOneFindingOfEightLengths(t *testing.T) {
	r := run(scenario(t, "B"))
	if len(r.Findings) != 1 {
		t.Fatalf("got %d findings %v, want exactly 1", len(r.Findings), kinds(r))
	}
	f := r.Findings[0]
	if f.Kind != "quantity_mismatch" || f.Priority != "high" || f.Unit != "lengths" {
		t.Errorf("finding = %+v", f)
	}
	if !eq(f.Expected, rat("92")) || !eq(f.Actual, rat("100")) || !eq(f.Difference, rat("8")) {
		t.Errorf("expected/actual/difference = %v / %v / %v, want 92 / 100 / 8", f.Expected, f.Actual, f.Difference)
	}
	if len(r.Outstanding) != 0 {
		t.Errorf("the 8 lengths were invoiced, so they are not 'outstanding': %+v", r.Outstanding)
	}
	// The evidence names the documents that disagree and the figures they print.
	ids := map[string]bool{}
	for _, e := range f.Evidence {
		ids[e.DocumentID] = true
		if e.Excerpt == "" || e.Page == 0 {
			t.Errorf("evidence without its page and text: %+v", e)
		}
	}
	if !ids["B/03-site-receiving-report.pdf"] || !ids["B/04-invoice.pdf"] {
		t.Errorf("evidence should include the receiving report and the invoice: %v", ids)
	}
}

func TestScenarioCPartialDeliveryIsOutstandingNotAShortage(t *testing.T) {
	r := run(scenario(t, "C"))
	if len(r.Findings) != 0 {
		t.Fatalf("a scheduled balance is not a discrepancy, got %v", kinds(r))
	}
	if len(r.Outstanding) != 1 {
		t.Fatalf("outstanding = %+v", r.Outstanding)
	}
	o := r.Outstanding[0]
	if !eq(o.Quantity, rat("40")) || o.Unit != "lengths" || !o.Scheduled.Equal(day(2026, 12, 18)) {
		t.Errorf("outstanding = %+v, want 40 lengths scheduled for 18 Dec 2026", o)
	}
}

func TestScenarioDInvoiceOnceConfirmedReconcilesLikeAnyOther(t *testing.T) {
	r := run(scenario(t, "D"))
	if len(r.Findings) != 0 {
		t.Errorf("findings = %v", kinds(r))
	}
	if row := rowFor(r, "reinforcement"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("row = %+v", row)
	}
}

func TestScenarioEDuplicateInvoiceIsFlaggedAndCountedOnce(t *testing.T) {
	r := run(scenario(t, "E"))
	if len(r.Findings) != 1 || r.Findings[0].Kind != "possible_duplicate" {
		t.Fatalf("findings = %v, want one possible_duplicate", kinds(r))
	}
	f := r.Findings[0]
	if len(f.Evidence) != 3 {
		t.Errorf("evidence should name all three copies: %+v", f.Evidence)
	}
	if !strings.Contains(f.Summary, "INV-2026-3380") || !strings.Contains(f.Summary, "once") {
		t.Errorf("summary = %q", f.Summary)
	}
	// Counted once: 100 invoiced, not 300, so no quantity difference.
	if row := rowFor(r, "reinforcement"); row == nil || !eq(row.Invoiced, rat("100")) {
		t.Errorf("invoiced = %v, want 100 (counted once)", row)
	}
}

// ---- the rules ----

func TestOnlyConfirmedDocumentsAreUsed(t *testing.T) {
	docs := scenario(t, "B")
	for i := range docs {
		if docs[i].Type == inv {
			docs[i].Verified = false // the invoice has not been confirmed by a person
		}
	}
	r := run(docs)
	// The delivery note (100 dispatched) against the receiving report (92 received) is still a
	// real difference. What must not appear is anything built from the unconfirmed invoice.
	for _, f := range r.Findings {
		for _, e := range f.Evidence {
			if e.DocumentID == "B/04-invoice.pdf" {
				t.Errorf("an unconfirmed invoice was used as evidence: %+v", f)
			}
		}
		if strings.Contains(f.Fingerprint, "invoiced-vs-received") {
			t.Errorf("an unconfirmed invoice produced an invoiced-vs-received finding: %+v", f)
		}
	}
	if len(r.Waiting) != 1 || r.Waiting[0].DocumentID != "B/04-invoice.pdf" {
		t.Errorf("waiting = %+v, want the invoice listed as awaiting confirmation", r.Waiting)
	}
	if row := rowFor(r, "reinforcement"); row == nil || row.Invoiced != nil {
		t.Errorf("an unconfirmed document contributed to the totals: %+v", row)
	}
	// And it is not reported as a missing document: it is there, just not confirmed.
	for _, f := range r.Findings {
		if f.Kind == "missing_document" {
			t.Errorf("a document waiting for confirmation was called missing: %+v", f)
		}
	}
}

func TestSeveralDeliveriesAndReportsAreSummed(t *testing.T) {
	bar := "12mm rebar, 12m"
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("dn1", dn, "DN-1", item(bar, "lengths", "60")),
		doc("dn2", dn, "DN-2", item(bar, "lengths", "40")),
		doc("g1", grn, "G-1", item(bar, "lengths", "60")),
		doc("g2", grn, "G-2", item(bar, "lengths", "40")),
		doc("i1", inv, "I-1", item(bar, "lengths", "100")),
	})
	row := rowFor(r, "rebar")
	if row == nil || !eq(row.Ordered, rat("100")) || !eq(row.Dispatched, rat("100")) || !eq(row.Received, rat("100")) || !eq(row.Invoiced, rat("100")) {
		t.Fatalf("row = %+v", row)
	}
	if len(r.Findings) != 0 || len(r.Outstanding) != 0 {
		t.Errorf("findings %v, outstanding %+v", kinds(r), r.Outstanding)
	}
}

func TestArithmeticIsExact(t *testing.T) {
	// In float64, 0.1 + 0.2 is 0.30000000000000004: a tool that sums with floats would call
	// 0.3 "different". Exact fractions must not.
	sand := "washed sand"
	r := run([]Doc{
		doc("po", po, "PO-1", item(sand, "tonnes", "0.3")),
		doc("g1", grn, "G-1", item(sand, "tonnes", "0.1")),
		doc("g2", grn, "G-2", item(sand, "tonnes", "0.2")),
		doc("i1", inv, "I-1", item(sand, "tonnes", "0.3")),
	})
	if len(r.Findings) != 0 {
		t.Errorf("0.1 + 0.2 was not treated as 0.3: %+v", r.Findings)
	}
	if row := rowFor(r, "sand"); row == nil || !eq(row.Received, rat("3/10")) {
		t.Errorf("received = %v, want exactly 3/10", row)
	}
}

func TestOverDeliveryAndInvoicingLessThanReceivedAreLowPriority(t *testing.T) {
	bar := "12mm rebar, 12m"
	over := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "110")),
		doc("i", inv, "I-1", item(bar, "lengths", "110")),
	})
	if len(over.Findings) != 1 || over.Findings[0].Priority != "low" || !eq(over.Findings[0].Difference, rat("10")) {
		t.Errorf("over-delivery findings = %+v", over.Findings)
	}
	under := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", item(bar, "lengths", "90")),
	})
	if len(under.Findings) != 1 || under.Findings[0].Priority == "high" || !eq(under.Findings[0].Difference, rat("10")) {
		t.Errorf("under-invoicing findings = %+v", under.Findings)
	}
}

func TestSiteCountedFewerThanDispatchedIsFlaggedEvenIfInvoicedAsReceived(t *testing.T) {
	bar := "12mm rebar, 12m"
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("dn", dn, "DN-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "92")),
		doc("i", inv, "I-1", item(bar, "lengths", "92")),
	})
	if len(r.Findings) != 1 || r.Findings[0].Kind != "quantity_mismatch" || !eq(r.Findings[0].Difference, rat("8")) {
		t.Fatalf("findings = %+v", r.Findings)
	}
	if !eq(r.Findings[0].Expected, rat("100")) || !eq(r.Findings[0].Actual, rat("92")) {
		t.Errorf("expected/actual = %v / %v, want dispatched 100 / received 92", r.Findings[0].Expected, r.Findings[0].Actual)
	}
}

func TestAnUnknownScheduleIsUnableToDetermineNotAShortage(t *testing.T) {
	bar := "12mm rebar, 12m"
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("dn", dn, "DN-1", item(bar, "lengths", "60")),
		doc("g", grn, "G-1", item(bar, "lengths", "60")),
		doc("i", inv, "I-1", item(bar, "lengths", "60")),
	})
	if len(r.Findings) != 0 {
		t.Errorf("findings = %v: nothing says 40 are lost", kinds(r))
	}
	if len(r.Outstanding) != 1 || !eq(r.Outstanding[0].Quantity, rat("40")) || !r.Outstanding[0].Scheduled.IsZero() {
		t.Errorf("outstanding = %+v, want 40 with no known date", r.Outstanding)
	}
}

func TestMissingDocumentsAreSaidInPlainWords(t *testing.T) {
	bar := "12mm rebar, 12m"
	noReceiving := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", item(bar, "lengths", "100")),
	})
	var got string
	for _, f := range noReceiving.Findings {
		if f.Kind == "missing_document" {
			got += f.Summary + " | " + f.Priority + "\n"
		}
	}
	if !strings.Contains(got, "receiving report") || !strings.Contains(got, "medium") {
		t.Errorf("an invoice with nothing recording the delivery: %q", got)
	}

	noInvoice := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
	})
	got = ""
	for _, f := range noInvoice.Findings {
		got += f.Kind + ":" + f.Summary + "|" + f.Priority + "\n"
	}
	if !strings.Contains(got, "missing_document") || !strings.Contains(got, "invoice") || !strings.Contains(got, "low") {
		t.Errorf("a delivered purchase with no invoice yet: %q", got)
	}
}

func TestUnitsThatCannotBeComparedAreAQuestionNotANumber(t *testing.T) {
	r := run([]Doc{
		doc("po", po, "PO-1", item("binding wire 25kg", "rolls", "4")),
		doc("g", grn, "G-1", item("binding wire 25kg", "kg", "100")),
		doc("i", inv, "I-1", item("binding wire 25kg", "rolls", "4")),
	})
	for _, f := range r.Findings {
		if f.Kind == "quantity_mismatch" {
			t.Errorf("rolls were compared with kg: %+v", f)
		}
	}
	if len(r.Questions) == 0 || !strings.Contains(strings.Join(r.Questions, " "), "unit") {
		t.Errorf("questions = %v, want one about the units", r.Questions)
	}
}

func TestAMaterialRowThatCouldBeTwoThingsIsAskedNotGuessed(t *testing.T) {
	r := run([]Doc{
		doc("po", po, "PO-1", item("binding wire 25kg", "rolls", "4"), item("binding wire 50kg", "rolls", "2")),
		doc("i", inv, "I-1", item("binding wire", "rolls", "4")),
	})
	if len(r.Questions) == 0 || !strings.Contains(strings.Join(r.Questions, " "), "binding wire") {
		t.Fatalf("questions = %v, want one about the ambiguous row", r.Questions)
	}
	for _, row := range r.Rows {
		if row.Invoiced != nil {
			t.Errorf("an ambiguous row was assigned to a material anyway: %+v", row)
		}
	}
}

func TestPriceDifferenceBetweenOrderAndInvoice(t *testing.T) {
	bar := "12mm rebar, 12m"
	withPrice := func(q, price string) Item { i := item(bar, "lengths", q); i.UnitPrice = rat(price); return i }
	r := run([]Doc{
		doc("po", po, "PO-1", withPrice("100", "9500")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", withPrice("100", "9800")),
	})
	if len(r.Findings) != 1 || r.Findings[0].Kind != "price_mismatch" || !eq(r.Findings[0].Difference, rat("300")) ||
		!eq(r.Findings[0].Expected, rat("9500")) || !eq(r.Findings[0].Actual, rat("9800")) {
		t.Fatalf("findings = %+v", r.Findings)
	}
	same := run([]Doc{
		doc("po", po, "PO-1", withPrice("100", "9500")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", withPrice("100", "9500.00")),
	})
	if len(same.Findings) != 0 {
		t.Errorf("9500 and 9500.00 are the same price: %+v", same.Findings)
	}
	// A price that is not printed is not compared.
	none := run([]Doc{
		doc("po", po, "PO-1", withPrice("100", "9500")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", item(bar, "lengths", "100")),
	})
	if len(none.Findings) != 0 {
		t.Errorf("a missing price was compared: %+v", none.Findings)
	}
}

func TestWordingNeverAccusesAnyone(t *testing.T) {
	var all []Result
	for _, id := range []string{"A", "B", "C", "D", "E"} {
		all = append(all, run(scenario(t, id)))
	}
	for _, r := range all {
		for _, f := range r.Findings {
			s := strings.ToLower(f.Summary)
			for _, bad := range []string{"fraud", "theft", "stole", "steal", "cheat", "lying", "criminal"} {
				if strings.Contains(s, bad) {
					t.Errorf("accusatory wording %q in %q", bad, f.Summary)
				}
			}
			if f.Kind == "quantity_mismatch" && !strings.Contains(s, "needs review") {
				t.Errorf("a difference should say it needs review: %q", f.Summary)
			}
		}
	}
}

func TestFingerprintsAreStableAndDistinct(t *testing.T) {
	a, b := run(scenario(t, "B")), run(scenario(t, "B"))
	if len(a.Findings) != 1 || a.Findings[0].Fingerprint == "" || a.Findings[0].Fingerprint != b.Findings[0].Fingerprint {
		t.Errorf("fingerprints differ between identical runs: %q vs %q", a.Findings[0].Fingerprint, b.Findings[0].Fingerprint)
	}
	e := run(scenario(t, "E"))
	if e.Findings[0].Fingerprint == a.Findings[0].Fingerprint {
		t.Error("different findings share a fingerprint")
	}
}

func TestMissingQuantityStaysMissing(t *testing.T) {
	bar := "12mm rebar, 12m"
	unreadable := Item{ID: "x", Description: bar, Unit: "lengths", Page: 1, Excerpt: bar + " ?"}
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", unreadable),
	})
	for _, f := range r.Findings {
		if f.Kind == "quantity_mismatch" {
			t.Errorf("a quantity that could not be read was treated as zero: %+v", f)
		}
	}
	if len(r.Questions) == 0 {
		t.Error("an unreadable quantity should be raised as a question")
	}
}

// The date a balance is promised for is a figure like any other: a person must be able to see which
// document said it, on which page, in which words. When several documents give a date, the latest one
// is the one used, and it is the one shown.
func TestTheDateAPromisedBalanceIsDueNamesTheDocumentAndWordsItCameFrom(t *testing.T) {
	bar := "12mm rebar, 12m"
	note := doc("dn", dn, "DN-1", item(bar, "lengths", "60"))
	note.Scheduled, note.ScheduledPage, note.ScheduledExcerpt = day(2026, 12, 18), 1, "Part delivery. Balance of 40 lengths to follow on 18 Dec 2026."
	earlier := doc("po", po, "PO-1", item(bar, "lengths", "100"))
	earlier.Scheduled, earlier.ScheduledPage, earlier.ScheduledExcerpt = day(2026, 12, 8), 1, "Expected 08 Dec 2026"
	r := run([]Doc{
		earlier, note,
		doc("g", grn, "G-1", item(bar, "lengths", "60")),
		doc("i", inv, "I-1", item(bar, "lengths", "60")),
	})
	if len(r.Outstanding) != 1 {
		t.Fatalf("outstanding = %+v", r.Outstanding)
	}
	o := r.Outstanding[0]
	if !o.Scheduled.Equal(day(2026, 12, 18)) {
		t.Fatalf("scheduled = %v, want the latest date, 18 Dec 2026", o.Scheduled)
	}
	f := o.ScheduledFrom
	if f == nil || f.DocumentID != "dn" || f.Filename != "dn.pdf" || f.Page != 1 || f.Excerpt != note.ScheduledExcerpt || f.Value != "2026-12-18" {
		t.Errorf("source of the date = %+v, want the delivery note, page 1, its words and 2026-12-18", f)
	}
}

func TestABalanceWithNoDateHasNoSourceForOne(t *testing.T) {
	bar := "12mm rebar, 12m"
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "60")),
	})
	if len(r.Outstanding) != 1 || r.Outstanding[0].ScheduledFrom != nil || !r.Outstanding[0].Scheduled.IsZero() {
		t.Errorf("outstanding = %+v, want 40 with neither a date nor a source for one", r.Outstanding)
	}
}

// ---- what a quantity difference comes to in money ----

// B: 100 invoiced, 92 recorded as received, the invoice prices the bar at 9,500.00. The 8 lengths come to
// 76,000.00, worked out by the program from the printed price, with the invoice named so it can be checked.
func TestAnInvoicedButNotReceivedQuantityComesToTheInvoicesPrice(t *testing.T) {
	docs := scenario(t, "B")
	for i := range docs {
		if docs[i].Type == inv {
			docs[i].Items[0].UnitPrice = rat("9500") // the sample invoice prints 9,500.00 for the bar
		}
	}
	r := run(docs)
	if len(r.Findings) != 1 || r.Findings[0].Kind != QuantityMismatch {
		t.Fatalf("findings = %v", kinds(r))
	}
	a := r.Findings[0].AtStake
	if a == nil {
		t.Fatal("the finding should say what the difference comes to")
	}
	if !eq(a.UnitPrice, rat("9500")) || !eq(a.Amount, rat("76000")) {
		t.Errorf("at stake = %v at %v, want 76000 at 9500", a.Amount, a.UnitPrice)
	}
	if a.DocumentID != "B/04-invoice.pdf" || a.Filename != "04-invoice.pdf" || a.Page != 1 {
		t.Errorf("the price should name the invoice and its page: %+v", a)
	}
}

func TestTheAmountAtStakeIsExactNotRounded(t *testing.T) {
	bar := "12mm rebar, 12m"
	price := func(it Item, p string) Item { it.UnitPrice = rat(p); return it }
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", price(item(bar, "lengths", "100.3"), "9.5")),
	})
	var a *AtStake
	for _, f := range r.Findings {
		if f.Kind == QuantityMismatch {
			a = f.AtStake
		}
	}
	if a == nil || !eq(a.Amount, rat("2.85")) {
		t.Errorf("0.3 at 9.5 must be exactly 2.85, got %+v", a)
	}
}

func TestNoAmountIsGivenWhenThePriceIsNotOneClearFigure(t *testing.T) {
	bar := "12mm rebar, 12m"
	price := func(it Item, p string) Item {
		if p != "" {
			it.UnitPrice = rat(p)
		}
		return it
	}
	atStake := func(r Result) *AtStake {
		for _, f := range r.Findings {
			if f.Kind == QuantityMismatch {
				return f.AtStake
			}
		}
		t.Fatalf("no quantity finding in %v", kinds(r))
		return nil
	}
	base := func(invoices ...Doc) []Doc {
		return append([]Doc{doc("po", po, "PO-1", item(bar, "lengths", "100")), doc("g", grn, "G-1", item(bar, "lengths", "92"))}, invoices...)
	}
	// The invoice prints no unit price.
	if a := atStake(run(base(doc("i", inv, "I-1", price(item(bar, "lengths", "100"), ""))))); a != nil {
		t.Errorf("no price printed, yet an amount was given: %+v", a)
	}
	// Two invoices for the purchase give different prices: there is no single price to use.
	two := base(doc("i1", inv, "I-1", price(item(bar, "lengths", "60"), "9500")), doc("i2", inv, "I-2", price(item(bar, "lengths", "40"), "9600")))
	if a := atStake(run(two)); a != nil {
		t.Errorf("two different prices, yet an amount was given: %+v", a)
	}
	// Two invoices at the same price are one price.
	same := base(doc("i1", inv, "I-1", price(item(bar, "lengths", "60"), "9500")), doc("i2", inv, "I-2", price(item(bar, "lengths", "40"), "9500")))
	if a := atStake(run(same)); a == nil || !eq(a.Amount, rat("76000")) {
		t.Errorf("the same price twice is one price: %+v", a)
	}
}

// An amount is only for what was billed and not recorded as received. Other findings carry none.
func TestOnlyWhatWasBilledButNotReceivedCarriesAnAmount(t *testing.T) {
	bar := "12mm rebar, 12m"
	price := func(it Item) Item { it.UnitPrice = rat("9500"); return it }
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item(bar, "lengths", "100")),
		doc("i", inv, "I-1", price(item(bar, "lengths", "92"))), // billed for less than was received
	})
	for _, f := range r.Findings {
		if f.AtStake != nil {
			t.Errorf("%s carries an amount, but nothing was billed that was not received: %+v", f.Kind, f.AtStake)
		}
	}
}

// Only the invoice's own price is used. A purchase order may quote a different price; that is not the
// price billed, and it neither replaces the invoice's price nor makes it unclear.
func TestOnlyTheInvoicesPriceIsUsedNotThePurchaseOrders(t *testing.T) {
	bar := "12mm rebar, 12m"
	price := func(it Item, p string) Item { it.UnitPrice = rat(p); return it }
	find := func(r Result) *AtStake {
		for _, f := range r.Findings {
			if f.Kind == QuantityMismatch {
				return f.AtStake
			}
		}
		t.Fatalf("no quantity finding in %v", kinds(r))
		return nil
	}
	// The order quotes 9,000; the invoice bills 9,500. The 8 lengths come to 76,000, not 72,000.
	r := run([]Doc{
		doc("po", po, "PO-1", price(item(bar, "lengths", "100"), "9000")),
		doc("g", grn, "G-1", item(bar, "lengths", "92")),
		doc("i", inv, "I-1", price(item(bar, "lengths", "100"), "9500")),
	})
	if a := find(r); a == nil || !eq(a.Amount, rat("76000")) || a.Filename != "i.pdf" && a.DocumentID != "i" {
		t.Errorf("the invoice's price should be used: %+v", a)
	}
	// An order price alone, with the invoice printing none, is no basis for an amount.
	r = run([]Doc{
		doc("po", po, "PO-1", price(item(bar, "lengths", "100"), "9000")),
		doc("g", grn, "G-1", item(bar, "lengths", "92")),
		doc("i", inv, "I-1", item(bar, "lengths", "100")),
	})
	if a := find(r); a != nil {
		t.Errorf("the order's price must not stand in for the invoice's: %+v", a)
	}
}

// ---- the wordings behind one material ----

// When documents word a material differently and the program still put them together, the row says so:
// which words each document used, so a person can disagree.
func TestAMaterialWordedDifferentlyListsEachWordingAndWhereItWasUsed(t *testing.T) {
	spec := func(it Item, s string) Item { it.Specification = s; return it }
	r := run([]Doc{
		doc("po", po, "PO-1", spec(item("12mm reinforcement bar (Y12), 12m lengths", "lengths", "100"), "12mm")),
		doc("g", grn, "G-1", spec(item("Y12 rebar 12m", "lengths", "100"), "12mm")),
		doc("i", inv, "I-1", spec(item("Y12 REBAR 12m", "lengths", "100"), "12mm")),
	})
	if len(r.Rows) != 1 {
		t.Fatalf("rows = %d, want one material: %v", len(r.Rows), r.Questions)
	}
	w := r.Rows[0].Wordings
	if len(w) != 2 {
		t.Fatalf("wordings = %+v, want two distinct wordings", w)
	}
	if w[0].Description != "12mm reinforcement bar (Y12), 12m lengths" || len(w[0].Sources) != 1 || w[0].Sources[0].Filename != "po.pdf" {
		t.Errorf("first wording = %+v", w[0])
	}
	// "Y12 rebar 12m" and "Y12 REBAR 12m" are the same words in different capitals: one wording, two documents.
	if w[1].Description != "Y12 rebar 12m" || len(w[1].Sources) != 2 || w[1].Sources[0].Filename != "g.pdf" || w[1].Sources[1].Filename != "i.pdf" || w[1].Sources[1].Page != 1 {
		t.Errorf("second wording = %+v", w[1])
	}
}

func TestAMaterialWordedTheSameEverywhereListsNoWordings(t *testing.T) {
	bar := "12mm rebar, 12m"
	r := run([]Doc{
		doc("po", po, "PO-1", item(bar, "lengths", "100")),
		doc("g", grn, "G-1", item("  12MM  Rebar,   12m ", "lengths", "100")), // capitals and spacing only
		doc("i", inv, "I-1", item(bar, "lengths", "100")),
	})
	if len(r.Rows) != 1 || len(r.Rows[0].Wordings) != 0 {
		t.Errorf("rows = %+v: nothing to explain when the words are the same", r.Rows)
	}
}

// The same description with a specification on one document and none on the other is two wordings (the
// specification is part of how the material was written), and is still one material.
func TestASpecificationStatedOnOnlyOneDocumentIsADifferentWording(t *testing.T) {
	stated := item("12mm rebar, 12m", "lengths", "100")
	stated.Specification = "BS 4449 Grade 500B"
	r := run([]Doc{
		doc("po", po, "PO-1", stated),
		doc("g", grn, "G-1", item("12mm rebar, 12m", "lengths", "100")),
	})
	if len(r.Rows) != 1 {
		t.Fatalf("rows = %d, want one material (questions: %v)", len(r.Rows), r.Questions)
	}
	if w := r.Rows[0].Wordings; len(w) != 2 || w[0].Specification != "BS 4449 Grade 500B" || w[1].Specification != "" {
		t.Errorf("wordings = %+v, want the specified and the unspecified wording", w)
	}
}
