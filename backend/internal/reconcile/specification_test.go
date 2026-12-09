package reconcile

import (
	"strings"
	"testing"
)

// spec returns the row with its specification set.
func spec(it Item, s string) Item {
	it.Specification = s
	return it
}

func rowNamed(r Result, word string) *Row { return rowFor(r, word) }

func TestTheSameBarOfDifferentSizesIsNotCombined(t *testing.T) {
	// The task's own example: order 12mm, delivery note 16mm, receiving report 12mm.
	r := run([]Doc{
		doc("po", po, "PO-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm")),
		doc("dn", dn, "DN-1", spec(item("Reinforcement bar", "lengths", "100"), "16mm")),
		doc("grn", grn, "GRN-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm")),
	})
	if len(r.Rows) != 2 {
		t.Fatalf("got %d rows %+v, want 2: the 12mm and the 16mm bar are different materials", len(r.Rows), r.Rows)
	}
	r12, r16 := rowNamed(r, "12mm"), rowNamed(r, "16mm")
	if r12 == nil || r16 == nil {
		t.Fatalf("rows are not told apart by size: %+v", r.Rows)
	}
	// The 12mm row has the order and the receiving report only; the 16mm delivery is not added to it.
	if !eq(r12.Ordered, rat("100")) || !eq(r12.Received, rat("100")) || r12.Dispatched != nil {
		t.Errorf("12mm row = %+v, want ordered 100, received 100, nothing dispatched", r12)
	}
	if !eq(r16.Dispatched, rat("100")) || r16.Ordered != nil || r16.Received != nil {
		t.Errorf("16mm row = %+v, want only the delivery note's 100", r16)
	}
	// The 16mm delivery is said not to be on the order, in words that name the size.
	if q := strings.Join(r.Questions, " "); !strings.Contains(q, "16mm") || !strings.Contains(q, "does not appear on the purchase order") {
		t.Errorf("questions = %v, want one saying the 16mm bar is not on the purchase order", r.Questions)
	}
}

func TestAnUnstatedSpecificationIsAQuestionNotAMerge(t *testing.T) {
	r := run([]Doc{
		doc("po", po, "PO-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm")),
		doc("dn", dn, "DN-1", item("Reinforcement bar", "lengths", "100")), // prints no specification at all
	})
	if len(r.Rows) != 1 || r.Rows[0].Dispatched != nil {
		t.Fatalf("rows = %+v, want the order's row alone: the delivery's quantity must not be added to it", r.Rows)
	}
	q := strings.Join(r.Questions, " ")
	if !strings.Contains(q, "specification") || !strings.Contains(q, "12mm") || !strings.Contains(q, "dn.pdf") {
		t.Errorf("questions = %v, want one that names the file and the specification a person must decide on", r.Questions)
	}
	if len(r.Findings) != 0 && r.Findings[0].Kind == "quantity_mismatch" {
		t.Errorf("a quantity finding was raised from a row that was never placed: %+v", r.Findings)
	}
}

func TestSameDescriptionAndSpecificationStillCombine(t *testing.T) {
	r := run([]Doc{
		doc("po", po, "PO-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm")),
		doc("dn", dn, "DN-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm")),
		doc("grn", grn, "GRN-1", spec(item("Reinforcement bar", "lengths", "100"), "12 mm")),
		doc("inv", inv, "INV-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm")),
	})
	if len(r.Rows) != 1 || len(r.Findings) != 0 || len(r.Questions) != 0 {
		t.Fatalf("rows=%+v findings=%v questions=%v, want one clean row", r.Rows, kinds(r), r.Questions)
	}
	row := r.Rows[0]
	if row.Material != "Reinforcement bar" {
		t.Errorf("material = %q: a material with no look-alike keeps its plain name", row.Material)
	}
	if !eq(row.Ordered, rat("100")) || !eq(row.Dispatched, rat("100")) || !eq(row.Received, rat("100")) || !eq(row.Invoiced, rat("100")) {
		t.Errorf("row = %+v", row)
	}
}

func TestTwoSizesOnOnePurchaseKeepTheirOwnTotals(t *testing.T) {
	// A real order for two sizes of the same bar: each size must be compared with itself.
	r := run([]Doc{
		doc("po", po, "PO-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm"), spec(item("Reinforcement bar", "lengths", "60"), "16mm")),
		doc("grn", grn, "GRN-1", spec(item("Reinforcement bar", "lengths", "92"), "12mm"), spec(item("Reinforcement bar", "lengths", "60"), "16mm")),
		doc("inv", inv, "INV-1", spec(item("Reinforcement bar", "lengths", "100"), "12mm"), spec(item("Reinforcement bar", "lengths", "60"), "16mm")),
	})
	r12, r16 := rowNamed(r, "12mm"), rowNamed(r, "16mm")
	if r12 == nil || r16 == nil || len(r.Rows) != 2 {
		t.Fatalf("rows = %+v", r.Rows)
	}
	if !eq(r12.Ordered, rat("100")) || !eq(r12.Received, rat("92")) || !eq(r12.Invoiced, rat("100")) {
		t.Errorf("12mm row = %+v", r12)
	}
	if !eq(r16.Ordered, rat("60")) || !eq(r16.Received, rat("60")) || !eq(r16.Invoiced, rat("60")) {
		t.Errorf("16mm row = %+v", r16)
	}
	// Only the 12mm bar disagrees, by 8, and the finding says which bar it is.
	var found int
	for _, f := range r.Findings {
		if f.Kind != "quantity_mismatch" {
			continue
		}
		found++
		if !strings.Contains(f.Material, "12mm") || !eq(f.Difference, rat("8")) {
			t.Errorf("finding = %+v, want the 12mm bar short by 8", f)
		}
	}
	if found != 1 {
		t.Errorf("got %d quantity findings %v, want exactly 1", found, kinds(r))
	}
}

func TestTheRealDocumentsReadWithAGradeOnTheOrderOnlyStillReconcile(t *testing.T) {
	// How the demonstration documents really read: the order prints a grade, the other documents
	// do not, and every document states the 12mm size and 12m length. A missing grade must not stop them
	// being the same material.
	r := run([]Doc{
		doc("po", po, "PO-1",
			spec(item("12mm reinforcement bar (Y12), 12m lengths", "lengths", "100"), "BS 4449 Grade 500B"),
			spec(item("Binding wire, 25kg roll", "rolls", "4"), "Annealed, 1.6mm")),
		doc("dn", dn, "DN-1", item("12mm rebar, 12m", "lengths", "100"), item("Binding wire 25kg", "rolls", "4")),
		doc("grn", grn, "GRN-1", item("Y12 bars, 12m", "lengths", "92"), item("Binding wire (25kg rolls)", "rolls", "4")),
		doc("inv", inv, "INV-1", item("12mm reinforcement bar, 12m", "lengths", "100"), item("Binding wire, 25kg roll", "rolls", "4")),
	})
	if len(r.Rows) != 2 || len(r.Questions) != 0 {
		t.Fatalf("rows=%+v questions=%v, want two rows and no questions", r.Rows, r.Questions)
	}
	rebar := rowNamed(r, "reinforcement")
	if rebar == nil || !eq(rebar.Ordered, rat("100")) || !eq(rebar.Dispatched, rat("100")) || !eq(rebar.Received, rat("92")) || !eq(rebar.Invoiced, rat("100")) {
		t.Errorf("rebar row = %+v", rebar)
	}
	if wire := rowNamed(r, "wire"); wire == nil || !eq(wire.Ordered, rat("4")) || !eq(wire.Invoiced, rat("4")) {
		t.Errorf("wire row = %+v", wire)
	}
	if len(r.Findings) != 1 || r.Findings[0].Kind != "quantity_mismatch" || !eq(r.Findings[0].Difference, rat("8")) {
		t.Errorf("findings = %+v, want the one difference of 8", r.Findings)
	}
}

func TestAPurchaseWithNoSpecificationsAtAllBehavesAsBefore(t *testing.T) {
	r := run([]Doc{
		doc("po", po, "PO-1", item("binding wire 25kg", "rolls", "4")),
		doc("i", inv, "I-1", item("binding wire, 25kg roll", "rolls", "4")),
	})
	// One row holding both documents' quantities, and no question. The only finding is that the other
	// documents of a full purchase are missing, which is true of this two-document purchase.
	if len(r.Rows) != 1 || len(r.Questions) != 0 {
		t.Fatalf("rows=%+v questions=%v", r.Rows, r.Questions)
	}
	if !eq(r.Rows[0].Ordered, rat("4")) || !eq(r.Rows[0].Invoiced, rat("4")) {
		t.Errorf("row = %+v, want ordered 4 and invoiced 4 together", r.Rows[0])
	}
	for _, f := range r.Findings {
		if f.Kind != "missing_document" {
			t.Errorf("unexpected finding %+v", f)
		}
	}
}
