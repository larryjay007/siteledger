// Package match decides which documents belong to the same purchase, and says why.
//
// It is plain Go with no database and no model: the same documents always give the same
// answer, and every answer carries its reasons in words a site manager can read. The model
// reads documents; it never decides a match.
//
// Two layers:
//
//  1. Explicit references. A delivery note that quotes "PO/LKP2/0142" belongs with that
//     purchase order. Documents are grouped by the references they print. This is the only
//     route to a STRONG link.
//  2. Soft evidence, for a document that quotes nothing (an invoice without a PO number).
//     It is scored against every purchase on supplier, project, material, quantity, dates
//     and whether the purchase already has an invoice. The best result is at most POSSIBLE,
//     and a person confirms it. If two purchases fit equally well, both are only WEAK:
//     the matcher says it cannot tell, rather than pick one and sound sure.
package match

import (
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Strength is how sure the matcher is that a document belongs to a purchase.
type Strength string

const (
	Strong      Strength = "strong"      // an explicit reference ties them together, and nothing contradicts it
	Possible    Strength = "possible"    // soft evidence only, and clearly better than every other purchase
	Weak        Strength = "weak"        // some evidence, or several purchases fit equally well
	Conflicting Strength = "conflicting" // a reference ties them together, but something contradicts it
)

// Document types, as stored by the extraction stage.
const (
	PurchaseOrder   = "purchase_order"
	DeliveryNote    = "delivery_note"
	ReceivingReport = "receiving_report"
	Invoice         = "invoice"
)

// Scoring. The numbers are deliberately few and visible, so the behaviour can be explained
// and argued with. A perfect soft match scores 110.
const (
	pointsSupplier  = 25
	pointsProject   = 20
	pointsMaterial  = 30
	pointsQuantity  = 10
	pointsDates     = 10
	pointsOpenSlot  = 15  // an invoice for a purchase that has none yet
	penaltyHasOne   = -20 // ... or for one that already has an invoice
	possibleAtLeast = 90
	weakAtLeast     = 50
	ambiguityGap    = 15 // a runner-up this close means "cannot tell"
	datesWithinDays = 45 // how long after the other documents still counts as in step
)

// Item is one material row of a document.
type Item struct {
	Description   string
	Specification string
	Unit          string
	Quantity      *big.Rat // nil when the document does not show one
	PORef         string   // the purchase order this row itself names; empty when it names none
}

// Doc is what the matcher needs to know about one document. Empty strings and a zero Date
// mean "not stated": they never count as evidence for or against a match.
type Doc struct {
	ID        string
	Type      string
	Reference string // the document's own number
	Supplier  string
	Project   string
	PORef     string // the purchase order this document quotes
	DNRef     string // the delivery note this document quotes
	Date      time.Time
	Items     []Item
}

// Link places one document in a transaction.
type Link struct {
	DocID    string
	Strength Strength
	Explicit bool // true: tied by a printed reference
	Reasons  []string
	// Rows, when not nil, are the rows (indexes into Doc.Items) of a document that names several
	// purchase orders which belong to THIS purchase; only they count here. Nil means the whole document.
	Rows []int
	// MultiOrder marks a link held out because the document names several purchase orders and its rows
	// cannot all be assigned to one yet. Conflicts then lists what is missing.
	MultiOrder bool
	// Conflicts are the contradictions alone (also included in Reasons): what makes the link
	// "conflicting". Empty for every other strength.
	Conflicts []string
}

// Transaction is a group of documents about one purchase.
type Transaction struct {
	Key   string // stable within one run; derived from the purchase order or delivery note number
	Label string // the number as printed, for display
	Links []Link
}

// Candidate is one purchase a reference-less document might belong to.
type Candidate struct {
	TransactionKey string
	Strength       Strength
	Score          int
	Reasons        []string
}

// Suggestion lists the purchases a reference-less document might belong to, best first.
type Suggestion struct {
	DocID      string
	Candidates []Candidate
}

// Part is the share of a multi-order document that goes into one purchase.
type Part struct {
	TransactionKey string
	Link           Link
}

// Multi is a document that names more than one purchase order (an invoice covering several orders).
// It is not placed whole in any purchase and never makes a purchase of its own: it is split by the
// order each of its rows names, or held out of every purchase it names until a person says which row
// belongs to which. It is never assigned to one order by guesswork.
type Multi struct {
	DocID string
	Refs  []string // the orders it names, as printed, in the order first seen
	Parts []Part   // one per existing purchase it names; empty when none of them is in the project
}

// Result is the matcher's whole answer.
type Result struct {
	Transactions []Transaction
	Unplaced     []string // documents that quote nothing and so are in no transaction yet
	Suggestions  []Suggestion
	Multi        []Multi
}

// Match groups documents by their explicit references and suggests homes for the rest.
func Match(docs []Doc) Result {
	var res Result
	docs = append([]Doc(nil), docs...) // the caller's documents are never changed

	// A document that names several purchase orders is handled apart (see Multi): feeding each order it
	// names into the grouping below would join those purchases into one.
	multi := map[int]orderRefs{}
	for i := range docs {
		if docs[i].Type == PurchaseOrder {
			continue
		}
		o := ordersOf(docs[i])
		switch {
		case len(o.all) >= 2:
			multi[i] = o
		case len(o.header) == 0 && len(o.all) == 1 && o.unlabelled > 0:
			// One row names an order and another names none, with no header order to say what the others
			// belong to. The unlabelled rows might be for another order: do not assume they are not.
			multi[i] = o
		case len(o.header) == 0 && len(o.all) == 1:
			docs[i].PORef = o.all[0] // every row names this one order: it is the document's order
		}
	}

	// Layer 1: union documents that share a printed reference. A node is a reference
	// ("po:POLKP20142", "dn:DN88213"); a document links the nodes it prints.
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if parent[x] == "" {
			parent[x] = x
		}
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra != rb {
			if rb < ra {
				ra, rb = rb, ra
			}
			parent[rb] = ra
		}
	}

	label := map[string]string{} // node -> the reference as printed
	keysOf := make([][]string, len(docs))
	for i, d := range docs {
		if _, isMulti := multi[i]; isMulti {
			continue
		}
		add := func(prefix, ref string) {
			if n := normRef(ref); n != "" {
				k := prefix + n
				keysOf[i] = append(keysOf[i], k)
				if _, ok := label[k]; !ok {
					label[k] = strings.TrimSpace(ref)
				}
			}
		}
		switch d.Type {
		case PurchaseOrder:
			add("po:", d.Reference)
		case DeliveryNote:
			add("dn:", d.Reference)
		}
		add("po:", d.PORef)
		add("dn:", d.DNRef)
		for j := 1; j < len(keysOf[i]); j++ {
			union(keysOf[i][0], keysOf[i][j])
		}
	}

	groups := map[string][]int{} // root -> document indexes, in input order
	var order []string
	for i := range docs {
		if _, isMulti := multi[i]; isMulti {
			continue
		}
		if len(keysOf[i]) == 0 {
			res.Unplaced = append(res.Unplaced, docs[i].ID)
			continue
		}
		root := find(keysOf[i][0])
		if _, ok := groups[root]; !ok {
			order = append(order, root)
		}
		groups[root] = append(groups[root], i)
	}

	type tx struct {
		key  string
		docs []Doc
		keys map[string]bool
	}
	var built []tx
	for _, root := range order {
		idx := groups[root]
		// The transaction is named after its purchase order if it has a reference to one,
		// else after the delivery note.
		var gdocs []Doc
		keys := map[string]bool{}
		for _, i := range idx {
			gdocs = append(gdocs, docs[i])
			for _, k := range keysOf[i] {
				keys[k] = true
			}
		}
		key := pickKey(keys)
		t := Transaction{Key: key, Label: label[key], Links: linksFor(gdocs, key, label)}
		res.Transactions = append(res.Transactions, t)
		built = append(built, tx{key: key, docs: gdocs, keys: keys})
	}

	for i, d := range docs {
		if o, ok := multi[i]; ok {
			res.Multi = append(res.Multi, routeMulti(d, o, res.Transactions, func(n int) (map[string]bool, []Doc) { return built[n].keys, built[n].docs }))
		}
	}

	// Layer 2: documents that quote nothing.
	byID := map[string]Doc{}
	for _, d := range docs {
		byID[d.ID] = d
	}
	for _, id := range res.Unplaced {
		d := byID[id]
		if d.Type == PurchaseOrder {
			continue // an order stands on its own; others point at it
		}
		var cands []Candidate
		for _, t := range built {
			score, reasons, conflict := scoreAgainst(d, t.docs)
			if conflict {
				continue
			}
			s := Weak
			switch {
			case score >= possibleAtLeast:
				s = Possible
			case score < weakAtLeast:
				continue
			}
			cands = append(cands, Candidate{TransactionKey: t.key, Strength: s, Score: score, Reasons: reasons})
		}
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
		markAmbiguous(cands, label)
		if len(cands) > 0 {
			res.Suggestions = append(res.Suggestions, Suggestion{DocID: id, Candidates: cands})
		}
	}
	return res
}

// pickKey chooses a stable name for a transaction: its smallest purchase-order reference,
// else its smallest delivery-note reference.
func pickKey(keys map[string]bool) string {
	var po, dn []string
	for k := range keys {
		if strings.HasPrefix(k, "po:") {
			po = append(po, k)
		} else {
			dn = append(dn, k)
		}
	}
	sort.Strings(po)
	sort.Strings(dn)
	if len(po) > 0 {
		return po[0]
	}
	return dn[0]
}

// linksFor builds the per-document links of one explicit group, with reasons, and marks any
// document that contradicts the group as conflicting instead of hiding the contradiction.
func linksFor(gdocs []Doc, key string, label map[string]string) []Link {
	anchor := anchorOf(gdocs)
	links := make([]Link, 0, len(gdocs))
	for _, d := range gdocs {
		l := Link{DocID: d.ID, Strength: Strong, Explicit: true}
		switch d.Type {
		case PurchaseOrder, DeliveryNote:
			if d.Reference != "" {
				l.Reasons = append(l.Reasons, fmt.Sprintf("This is %s %s", typeName(d.Type), d.Reference))
			}
		}
		if d.PORef != "" {
			l.Reasons = append(l.Reasons, "Quotes purchase order "+d.PORef)
		}
		if d.DNRef != "" {
			l.Reasons = append(l.Reasons, "Quotes delivery note "+d.DNRef)
		}
		var conflicts []string
		if d.PORef != "" && "po:"+normRef(d.PORef) != key && strings.HasPrefix(key, "po:") {
			conflicts = append(conflicts, fmt.Sprintf("Quotes purchase order %s, but others in this group quote %s", d.PORef, label[key]))
		}
		conflicts = append(conflicts, contradictions(d, anchor)...)
		if len(conflicts) > 0 {
			l.Strength = Conflicting
			l.Reasons = append(l.Reasons, conflicts...)
			l.Conflicts = conflicts
		}
		links = append(links, l)
	}
	return links
}

// contradictions lists what in a document disagrees with the document its purchase is anchored on:
// another supplier, another project, a date before the order.
func contradictions(d, anchor Doc) []string {
	var conflicts []string
	if d.Supplier != "" && anchor.Supplier != "" && !sameSupplier(d.Supplier, anchor.Supplier) {
		conflicts = append(conflicts, fmt.Sprintf("Supplier %q does not match %q on %s", d.Supplier, anchor.Supplier, anchorName(anchor)))
	}
	if d.Project != "" && anchor.Project != "" && !sameProject(d.Project, anchor.Project) {
		conflicts = append(conflicts, fmt.Sprintf("Project %q does not match %q on %s", d.Project, anchor.Project, anchorName(anchor)))
	}
	if anchor.Type == PurchaseOrder && d.Type != PurchaseOrder && !d.Date.IsZero() && !anchor.Date.IsZero() && d.Date.Before(anchor.Date) {
		conflicts = append(conflicts, fmt.Sprintf("Dated %s, before the order of %s", fmtDate(d.Date), fmtDate(anchor.Date)))
	}
	return conflicts
}

// anchorOf is the document the others are compared with: the purchase order if there is
// one, else the first document.
func anchorOf(gdocs []Doc) Doc {
	for _, d := range gdocs {
		if d.Type == PurchaseOrder {
			return d
		}
	}
	return gdocs[0]
}

func anchorName(d Doc) string {
	if d.Type == PurchaseOrder {
		return "the purchase order"
	}
	return "the " + typeName(d.Type)
}

// scoreAgainst scores a reference-less document against one purchase. conflict is true when
// something clearly rules the purchase out (another supplier, another project, no material
// in common, dated before the order); such purchases are not suggested at all.
func scoreAgainst(d Doc, tx []Doc) (score int, reasons []string, conflict bool) {
	// Supplier.
	if d.Supplier != "" {
		var seen, same string
		for _, o := range tx {
			if o.Supplier == "" {
				continue
			}
			seen = o.Supplier
			if sameSupplier(d.Supplier, o.Supplier) {
				same = o.Supplier
				break
			}
		}
		switch {
		case same != "":
			score += pointsSupplier
			reasons = append(reasons, fmt.Sprintf("Same supplier: %q and %q differ only in the company suffix or capitals", d.Supplier, same))
		case seen != "":
			return 0, nil, true
		}
	}

	// Project.
	if d.Project != "" {
		var seen, same bool
		for _, o := range tx {
			if o.Project == "" {
				continue
			}
			seen = true
			if sameProject(d.Project, o.Project) {
				same = true
				break
			}
		}
		switch {
		case same:
			score += pointsProject
			reasons = append(reasons, "Same project: "+d.Project)
		case seen:
			return 0, nil, true
		}
	}

	// Material and quantity.
	var matched, quantityFits int
	var materialNotes, quantityNotes []string
	var withDescription int
	for _, it := range d.Items {
		if strings.TrimSpace(it.Description) == "" {
			continue
		}
		withDescription++
		// The first row of the purchase that is the same material, and the first of those
		// whose quantity is also the same.
		var same, sameQty *Item
		var qtyOn Doc
		for _, o := range tx {
			for k := range o.Items {
				cand := &o.Items[k]
				// The same material means alike in words AND not contradicted or unconfirmed by the
				// specifications (see MaterialFit). A row that is only "unverified" is not counted as the
				// same material here: a person decides, instead of the score quietly assuming it.
				if _, fit := MaterialFit(it.Description, it.Specification, cand.Description, cand.Specification); fit != FitCompatible {
					continue
				}
				if same == nil {
					same = cand
				}
				if sameQty == nil && it.Quantity != nil && cand.Quantity != nil &&
					it.Quantity.Cmp(cand.Quantity) == 0 && unitFamily(it.Unit) == unitFamily(cand.Unit) {
					sameQty, qtyOn = cand, o
				}
			}
		}
		if same != nil {
			matched++
			materialNotes = append(materialNotes, fmt.Sprintf("%q appears on the purchase as %q", it.Description, same.Description))
		}
		if sameQty != nil {
			quantityFits++
			quantityNotes = append(quantityNotes, fmt.Sprintf("Quantity %s %s equals the quantity on %s", qty(it.Quantity), it.Unit, bestRefName(qtyOn)))
		}
	}
	if withDescription > 0 {
		if matched == 0 {
			return 0, nil, true
		}
		score += pointsMaterial * matched / withDescription
		note := "Same material: " + strings.Join(materialNotes, "; ")
		if matched < withDescription {
			note = fmt.Sprintf("%d of %d materials appear on this purchase. %s", matched, withDescription, note)
		}
		reasons = append(reasons, note)
		if quantityFits == matched && quantityFits > 0 {
			score += pointsQuantity
			reasons = append(reasons, quantityNotes[0])
		}
	}

	// Dates: in step with the documents already in the purchase, and not before its order.
	if !d.Date.IsZero() {
		var first, last time.Time
		var order time.Time
		for _, o := range tx {
			if o.Date.IsZero() {
				continue
			}
			if first.IsZero() || o.Date.Before(first) {
				first = o.Date
			}
			if o.Date.After(last) {
				last = o.Date
			}
			if o.Type == PurchaseOrder {
				order = o.Date
			}
		}
		switch {
		case !order.IsZero() && d.Date.Before(order):
			return 0, nil, true
		case !last.IsZero() && !d.Date.After(last.AddDate(0, 0, datesWithinDays)):
			score += pointsDates
			span := fmtDate(first)
			if !first.Equal(last) {
				span += " to " + fmtDate(last)
			}
			reasons = append(reasons, fmt.Sprintf("Dated %s, in step with the purchase (%s)", fmtDate(d.Date), span))
		case !last.IsZero():
			reasons = append(reasons, fmt.Sprintf("Dated %s, long after the purchase (last document %s)", fmtDate(d.Date), fmtDate(last)))
		}
	}

	// An invoice for a purchase that has none yet is more likely than for one that has.
	if d.Type == Invoice {
		var existing []string
		for _, o := range tx {
			if o.Type == Invoice {
				existing = append(existing, o.Reference)
			}
		}
		if len(existing) == 0 {
			score += pointsOpenSlot
			reasons = append(reasons, "This purchase has no invoice yet")
		} else {
			score += penaltyHasOne
			reasons = append(reasons, fmt.Sprintf("This purchase already has invoice %s: a second one could be a part-invoice or a duplicate", strings.Join(unique(existing), ", ")))
		}
	}
	return score, reasons, false
}

// markAmbiguous demotes the leading candidates to weak when more than one fits about
// equally well: the honest answer is "cannot tell", not a pick.
func markAmbiguous(cands []Candidate, label map[string]string) {
	var close []int
	for i, c := range cands {
		if c.Strength == Possible && cands[0].Score-c.Score < ambiguityGap {
			close = append(close, i)
		}
	}
	if len(close) < 2 {
		return
	}
	for _, i := range close {
		var others []string
		for _, j := range close {
			if j != i {
				others = append(others, orDash(label[cands[j].TransactionKey], cands[j].TransactionKey))
			}
		}
		cands[i].Strength = Weak
		cands[i].Reasons = append(cands[i].Reasons, fmt.Sprintf("Cannot tell it apart from another purchase that fits as well (%s)", strings.Join(others, ", ")))
	}
}

// ---- normalising ----

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// normRef reduces a reference to letters and digits so "PO/LKP2/0142" and "po lkp2 0142"
// compare equal.
func normRef(s string) string {
	return strings.ToUpper(nonAlnum.ReplaceAllString(strings.ToLower(s), ""))
}

var companySuffix = map[string]bool{"ltd": true, "limited": true, "plc": true, "co": true, "company": true, "nig": true, "nigeria": true}

// supplierKey drops punctuation, capitals and company suffixes: "OKAFOR STEEL LIMITED",
// "Okafor Steel Ltd." and "Okafor Steel" all become "okafor steel".
func supplierKey(s string) string {
	var kept []string
	for _, w := range strings.Fields(nonAlnum.ReplaceAllString(strings.ToLower(s), " ")) {
		if !companySuffix[w] {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

func sameSupplier(a, b string) bool {
	ka, kb := supplierKey(a), supplierKey(b)
	return ka != "" && ka == kb
}

func sameProject(a, b string) bool {
	ka := strings.Join(strings.Fields(nonAlnum.ReplaceAllString(strings.ToLower(a), " ")), " ")
	kb := strings.Join(strings.Fields(nonAlnum.ReplaceAllString(strings.ToLower(b), " ")), " ")
	return ka != "" && ka == kb
}

// materialThreshold is how similar two descriptions must be to count as the same material.
const materialThreshold = 0.6

var (
	reBar     = regexp.MustCompile(`\b(?:(?:reinforcement|reinforcing)\s+)?(?:re)?bars?\b`)
	reY12     = regexp.MustCompile(`\by12\b`)
	reMetres  = regexp.MustCompile(`\b(\d+)\s*(?:metres?|meters?)\b`)
	reSpaceM  = regexp.MustCompile(`\b(\d+)\s+m\b`)
	stopWords = map[string]bool{"length": true, "lengths": true, "pc": true, "pcs": true, "piece": true, "pieces": true,
		"roll": true, "rolls": true, "of": true, "the": true, "and": true, "a": true, "no": true, "nos": true, "x": true}
)

// materialTokens turns a description into its meaningful words, after making the common
// construction spellings agree: "reinforcement bar", "rebar" and "bars" are all "bar";
// "Y12" is the 12mm bar; "12 metre" is "12m"; units and filler words are dropped.
func materialTokens(s string) map[string]bool {
	s = strings.ToLower(s)
	s = reBar.ReplaceAllString(s, "bar")
	s = reY12.ReplaceAllString(s, "12mm")
	s = reMetres.ReplaceAllString(s, "${1}m")
	s = reSpaceM.ReplaceAllString(s, "${1}m")
	tokens := map[string]bool{}
	for _, w := range strings.Fields(nonAlnum.ReplaceAllString(s, " ")) {
		if stopWords[w] {
			continue
		}
		tokens[w] = true
	}
	return tokens
}

// materialSimilarity is the share of meaningful words two descriptions have in common
// (0 to 1). An empty description is similar to nothing.
func materialSimilarity(a, b string) float64 {
	ta, tb := materialTokens(a), materialTokens(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	var common int
	for w := range ta {
		if tb[w] {
			common++
		}
	}
	return float64(common) / float64(len(ta)+len(tb)-common)
}

// unitFamily groups units that count the same thing ("lengths" and "pcs" both count pieces).
func unitFamily(u string) string {
	u = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(u)), "s")
	switch u {
	case "length", "pc", "piece", "no", "each", "unit", "bar":
		return "each"
	}
	return u
}

// ---- small helpers ----

func typeName(t string) string {
	switch t {
	case PurchaseOrder:
		return "purchase order"
	case DeliveryNote:
		return "delivery note"
	case ReceivingReport:
		return "receiving report"
	case Invoice:
		return "invoice"
	}
	return "document"
}

func bestRefName(d Doc) string {
	if d.Reference == "" {
		return ""
	}
	return typeName(d.Type) + " " + d.Reference
}

func orDash(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func fmtDate(t time.Time) string { return t.Format("2 Jan 2006") }

// qty prints an exact quantity without trailing zeros: 92, 12.5.
func qty(r *big.Rat) string {
	if r.IsInt() {
		return r.Num().String()
	}
	return strings.TrimRight(strings.TrimRight(r.FloatString(4), "0"), ".")
}

func unique(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---- documents that name several purchase orders ----

// SplitRefs reads a printed list of purchase orders ("PO-101, PO-102", "PO-101 and PO-102") into the
// separate orders, each as printed, with the same order written twice counted once. It splits only
// where the separator is unmistakable: a comma, semicolon, ampersand, plus, line break, the word "and",
// or a slash with a space on both sides. A slash inside a number ("PO/LKP2/0143") is part of it.
func SplitRefs(s string) []string {
	s = refSeparator.ReplaceAllString(s, "\x00")
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(s, "\x00") {
		part = strings.Trim(part, " \t.:;")
		n := normRef(part)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, part)
	}
	return out
}

var refSeparator = regexp.MustCompile(`(?i)(?:\s*[,;&+\r\n]\s*|\s+and\s+|\s+/\s+)`)

// orderRefs is every purchase order a document prints: in its header, and on its own rows.
type orderRefs struct {
	header []string // the header's orders, as printed
	rows   []string // for each row, the order it names as printed, or ""
	all    []string // every distinct order, as printed, header first, in the order first seen
	// unlabelled counts the rows that name no order of their own.
	unlabelled int
}

func ordersOf(d Doc) orderRefs {
	o := orderRefs{header: SplitRefs(d.PORef), rows: make([]string, len(d.Items))}
	seen := map[string]bool{}
	add := func(ref string) {
		if n := normRef(ref); n != "" && !seen[n] {
			seen[n] = true
			o.all = append(o.all, ref)
		}
	}
	for _, h := range o.header {
		add(h)
	}
	for i, it := range d.Items {
		o.rows[i] = strings.TrimSpace(it.PORef)
		add(o.rows[i])
		if o.rows[i] == "" {
			o.unlabelled++
		}
	}
	return o
}

// routeMulti splits a multi-order document between the purchases it names. A row goes to the purchase
// whose order it names; a row with no order of its own takes the header's order only when the header
// names exactly one. If every row is assigned to a purchase that exists, the document is split: each
// purchase gets its own rows. If any row is not, the whole document is held out of every purchase it
// names, saying what is missing, so a half-known invoice is never half-counted.
func routeMulti(d Doc, o orderRefs, txs []Transaction, view func(int) (map[string]bool, []Doc)) Multi {
	m := Multi{DocID: d.ID, Refs: o.all}
	find := func(ref string) int {
		key := "po:" + normRef(ref)
		for n := range txs {
			if keys, _ := view(n); keys[key] {
				return n
			}
		}
		return -1
	}
	var order []int // purchases in the order first reached
	rowsOf := map[int][]int{}
	var problems []string
	for i, it := range d.Items {
		ref := o.rows[i]
		if ref == "" && len(o.header) == 1 {
			ref = o.header[0]
		}
		name := strings.TrimSpace(it.Description)
		switch {
		case ref == "":
			problems = append(problems, fmt.Sprintf("the row %q does not say which of them it belongs to", name))
		case find(ref) < 0:
			problems = append(problems, fmt.Sprintf("the row %q names %s, which is not a purchase order in this project", name, ref))
		default:
			n := find(ref)
			if _, ok := rowsOf[n]; !ok {
				order = append(order, n)
			}
			rowsOf[n] = append(rowsOf[n], i)
		}
	}
	if len(problems) == 0 {
		for _, n := range order {
			_, gdocs := view(n)
			l := Link{DocID: d.ID, Strength: Strong, Explicit: true, Rows: rowsOf[n]}
			l.Reasons = append(l.Reasons, "Names several purchase orders ("+strings.Join(o.all, ", ")+"); the rows below name this one")
			for _, i := range rowsOf[n] {
				l.Reasons = append(l.Reasons, fmt.Sprintf("Row %q: %s", strings.TrimSpace(d.Items[i].Description), qty(d.Items[i].Quantity)+" "+d.Items[i].Unit))
			}
			if c := contradictions(d, anchorOf(gdocs)); len(c) > 0 {
				l.Strength = Conflicting
				l.Reasons = append(l.Reasons, c...)
				l.Conflicts = c
			}
			m.Parts = append(m.Parts, Part{TransactionKey: txs[n].Key, Link: l})
		}
		return m
	}
	// Held: shown, with the reason, in every purchase it names that exists.
	var named []int
	seen := map[int]bool{}
	for _, ref := range o.all {
		if n := find(ref); n >= 0 && !seen[n] {
			seen[n] = true
			named = append(named, n)
		}
	}
	lead := "it names several purchase orders (" + strings.Join(o.all, ", ") + ")"
	if len(o.all) == 1 {
		lead = "only some of its rows name a purchase order (" + o.all[0] + ")"
	}
	for _, n := range named {
		l := Link{DocID: d.ID, Strength: Conflicting, Explicit: true, MultiOrder: true,
			Conflicts: []string{lead + ", and " + strings.Join(problems, "; ")}}
		l.Reasons = append([]string{strings.ToUpper(lead[:1]) + lead[1:]}, problems...)
		m.Parts = append(m.Parts, Part{TransactionKey: txs[n].Key, Link: l})
	}
	return m
}
