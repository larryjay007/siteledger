package match

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The tests read the committed sample manifest, so the matcher is held to the same five
// scenarios the product is demonstrated with. All documents of all scenarios go into ONE
// pool: the same supplier, project and material appear in every scenario, which is the
// hard case. A matcher that only works on one scenario at a time proves little.

type manifest struct {
	Scenarios []struct {
		ID        string `json:"id"`
		Documents []struct {
			File      string            `json:"file"`
			Type      string            `json:"type"`
			Reference string            `json:"reference"`
			Date      string            `json:"date"`
			Supplier  string            `json:"supplier"`
			Project   string            `json:"project"`
			Mentions  map[string]string `json:"mentions"`
			Lines     []struct {
				Description string  `json:"description"`
				Quantity    float64 `json:"quantity"`
				Unit        string  `json:"unit"`
			} `json:"lines"`
		} `json:"documents"`
	} `json:"scenarios"`
}

// pool builds the Doc list. IDs are "A/04-invoice.pdf" so a failure names the document.
func pool(t *testing.T) []Doc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "samples", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var docs []Doc
	for _, sc := range m.Scenarios {
		for _, d := range sc.Documents {
			typ := d.Type
			if typ == "dispatch_note" {
				typ = "delivery_note"
			}
			date, err := time.Parse("2006-01-02", d.Date)
			if err != nil {
				t.Fatal(err)
			}
			doc := Doc{
				ID: sc.ID + "/" + d.File, Type: typ, Reference: d.Reference, Date: date,
				Supplier: d.Supplier, Project: d.Project,
				PORef: d.Mentions["purchase_order"], DNRef: d.Mentions["delivery_note"],
			}
			for _, l := range d.Lines {
				doc.Items = append(doc.Items, Item{Description: l.Description, Unit: l.Unit, Quantity: new(big.Rat).SetFloat64(l.Quantity)})
			}
			docs = append(docs, doc)
		}
	}
	return docs
}

// withCopies adds the two duplicate invoices of scenario E: same content, new IDs.
func withCopies(docs []Doc) []Doc {
	for _, d := range docs {
		if d.ID == "E/04-invoice.pdf" {
			a, b := d, d
			a.ID, b.ID = "E/05-invoice-identical-copy.pdf", "E/06-invoice-resaved-copy.pdf"
			docs = append(docs, a, b)
			break
		}
	}
	return docs
}

func groupOf(r Result, docID string) *Transaction {
	for i := range r.Transactions {
		for _, l := range r.Transactions[i].Links {
			if l.DocID == docID {
				return &r.Transactions[i]
			}
		}
	}
	return nil
}

func linkOf(tx *Transaction, docID string) Link {
	for _, l := range tx.Links {
		if l.DocID == docID {
			return l
		}
	}
	return Link{}
}

func TestEveryScenarioGroupsByItsExplicitReferences(t *testing.T) {
	r := Match(withCopies(pool(t)))

	// A, B, C each have four documents that name each other. E has the invoice three times.
	want := map[string]int{"A": 4, "B": 4, "C": 4, "D": 3, "E": 6}
	if len(r.Transactions) != len(want) {
		t.Fatalf("got %d transactions, want %d: %+v", len(r.Transactions), len(want), r.Transactions)
	}
	for sc, n := range want {
		tx := groupOf(r, sc+"/01-purchase-order.pdf")
		if tx == nil {
			t.Fatalf("scenario %s: the purchase order is in no transaction", sc)
		}
		if len(tx.Links) != n {
			t.Errorf("scenario %s: transaction has %d documents, want %d", sc, len(tx.Links), n)
		}
		for _, l := range tx.Links {
			if !strings.HasPrefix(l.DocID, sc+"/") {
				t.Errorf("scenario %s absorbed a document from another scenario: %s", sc, l.DocID)
			}
		}
	}
}

func TestExplicitLinksAreStrongAndSayWhy(t *testing.T) {
	r := Match(pool(t))
	tx := groupOf(r, "A/01-purchase-order.pdf")
	inv := linkOf(tx, "A/04-invoice.pdf")
	if inv.Strength != Strong || !inv.Explicit {
		t.Errorf("invoice link = %+v, want an explicit strong link", inv)
	}
	if len(inv.Reasons) == 0 || !strings.Contains(strings.Join(inv.Reasons, " "), "PO/LKP2/0142") {
		t.Errorf("the reason should name the purchase order it quotes: %v", inv.Reasons)
	}
}

func TestInvoiceWithoutReferencesIsLeftUnplacedAndSuggested(t *testing.T) {
	r := Match(withCopies(pool(t)))

	if len(r.Unplaced) != 1 || r.Unplaced[0] != "D/04-invoice.pdf" {
		t.Fatalf("unplaced = %v, want only the scenario D invoice", r.Unplaced)
	}
	if groupOf(r, "D/04-invoice.pdf") != nil {
		t.Error("an invoice with no references must not be merged into a transaction by itself")
	}
	if len(r.Suggestions) != 1 {
		t.Fatalf("got %d suggestions, want 1", len(r.Suggestions))
	}
	s := r.Suggestions[0]
	if s.DocID != "D/04-invoice.pdf" || len(s.Candidates) == 0 {
		t.Fatalf("suggestion = %+v", s)
	}
	best := s.Candidates[0]
	if best.TransactionKey != groupOf(r, "D/01-purchase-order.pdf").Key {
		t.Errorf("best candidate is %q, want scenario D's purchase", best.TransactionKey)
	}
	if best.Strength != Possible {
		t.Errorf("strength = %s, want possible: it must never be strong without a reference", best.Strength)
	}
	why := strings.Join(best.Reasons, " | ")
	for _, want := range []string{"supplier", "project", "material", "no invoice"} {
		if !strings.Contains(strings.ToLower(why), want) {
			t.Errorf("reasons should mention %q: %s", want, why)
		}
	}
	// The other scenarios have the same supplier, project and material. They may appear,
	// but never as a possible match.
	for _, c := range s.Candidates[1:] {
		if c.Strength == Possible || c.Strength == Strong {
			t.Errorf("a purchase that already has an invoice scored %s: %+v", c.Strength, c)
		}
	}
}

func TestNothingBesidesAnExplicitReferenceIsEverStrong(t *testing.T) {
	r := Match(withCopies(pool(t)))
	for _, s := range r.Suggestions {
		for _, c := range s.Candidates {
			if c.Strength == Strong {
				t.Errorf("%s -> %s is strong without an explicit reference", s.DocID, c.TransactionKey)
			}
		}
	}
}

func TestTwoEquallyGoodPurchasesAreBothOnlyWeak(t *testing.T) {
	// Two open purchases from the same supplier, same material, same quantity. The invoice
	// fits both; the matcher must not pick one and sound sure.
	po := func(id, ref string) Doc {
		return Doc{ID: id, Type: "purchase_order", Reference: ref, Supplier: "Okafor Steel Ltd", Project: "Lekki Phase 2",
			Date:  day(2026, 12, 1),
			Items: []Item{{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}}
	}
	inv := Doc{ID: "inv", Type: "invoice", Reference: "INV-1", Supplier: "OKAFOR STEEL LIMITED", Project: "Lekki Phase 2",
		Date:  day(2026, 12, 5),
		Items: []Item{{Description: "12mm reinforcement bar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}}

	r := Match([]Doc{po("po1", "PO-1"), po("po2", "PO-2"), inv})
	if len(r.Suggestions) != 1 || len(r.Suggestions[0].Candidates) != 2 {
		t.Fatalf("suggestions = %+v", r.Suggestions)
	}
	for _, c := range r.Suggestions[0].Candidates {
		if c.Strength != Weak {
			t.Errorf("%s is %s, want weak because another purchase fits just as well", c.TransactionKey, c.Strength)
		}
		if !strings.Contains(strings.Join(c.Reasons, " "), "another purchase") {
			t.Errorf("reasons should say another purchase fits: %v", c.Reasons)
		}
	}
}

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestConflictsAreFlaggedNotHidden(t *testing.T) {
	base := func() []Doc {
		return []Doc{
			{ID: "po", Type: "purchase_order", Reference: "PO-9", Supplier: "Okafor Steel Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 1),
				Items: []Item{{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}},
			{ID: "inv", Type: "invoice", Reference: "INV-9", PORef: "PO-9", Supplier: "Okafor Steel Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 5),
				Items: []Item{{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}},
		}
	}
	cases := map[string]struct {
		change func(d []Doc)
		reason string
	}{
		"different supplier": {func(d []Doc) { d[1].Supplier = "Dangote Cement Plc" }, "supplier"},
		"different project":  {func(d []Doc) { d[1].Project = "Abuja Estate" }, "project"},
		"dated before order": {func(d []Doc) { d[1].Date = day(2026, 11, 20) }, "before"},
	}
	for name, c := range cases {
		docs := base()
		c.change(docs)
		r := Match(docs)
		tx := groupOf(r, "po")
		if tx == nil || len(tx.Links) != 2 {
			t.Fatalf("%s: the explicit reference should still group them: %+v", name, r.Transactions)
		}
		l := linkOf(tx, "inv")
		if l.Strength != Conflicting {
			t.Errorf("%s: strength = %s, want conflicting", name, l.Strength)
		}
		if !strings.Contains(strings.ToLower(strings.Join(l.Reasons, " ")), c.reason) {
			t.Errorf("%s: reasons should mention %q: %v", name, c.reason, l.Reasons)
		}
	}
}

func TestReferencesCompareWithoutPunctuationOrCase(t *testing.T) {
	docs := []Doc{
		{ID: "po", Type: "purchase_order", Reference: "PO/LKP2/0142", Supplier: "X", Project: "P"},
		{ID: "dn", Type: "delivery_note", Reference: "DN-1", PORef: "po lkp2 0142", Supplier: "X", Project: "P"},
	}
	r := Match(docs)
	if len(r.Transactions) != 1 || len(r.Transactions[0].Links) != 2 {
		t.Errorf("'po lkp2 0142' should name PO/LKP2/0142: %+v", r.Transactions)
	}
}

func TestADocumentNamingAnOrderThatWasNotUploadedStillGroups(t *testing.T) {
	docs := []Doc{
		{ID: "dn", Type: "delivery_note", Reference: "DN-1", PORef: "PO-77", Supplier: "X", Project: "P"},
		{ID: "grn", Type: "receiving_report", Reference: "G-1", PORef: "PO-77", DNRef: "DN-1", Supplier: "X", Project: "P"},
	}
	r := Match(docs)
	if len(r.Transactions) != 1 || len(r.Transactions[0].Links) != 2 {
		t.Fatalf("both name PO-77, so they belong together even without the order: %+v", r.Transactions)
	}
	if len(r.Unplaced) != 0 {
		t.Errorf("unplaced = %v", r.Unplaced)
	}
}

func TestSupplierNamesThatDifferOnlyInTheCompanySuffix(t *testing.T) {
	same := [][2]string{
		{"Okafor Steel Limited", "Okafor Steel Ltd"},
		{"OKAFOR STEEL LIMITED", "Okafor Steel"},
		{"Okafor Steel Ltd.", "okafor steel limited"},
	}
	for _, p := range same {
		if !sameSupplier(p[0], p[1]) {
			t.Errorf("%q and %q should be the same supplier", p[0], p[1])
		}
	}
	if sameSupplier("Okafor Steel Ltd", "Dangote Cement Plc") {
		t.Error("different companies matched")
	}
	if sameSupplier("", "Okafor Steel") {
		t.Error("a missing name must not count as a match")
	}
}

func TestSameMaterialWrittenDifferently(t *testing.T) {
	same := [][2]string{
		{"12mm reinforcement bar (Y12), 12m lengths", "12mm rebar, 12m"},
		{"12mm reinforcement bar (Y12), 12m lengths", "Y12 bars, 12m"},
		{"12mm rebar, 12m", "12mm rebar (12 metre)"},
		{"Binding wire, 25kg roll", "Binding wire (25kg rolls)"},
		{"Binding wire, 25kg roll", "Binding wire 25kg"},
	}
	for _, p := range same {
		if s := materialSimilarity(p[0], p[1]); s < materialThreshold {
			t.Errorf("%q vs %q scored %.2f, want at least %.2f", p[0], p[1], s, materialThreshold)
		}
	}
	if s := materialSimilarity("12mm reinforcement bar, 12m", "Binding wire, 25kg roll"); s >= materialThreshold {
		t.Errorf("rebar and wire scored %.2f: different materials must not match", s)
	}
	if s := materialSimilarity("", "Binding wire"); s != 0 {
		t.Errorf("an empty description scored %.2f", s)
	}
}

// A conflicting link carries its contradictions on their own, so the reconciliation can say exactly what
// does not agree; a link with nothing wrong carries none.
func TestAConflictingLinkListsOnlyWhatContradicts(t *testing.T) {
	docs := []Doc{
		{ID: "po", Type: "purchase_order", Reference: "PO-9", Supplier: "Okafor Steel Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 1),
			Items: []Item{{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}},
		{ID: "inv", Type: "invoice", Reference: "INV-9", PORef: "PO-9", Supplier: "Northgate Cement Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 5),
			Items: []Item{{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}},
		{ID: "dn", Type: "delivery_note", Reference: "DN-9", PORef: "PO-9", Supplier: "Okafor Steel Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 3),
			Items: []Item{{Description: "12mm rebar, 12m", Unit: "lengths", Quantity: big.NewRat(100, 1)}}},
	}
	tx := groupOf(Match(docs), "po")
	inv, dn := linkOf(tx, "inv"), linkOf(tx, "dn")
	if inv.Strength != Conflicting || len(inv.Conflicts) != 1 || !strings.Contains(inv.Conflicts[0], "Northgate Cement Ltd") {
		t.Errorf("invoice link = %+v, want one conflict naming the other supplier", inv)
	}
	// The contradiction is also still among the reasons shown to a person, as before.
	if !strings.Contains(strings.Join(inv.Reasons, " "), inv.Conflicts[0]) {
		t.Errorf("the conflict is missing from the reasons: %v", inv.Reasons)
	}
	if dn.Strength != Strong || len(dn.Conflicts) != 0 {
		t.Errorf("a consistent link = %+v, want strong with no conflicts", dn)
	}
}
