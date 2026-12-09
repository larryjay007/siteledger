package match

import (
	"math/big"
	"reflect"
	"strings"
	"testing"
)

// All names, numbers and amounts here are made up.

func cement(qty int64, po string) Item {
	return Item{Description: "Portland cement 50kg", Unit: "bags", Quantity: big.NewRat(qty, 1), PORef: po}
}

func order(id, ref string, qty int64) Doc {
	return Doc{ID: id, Type: PurchaseOrder, Reference: ref, Supplier: "Okafor Cement Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 1),
		Items: []Item{cement(qty, "")}}
}

func invoice(po string, items ...Item) Doc {
	return Doc{ID: "inv", Type: Invoice, Reference: "INV-9", Supplier: "Okafor Cement Ltd", Project: "Lekki Phase 2", Date: day(2026, 12, 10), PORef: po, Items: items}
}

func multiOf(r Result, id string) *Multi {
	for i := range r.Multi {
		if r.Multi[i].DocID == id {
			return &r.Multi[i]
		}
	}
	return nil
}

func TestSplitRefsSplitsOnlyWhereTheSeparatorIsClear(t *testing.T) {
	cases := map[string][]string{
		"PO-101":                     {"PO-101"},
		"PO-101, PO-102":             {"PO-101", "PO-102"},
		"PO-101,PO-102":              {"PO-101", "PO-102"},
		"PO-101; PO-102":             {"PO-101", "PO-102"},
		"PO-101 & PO-102":            {"PO-101", "PO-102"},
		"PO-101 and PO-102":          {"PO-101", "PO-102"},
		"PO-101 AND PO-102":          {"PO-101", "PO-102"},
		"PO-101 / PO-102":            {"PO-101", "PO-102"},
		"PO-101 + PO-102":            {"PO-101", "PO-102"},
		"PO-101, PO-102, PO-103":     {"PO-101", "PO-102", "PO-103"},
		"PO-101, po 101":             {"PO-101"}, // the same number written twice is one order
		"PO/LKP2/0143":               {"PO/LKP2/0143"},
		"PO/LKP2/0143, PO/LKP2/0144": {"PO/LKP2/0143", "PO/LKP2/0144"},
		"BRAND/1 and SANDRA":         {"BRAND/1", "SANDRA"},
		"":                           nil,
		" , ; ":                      nil,
	}
	for in, want := range cases {
		if got := SplitRefs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("SplitRefs(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAnInvoiceWithRowOrdersIsSplitByThem(t *testing.T) {
	docs := []Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("PO-101", cement(100, "PO-101"), cement(50, "PO-102"))}
	r := Match(docs)
	m := multiOf(r, "inv")
	if m == nil {
		t.Fatalf("a two-order invoice was not recognised: %+v", r)
	}
	if len(m.Parts) != 2 {
		t.Fatalf("parts = %+v", m.Parts)
	}
	got := map[string][]int{}
	for _, p := range m.Parts {
		if p.Link.Strength != Strong || p.Link.MultiOrder {
			t.Errorf("a clean split must be strong and not held: %+v", p.Link)
		}
		got[p.TransactionKey] = p.Link.Rows
	}
	if !reflect.DeepEqual(got, map[string][]int{"po:PO101": {0}, "po:PO102": {1}}) {
		t.Errorf("rows by purchase = %v", got)
	}
	// It is in no purchase of its own, and not "unplaced": it was handled.
	for _, tx := range r.Transactions {
		for _, l := range tx.Links {
			if l.DocID == "inv" {
				t.Errorf("the invoice was also placed whole in %s", tx.Label)
			}
		}
	}
	if len(r.Transactions) != 2 {
		t.Errorf("transactions = %d, want just the two real orders (no invented purchase)", len(r.Transactions))
	}
	for _, id := range r.Unplaced {
		if id == "inv" {
			t.Errorf("a split invoice was left unplaced")
		}
	}
}

func TestTheHeaderOrderIsInheritedOnlyWhenItIsTheOnlyOne(t *testing.T) {
	// One order in the header; one row names another; the unlabelled row belongs to the header's order.
	r := Match([]Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("PO-101", cement(100, ""), cement(50, "PO-102"))})
	m := multiOf(r, "inv")
	if m == nil || len(m.Parts) != 2 {
		t.Fatalf("multi = %+v", m)
	}
	for _, p := range m.Parts {
		if p.Link.MultiOrder {
			t.Errorf("the unlabelled row should have inherited the header's single order: %+v", p.Link)
		}
	}
}

func TestAHeaderListWithoutRowOrdersCannotBeSplit(t *testing.T) {
	r := Match([]Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("PO-101, PO-102", cement(100, ""), cement(50, ""))})
	m := multiOf(r, "inv")
	if m == nil {
		t.Fatal("not recognised as a multi-order invoice")
	}
	if len(r.Transactions) != 2 {
		t.Errorf("an invented purchase appeared: %d transactions", len(r.Transactions))
	}
	if len(m.Parts) != 2 {
		t.Fatalf("it should be shown, held, in both named purchases: %+v", m.Parts)
	}
	for _, p := range m.Parts {
		if p.Link.Strength != Conflicting || !p.Link.MultiOrder || p.Link.Rows != nil || len(p.Link.Conflicts) == 0 {
			t.Errorf("must be held with a reason and no rows: %+v", p.Link)
		}
		if !strings.Contains(strings.Join(p.Link.Conflicts, " "), "does not say") {
			t.Errorf("the reason does not say what is missing: %v", p.Link.Conflicts)
		}
	}
}

func TestOneUnlabelledRowKeepsTheWholeInvoiceHeld(t *testing.T) {
	r := Match([]Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("PO-101, PO-102", cement(100, "PO-101"), cement(50, ""))})
	m := multiOf(r, "inv")
	if m == nil {
		t.Fatal("not recognised")
	}
	for _, p := range m.Parts {
		if !p.Link.MultiOrder || p.Link.Rows != nil {
			t.Errorf("a partly allocated invoice must not be partly counted: %+v", p.Link)
		}
	}
}

func TestARowNamingAnUnknownOrderKeepsTheInvoiceHeld(t *testing.T) {
	r := Match([]Doc{order("po101", "PO-101", 100),
		invoice("PO-101", cement(100, "PO-101"), cement(50, "PO-777"))})
	m := multiOf(r, "inv")
	if m == nil || len(m.Parts) != 1 {
		t.Fatalf("multi = %+v", m)
	}
	l := m.Parts[0].Link
	if !l.MultiOrder || l.Rows != nil || !strings.Contains(strings.Join(l.Conflicts, " "), "PO-777") {
		t.Errorf("link = %+v", l)
	}
}

func TestAnInvoiceWhoseOrdersAreAllUnknownIsHeldInNoPurchase(t *testing.T) {
	r := Match([]Doc{order("po500", "PO-500", 10),
		invoice("PO-101, PO-102", cement(100, ""), cement(50, ""))})
	m := multiOf(r, "inv")
	if m == nil || len(m.Parts) != 0 {
		t.Fatalf("multi = %+v", m)
	}
	if len(r.Transactions) != 1 {
		t.Errorf("a purchase was invented from the list: %d", len(r.Transactions))
	}
}

func TestEachPartIsCheckedAgainstItsOwnPurchase(t *testing.T) {
	other := order("po102", "PO-102", 50)
	other.Project = "Ajah Block C"
	r := Match([]Doc{order("po101", "PO-101", 100), other,
		invoice("PO-101", cement(100, "PO-101"), cement(50, "PO-102"))})
	m := multiOf(r, "inv")
	if m == nil || len(m.Parts) != 2 {
		t.Fatalf("multi = %+v", m)
	}
	for _, p := range m.Parts {
		switch p.TransactionKey {
		case "po:PO101":
			if p.Link.Strength != Strong {
				t.Errorf("the agreeing purchase should accept its rows: %+v", p.Link)
			}
		case "po:PO102":
			if p.Link.Strength != Conflicting || !strings.Contains(strings.Join(p.Link.Conflicts, " "), "Ajah Block C") {
				t.Errorf("a project mismatch must hold this part: %+v", p.Link)
			}
		}
	}
}

func TestOrdinaryInvoicesAreUntouched(t *testing.T) {
	// One order in the header and none on the rows: exactly as before.
	r := Match([]Doc{order("po101", "PO-101", 100), invoice("PO-101", cement(100, ""))})
	if len(r.Multi) != 0 {
		t.Errorf("an ordinary invoice was treated as multi-order: %+v", r.Multi)
	}
	if tx := groupOf(r, "inv"); tx == nil || tx.Key != "po:PO101" {
		t.Errorf("the invoice is not with its order: %+v", r.Transactions)
	}
	// Every row naming the SAME order is not multi-order either.
	r = Match([]Doc{order("po101", "PO-101", 100), invoice("PO-101", cement(60, "PO-101"), cement(40, "po 101"))})
	if len(r.Multi) != 0 || groupOf(r, "inv") == nil {
		t.Errorf("rows that agree must not split: %+v", r.Multi)
	}
	// No header order but every row names one order: that is the invoice's order.
	r = Match([]Doc{order("po101", "PO-101", 100), invoice("", cement(100, "PO-101"))})
	if len(r.Multi) != 0 {
		t.Errorf("one order, named on the rows: %+v", r.Multi)
	}
	if tx := groupOf(r, "inv"); tx == nil || tx.Key != "po:PO101" {
		t.Errorf("an invoice whose only rows name PO-101 belongs to PO-101: %+v", r.Transactions)
	}
	// Two invoices for one order stay together.
	i2 := invoice("PO-101", cement(40, ""))
	i2.ID = "inv2"
	r = Match([]Doc{order("po101", "PO-101", 100), invoice("PO-101", cement(60, "")), i2})
	if len(r.Transactions) != 1 || len(r.Transactions[0].Links) != 3 {
		t.Errorf("two invoices for one order: %+v", r.Transactions)
	}
}

func TestTheResultDoesNotDependOnTheOrderOfTheDocuments(t *testing.T) {
	a, b, c := order("po101", "PO-101", 100), order("po102", "PO-102", 50), invoice("PO-101", cement(100, "PO-101"), cement(50, "PO-102"))
	want := Match([]Doc{a, b, c})
	for _, perm := range [][]Doc{{c, a, b}, {b, c, a}, {c, b, a}, {a, c, b}} {
		got := Match(perm)
		if !reflect.DeepEqual(multiOf(got, "inv").Parts, multiOf(want, "inv").Parts) {
			t.Errorf("order changed the split:\n got  %+v\n want %+v", multiOf(got, "inv").Parts, multiOf(want, "inv").Parts)
		}
	}
}

func TestAnOrderIsNeverMergedByAMultiOrderInvoice(t *testing.T) {
	// The hazard: treating each order the invoice names as a printed reference would join the two
	// purchases into one. They must stay two.
	r := Match([]Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("PO-101, PO-102", cement(100, "PO-101"), cement(50, "PO-102"))})
	if len(r.Transactions) != 2 {
		t.Fatalf("two purchases became %d: %+v", len(r.Transactions), r.Transactions)
	}
	if g := groupOf(r, "po101"); g == nil || groupOf(r, "po102") == nil || g.Key == groupOf(r, "po102").Key {
		t.Errorf("the two orders share a purchase: %+v", r.Transactions)
	}
}

func TestMatchDoesNotChangeTheCallersDocuments(t *testing.T) {
	// A document whose rows all name one order is given that order inside the matcher only.
	inv := invoice("", cement(100, "PO-101"))
	docs := []Doc{order("po101", "PO-101", 100), inv}
	Match(docs)
	if docs[1].PORef != "" {
		t.Errorf("the caller's document was changed: PORef = %q", docs[1].PORef)
	}
}

func TestOneLabelledRowAndNoHeaderOrderIsHeldNotAdopted(t *testing.T) {
	// No order in the header, one row naming PO-101, one row naming nothing. The blank row may be for
	// another order, so the invoice must not be taken as wholly PO-101's.
	r := Match([]Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("", cement(100, "PO-101"), cement(50, ""))})
	m := multiOf(r, "inv")
	if m == nil {
		t.Fatalf("the invoice was taken as wholly one order's: %+v", r.Transactions)
	}
	if tx := groupOf(r, "inv"); tx != nil {
		t.Errorf("the invoice was placed whole in %s", tx.Label)
	}
	if len(m.Parts) != 1 || m.Parts[0].TransactionKey != "po:PO101" {
		t.Fatalf("parts = %+v", m.Parts)
	}
	l := m.Parts[0].Link
	joined := strings.Join(l.Conflicts, " ")
	if !l.MultiOrder || l.Rows != nil || !strings.Contains(joined, "only some of its rows name a purchase order (PO-101)") || !strings.Contains(joined, "does not say") {
		t.Errorf("link = %+v", l)
	}
	// Once the blank row says which order it is for, it is split.
	r = Match([]Doc{order("po101", "PO-101", 100), order("po102", "PO-102", 50),
		invoice("", cement(100, "PO-101"), cement(50, "PO-102"))})
	if m := multiOf(r, "inv"); m == nil || len(m.Parts) != 2 || m.Parts[0].Link.MultiOrder {
		t.Errorf("after the row is assigned: %+v", m)
	}
}
