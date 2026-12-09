package match

import "testing"

// fit is shorthand: description and specification of each side.
func fit(da, sa, db, sb string) Fit {
	_, f := MaterialFit(da, sa, db, sb)
	return f
}

func TestSameDescriptionAndSameSpecificationIsCompatible(t *testing.T) {
	cases := [][4]string{
		{"Reinforcement bar", "12mm", "Reinforcement bar", "12mm"},
		{"Reinforcement bar", "12mm", "Reinforcement bar", "12 mm"},
		{"Binding wire", "Annealed, 1.6mm", "Binding wire", "Annealed, 1.60mm"}, // 1.6 and 1.60 are one size
		{"Cement", "Grade 42.5", "Cement", "grade 42.5"},                        // case does not matter
	}
	for _, c := range cases {
		if got := fit(c[0], c[1], c[2], c[3]); got != FitCompatible {
			t.Errorf("%q [%s] vs %q [%s] = %v, want compatible", c[0], c[1], c[2], c[3], got)
		}
	}
}

func TestSameDescriptionButDifferentSpecificationIsIncompatible(t *testing.T) {
	cases := [][4]string{
		{"Reinforcement bar", "12mm", "Reinforcement bar", "16mm"},
		{"Reinforcement bar", "Y12", "Reinforcement bar", "Y16"},
		{"Reinforcement bar", "12mm", "Reinforcement bar", "Y16"}, // Y16 is the 16mm bar
		{"Reinforcement bar", "BS 4449 Grade 500B", "Reinforcement bar", "BS 4449 Grade 250"},
		{"Binding wire", "Annealed, 1.6mm", "Binding wire", "Annealed, 2.0mm"},
		{"Cement", "Grade 42.5", "Cement", "Grade 32.5"},
	}
	for _, c := range cases {
		if got := fit(c[0], c[1], c[2], c[3]); got != FitIncompatible {
			t.Errorf("%q [%s] vs %q [%s] = %v, want incompatible", c[0], c[1], c[2], c[3], got)
		}
	}
}

func TestAMissingSpecificationIsNeverAssumedToMatch(t *testing.T) {
	// One side states a specification, the other states nothing, and nothing else confirms it.
	if got := fit("Reinforcement bar", "12mm", "Reinforcement bar", ""); got != FitUnverified {
		t.Errorf("a stated against an unstated specification = %v, want unverified", got)
	}
	if got := fit("Reinforcement bar", "", "Reinforcement bar", "16mm"); got != FitUnverified {
		t.Errorf("an unstated against a stated specification (either way round) = %v, want unverified", got)
	}
	// Two different specifications that cannot be compared (no shared kind of attribute) are not the same either.
	if got := fit("Paint", "Matt white", "Paint", "Gloss"); got != FitUnverified {
		t.Errorf("two specifications that cannot be compared = %v, want unverified", got)
	}
}

func TestNeitherSideStatingASpecificationKeepsTheDescriptionRules(t *testing.T) {
	if got := fit("12mm reinforcement bar (Y12), 12m lengths", "", "12mm rebar, 12m", ""); got != FitCompatible {
		t.Errorf("the same bar written two ways, no specifications = %v, want compatible", got)
	}
	if got := fit("12mm reinforcement bar, 12m", "", "Binding wire, 25kg roll", ""); got != FitDifferent {
		t.Errorf("rebar and wire = %v, want different", got)
	}
}

func TestADifferentDescriptionIsNotRescuedByASharedSpecification(t *testing.T) {
	// The same specification on two unrelated materials is no reason to join them.
	if got := fit("Binding wire", "1.6mm", "Reinforcement bar", "1.6mm"); got != FitDifferent {
		t.Errorf("different materials with one shared specification = %v, want different", got)
	}
	// And the existing description rules still decide when the specifications are fine.
	if got := fit("12mm reinforcement bar (Y12), 12m lengths", "BS 4449 Grade 500B", "Y12 bars, 12m", ""); got != FitCompatible {
		t.Errorf("the same bar in different words = %v, want compatible", got)
	}
}

func TestASizeSharedByBothRowsConfirmsAMissingSpecification(t *testing.T) {
	// The order states a grade; the delivery note does not. Both state the 12mm size, so they agree where
	// they can be compared and nothing contradicts. This is how the real documents read.
	if got := fit("12mm reinforcement bar (Y12), 12m lengths", "BS 4449 Grade 500B", "12mm rebar, 12m", ""); got != FitCompatible {
		t.Errorf("= %v, want compatible", got)
	}
	if got := fit("Binding wire, 25kg roll", "Annealed, 1.6mm", "Binding wire (25kg rolls)", ""); got != FitCompatible {
		t.Errorf("= %v, want compatible", got)
	}
}

func TestSimilarMaterialsOfDifferentSizesAreNeverMerged(t *testing.T) {
	cases := [][4]string{
		// the size is in the description, the way it often is
		{"12mm reinforcement bar, 12m", "", "16mm reinforcement bar, 12m", ""},
		{"Binding wire, 25kg roll", "", "Binding wire, 50kg roll", ""},
		{"Y12 bars, 12m", "", "Y16 bars, 12m", ""},
		// the size is in the specification, so the descriptions are identical
		{"Reinforcement bar, 12m", "12mm", "Reinforcement bar, 12m", "16mm"},
	}
	for _, c := range cases {
		if got := fit(c[0], c[1], c[2], c[3]); got == FitCompatible {
			t.Errorf("%q [%s] vs %q [%s] was judged compatible", c[0], c[1], c[2], c[3])
		}
	}
}

func TestMillimetresAndMetresAreNotConfused(t *testing.T) {
	a := attributesOf("Reinforcement bar 12mm, 12m", "")
	if !a["mm"]["12"] || !a["m"]["12"] || len(a["mm"]) != 1 || len(a["m"]) != 1 {
		t.Errorf("attributes = %v, want mm=12 and m=12 read separately", a)
	}
	// 12mm must not be read as a 12m length, so a 12m bar and a 12mm bar are different things.
	if got := fit("Reinforcement bar", "12mm", "Reinforcement bar", "12m"); got == FitCompatible {
		t.Errorf("12mm against 12m was judged compatible")
	}
}

func TestDocumentMatchingNoLongerCountsAContradictedMaterialAsTheSame(t *testing.T) {
	// A delivery note for 16mm bar must not earn "same material" points toward a purchase for 12mm bar.
	order := Doc{ID: "po", Type: PurchaseOrder, Reference: "PO-1", Items: []Item{{Description: "Reinforcement bar", Specification: "12mm", Unit: "lengths"}}}
	same := Doc{ID: "d1", Type: DeliveryNote, Items: []Item{{Description: "Reinforcement bar", Specification: "12mm", Unit: "lengths"}}}
	other := Doc{ID: "d2", Type: DeliveryNote, Items: []Item{{Description: "Reinforcement bar", Specification: "16mm", Unit: "lengths"}}}
	scoreSame, _, _ := scoreAgainst(same, []Doc{order})
	scoreOther, reasons, _ := scoreAgainst(other, []Doc{order})
	if scoreSame <= scoreOther {
		t.Errorf("12mm against a 12mm order scored %d, 16mm scored %d: the contradicted one must score lower", scoreSame, scoreOther)
	}
	for _, r := range reasons {
		if len(r) >= 13 && r[:13] == "Same material" {
			t.Errorf("a 16mm delivery was described as the same material as a 12mm order: %q", r)
		}
	}
}

// A known limit, written down so it is a decision and not a surprise: when two rows agree on one
// attribute and one of them also states another that the other row leaves out, the rows are still
// taken to be the same material. The real documents read exactly like this (the order prints a grade,
// the delivery note does not, both print the 12mm size), so refusing it would stop every real purchase
// from reconciling. What a row states that the other omits is not a contradiction.
func TestAnExtraAttributeOnOneRowDoesNotBlockAMatchThatOtherwiseAgrees(t *testing.T) {
	if got := fit("Reinforcement bar 12mm", "", "Reinforcement bar 12mm 9m", ""); got != FitCompatible {
		t.Errorf("= %v: this is the documented behaviour, change it only together with the grade-on-the-order case", got)
	}
	// But the moment the shared kind of attribute differs it is a contradiction, extra attributes or not.
	if got := fit("Reinforcement bar 12mm 9m", "", "Reinforcement bar 16mm 9m", ""); got == FitCompatible {
		t.Errorf("12mm and 16mm bars were judged compatible because they share a length")
	}
}
