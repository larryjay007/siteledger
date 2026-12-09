package match

import (
	"regexp"
	"strings"
)

// Fit is how two material rows relate once their specifications are taken into account.
//
// Two rows can have the same description and still be different materials: "Reinforcement bar"
// of 12mm and "Reinforcement bar" of 16mm are not one thing, and adding their quantities
// together would produce a number that is wrong without looking wrong. So the description is
// only the first test. This is a plain, deterministic comparison: no language model is involved.
type Fit int

const (
	// FitDifferent: the descriptions are not alike enough to be one material.
	FitDifferent Fit = iota
	// FitCompatible: alike, and nothing stated contradicts it. Either a technical attribute (a size, a
	// length, a weight, a grade) is the same on both, or neither row states a specification at all.
	FitCompatible
	// FitIncompatible: alike in words, but both rows state the same kind of attribute and the
	// values differ (12mm against 16mm). These must never be combined.
	FitIncompatible
	// FitUnverified: alike in words, but a specification is stated on one row and nothing on the other
	// confirms it. A missing specification is never taken to mean "the same": a person decides.
	FitUnverified
)

// attributes are the technical facts a row states, by kind (its size in mm, its length in m, its
// weight in kg, a grade, a standard). Each kind can have more than one value.
type attributes map[string]map[string]bool

var (
	// The attribute patterns work on lower-case text. A bar written "Y12" is the 12mm bar, as everywhere else.
	reAttrMM    = regexp.MustCompile(`\b(\d+(?:\.\d+)?)\s*mm\b`)
	reAttrY     = regexp.MustCompile(`\by(\d{1,2})\b`)
	reAttrMetre = regexp.MustCompile(`\b(\d+(?:\.\d+)?)\s*(?:m|metres?|meters?)\b`)
	reAttrKg    = regexp.MustCompile(`\b(\d+(?:\.\d+)?)\s*kg\b`)
	reAttrGrade = regexp.MustCompile(`\bgrade\s*([a-z0-9.]+)`)
	reAttrStd   = regexp.MustCompile(`\b(bs|en|astm|nis)\s*(\d+)`)
)

// canonNumber writes a number the same way however it was printed: "1.60" and "1.6" agree, "12" and "12.0" agree.
func canonNumber(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func (a attributes) add(kind, value string) {
	if a[kind] == nil {
		a[kind] = map[string]bool{}
	}
	a[kind][value] = true
}

// attributesOf reads the attributes out of a row's description and specification together: a
// size is a size whichever of the two it was printed in.
func attributesOf(description, specification string) attributes {
	text := strings.ToLower(description + " " + specification)
	out := attributes{}
	for _, m := range reAttrMM.FindAllStringSubmatch(text, -1) {
		out.add("mm", canonNumber(m[1]))
	}
	for _, m := range reAttrY.FindAllStringSubmatch(text, -1) {
		out.add("mm", m[1])
	}
	for _, m := range reAttrMetre.FindAllStringSubmatch(text, -1) {
		out.add("m", canonNumber(m[1]))
	}
	for _, m := range reAttrKg.FindAllStringSubmatch(text, -1) {
		out.add("kg", canonNumber(m[1]))
	}
	for _, m := range reAttrGrade.FindAllStringSubmatch(text, -1) {
		out.add("grade", m[1])
	}
	for _, m := range reAttrStd.FindAllStringSubmatch(text, -1) {
		out.add("standard", m[1]+m[2])
	}
	return out
}

// compareAttributes looks only at kinds both rows state. A kind with a value in common is
// evidence that the rows describe the same thing; a kind with no value in common is a contradiction.
// A kind only one row states says nothing either way.
func compareAttributes(a, b attributes) (conflict, shared bool) {
	for kind, va := range a {
		vb, both := b[kind]
		if !both {
			continue
		}
		overlap := false
		for v := range va {
			if vb[v] {
				overlap = true
				break
			}
		}
		if overlap {
			shared = true
		} else {
			conflict = true
		}
	}
	return conflict, shared
}

// sameWords reports whether two pieces of free text are made of the same words, ignoring case and punctuation.
func sameWords(a, b string) bool {
	wa, wb := strings.Fields(nonAlnum.ReplaceAllString(strings.ToLower(a), " ")), strings.Fields(nonAlnum.ReplaceAllString(strings.ToLower(b), " "))
	if len(wa) == 0 || len(wa) != len(wb) {
		return false
	}
	seen := map[string]int{}
	for _, w := range wa {
		seen[w]++
	}
	for _, w := range wb {
		seen[w]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// MaterialFit decides whether two rows are the same material. It returns the description
// similarity (0 to 1) and the verdict. The order of the tests matters:
//
//  1. Descriptions not alike enough: different, whatever the specifications say.
//  2. A kind of attribute both rows state with no value in common: incompatible.
//  3. An attribute they agree on: compatible. This is positive evidence, so a purchase order that
//     states a grade does not make every delivery note that omits it a question, as long as the size matches.
//  4. Neither row states a specification: compatible on the description alone, as before.
//  5. Both state a specification in the same words: compatible.
//  6. Anything else (a specification on one row only, or two different ones that cannot be compared):
//     unverified.
func MaterialFit(descA, specA, descB, specB string) (float64, Fit) {
	sim := materialSimilarity(descA, descB)
	if sim < materialThreshold {
		return sim, FitDifferent
	}
	specA, specB = strings.TrimSpace(specA), strings.TrimSpace(specB)
	conflict, shared := compareAttributes(attributesOf(descA, specA), attributesOf(descB, specB))
	switch {
	case conflict:
		return sim, FitIncompatible
	case shared:
		return sim, FitCompatible
	case specA == "" && specB == "":
		return sim, FitCompatible
	case specA != "" && specB != "" && sameWords(specA, specB):
		return sim, FitCompatible
	default:
		return sim, FitUnverified
	}
}
