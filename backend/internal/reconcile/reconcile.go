// Package reconcile compares what was ordered, dispatched, received and invoiced for ONE
// purchase, using only ordinary arithmetic on exact fractions.
//
// The model never does this and never decides a discrepancy exists. Everything here is
// plain Go: the same documents always give the same answer, every number is a *big.Rat
// (exact: 0.1 + 0.2 really is 0.3), and every finding carries the page and text of each
// figure it was built from, so a person can check it against the paper.
//
// The rules, from docs/ARCHITECTURE.md:
//   - Only documents a person has CONFIRMED are used. Others are listed as waiting.
//   - Rows are aligned across documents by material (the same notion of "same material" as
//     matching). A row that could be two things is a question for a person, not a guess.
//   - Quantities are summed per material across all documents of a kind, so several
//     deliveries and several receiving reports are handled.
//   - A shortfall against the order is a shortage only if nothing says more is coming. If a
//     later delivery is scheduled it is OUTSTANDING; if the schedule is unknown it is
//     outstanding with no date. Neither is a discrepancy.
//   - A missing value stays missing. It is never treated as zero.
//   - Wording never accuses anyone. A difference "needs review".
package reconcile

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"siteledger/internal/match"
)

// Document types, as stored.
const (
	PurchaseOrder   = "purchase_order"
	DeliveryNote    = "delivery_note"
	ReceivingReport = "receiving_report"
	Invoice         = "invoice"
)

// Finding kinds (the same names the database design uses).
const (
	QuantityMismatch  = "quantity_mismatch"
	PriceMismatch     = "price_mismatch"
	MissingDocument   = "missing_document"
	PossibleDuplicate = "possible_duplicate"
	AmountMismatch    = "amount_mismatch"
)

// Item is one material row of a document. Quantity and UnitPrice are nil when the document
// does not show them (or they could not be read): nil is "not known", never zero.
type Item struct {
	ID          string
	Description string
	// Specification is the technical specification printed on the row ("12mm", "BS 4449 Grade 500B"),
	// empty when the row states none. Two rows with the same description but different specifications
	// are different materials; an empty one is never assumed to equal a stated one.
	Specification string
	Unit          string
	Quantity      *big.Rat
	UnitPrice     *big.Rat
	// Total is the line total printed on the row, nil when the row shows none or it could not be read.
	// It exists so the row's own arithmetic can be checked: quantity times unit price against this.
	Total *big.Rat
	// Line is the row's position on its document (1, 2, ...), 0 when unknown. It names the row in a
	// finding's fingerprint, which must survive the row being read again.
	Line int
	// Verified is true when a person has confirmed this row's values.
	Verified bool
	Page     int
	Excerpt  string
}

// Doc is one document of the purchase.
type Doc struct {
	ID        string
	Filename  string
	Type      string
	Reference string
	Verified  bool // confirmed by a person; only these are used
	// Excluded, when not empty, holds a confirmed document out of the figures and says why (what in it
	// contradicts the rest of the purchase). It is different from a document nobody has confirmed yet:
	// this one was confirmed, and is still left out until the contradiction is dealt with.
	Excluded string
	// MultiOrder says the document was held out because it names several purchase orders and its rows
	// are not all assigned to one yet; Excluded then lists what is missing.
	MultiOrder bool
	Scheduled  time.Time // a later delivery this document promises; zero if none
	// ScheduledPage and ScheduledExcerpt say where on the paper that promise is printed, so the date can be
	// shown with its evidence like every other figure.
	ScheduledPage    int
	ScheduledExcerpt string
	Items            []Item
}

// Evidence is one figure a finding was built from, with where to find it on the paper.
type Evidence struct {
	DocumentID string
	Filename   string
	LineItemID string
	Page       int
	Excerpt    string
	Field      string // "quantity", "unit price", ...
	Value      string
}

// Finding is something a person should look at.
type Finding struct {
	Kind        string
	Priority    string // high, medium, low
	Summary     string // plain words, never an accusation
	Material    string
	Unit        string
	Expected    *big.Rat // what the other side of the comparison shows
	Actual      *big.Rat
	Difference  *big.Rat // always positive
	Fingerprint string   // the same finding gets the same fingerprint on every run
	Evidence    []Evidence
	// AtStake is what the difference comes to at the invoice's own unit price. Only a quantity billed
	// but not recorded as received carries one, and only when the invoices give one clear price.
	AtStake *AtStake
}

// AtStake is a quantity difference worked out in money: Amount is the difference times UnitPrice,
// exactly, with nothing added (no tax, no discount). UnitPrice is printed on the invoice named here.
type AtStake struct {
	Amount     *big.Rat
	UnitPrice  *big.Rat
	DocumentID string
	Filename   string
	Page       int
}

// Row is one material with its four totals. A nil total means no confirmed document of
// that kind shows the material.
type Row struct {
	Material   string
	Unit       string
	Ordered    *big.Rat
	Dispatched *big.Rat
	Received   *big.Rat
	Invoiced   *big.Rat
	// Comparable is false when the documents use units that cannot be compared.
	Comparable bool
	// Wordings lists the different words the documents used for this material, each with where it was
	// used. Empty when every document words it the same (ignoring capitals and spacing). The grouping
	// is done by the program's fixed rules in package match, never by the model.
	Wordings []Wording
}

// Wording is one way a material was written on paper, and the documents that wrote it that way.
type Wording struct {
	Description   string
	Specification string
	Sources       []WordingSource
}

// WordingSource is one row on one document that used a wording.
type WordingSource struct {
	DocumentID string
	Filename   string
	Page       int
}

// Outstanding is a quantity ordered but not yet received, with the delivery promised for it.
type Outstanding struct {
	Material  string
	Unit      string
	Quantity  *big.Rat
	Scheduled time.Time // zero when no document says when
	// ScheduledFrom is the document, page and words the date was read from; nil when there is no date.
	ScheduledFrom *Evidence
}

// Held is a confirmed document that is part of the purchase but left out of its figures because
// something in it contradicts the rest of the purchase. Nothing about it is discarded.
type Held struct {
	DocumentID string
	Filename   string
	Type       string
	Reason     string
}

// Waiting is a document that is part of the purchase but not confirmed yet.
type Waiting struct {
	DocumentID string
	Filename   string
	Type       string
}

// Result is the whole picture of one purchase.
type Result struct {
	Key         string
	Label       string
	Rows        []Row
	Findings    []Finding
	Outstanding []Outstanding
	Waiting     []Waiting
	Excluded    []Held
	// Questions are things the code could not decide and a person must: a row that could be
	// two materials, units that cannot be compared, a quantity that could not be read.
	Questions []string
}

// Q prints an exact quantity or price without trailing zeros: 92, 0.3, 9500.5.
func Q(r *big.Rat) string {
	if r == nil {
		return ""
	}
	if r.IsInt() {
		return r.Num().String()
	}
	// Eight places, not four: quantity and price carry up to four each, so their product can carry
	// eight, and an exact figure must not be shown rounded.
	return strings.TrimRight(strings.TrimRight(r.FloatString(8), "0"), ".")
}

// Reconcile works out one purchase. key and label name it (as the matcher does).
func Reconcile(key, label string, docs []Doc) Result {
	res := Result{Key: key, Label: label, Rows: []Row{}, Findings: []Finding{}, Outstanding: []Outstanding{}, Waiting: []Waiting{}, Questions: []string{}}

	var verified []Doc
	// waiting holds the kinds of document that exist but are not counted (not confirmed yet, or held
	// out), so a kind that is there is never reported as missing.
	waiting := map[string]bool{}
	for _, d := range docs {
		switch {
		case !d.Verified:
			res.Waiting = append(res.Waiting, Waiting{DocumentID: d.ID, Filename: d.Filename, Type: d.Type})
			waiting[d.Type] = true
		case d.Excluded != "":
			// Confirmed, but contradicted by the rest of the purchase: its figures are not used, and it is said
			// so in plain words instead of the document quietly vanishing.
			res.Excluded = append(res.Excluded, Held{DocumentID: d.ID, Filename: d.Filename, Type: d.Type, Reason: d.Excluded})
			res.Questions = append(res.Questions, heldQuestion(d))
			waiting[d.Type] = true
		default:
			verified = append(verified, d)
		}
	}

	counted, heldCopies, dupFindings := dedupeInvoices(key, verified)
	res.Findings = append(res.Findings, dupFindings...)
	res.Excluded = append(res.Excluded, heldCopies...)
	// A kind of document is "here" only if something of it is counted. Copies held out for disagreeing are
	// there but not counted, so (like any other held-out document) they make the kind waiting, never
	// "here" (an invoice with no receiving report) and never "missing" (no invoice yet).
	has := map[string]bool{}
	for _, d := range counted {
		has[d.Type] = true
	}
	for _, h := range heldCopies {
		waiting[h.Type] = true
	}

	clusters := align(counted, &res)
	var latestSchedule time.Time
	var scheduleFrom *Evidence
	for _, d := range counted {
		if d.Scheduled.After(latestSchedule) {
			latestSchedule = d.Scheduled
			scheduleFrom = &Evidence{DocumentID: d.ID, Filename: d.Filename, Page: d.ScheduledPage, Excerpt: d.ScheduledExcerpt,
				Field: "delivery date", Value: d.Scheduled.Format("2006-01-02")}
		}
	}

	for _, c := range clusters {
		row, findings, out := compare(key, c, latestSchedule, scheduleFrom, &res)
		res.Rows = append(res.Rows, row)
		res.Findings = append(res.Findings, findings...)
		if out != nil {
			res.Outstanding = append(res.Outstanding, *out)
		}
	}

	res.Findings = append(res.Findings, amountMismatches(counted)...)
	res.Findings = append(res.Findings, missingDocuments(key, counted, has, waiting)...)

	rank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.SliceStable(res.Findings, func(i, j int) bool { return rank[res.Findings[i].Priority] < rank[res.Findings[j].Priority] })
	return res
}

// heldQuestion explains, for a person, why a confirmed document is not counted. It describes what
// does not agree and what to do; it does not say anyone did anything wrong.
func heldQuestion(d Doc) string {
	name := docLabel(d)
	if d.Filename != "" && name != d.Filename {
		name += " (" + d.Filename + ")"
	}
	if d.MultiOrder {
		return fmt.Sprintf("%s is not counted in this purchase because %s. Open it on the review page, give each row its purchase order in \"Purchase order of this row\", and confirm it again. Until then none of its figures are counted in any purchase.",
			capitalised(name), d.Excluded)
	}
	return fmt.Sprintf("%s is not counted in this purchase: it is tied to it by a number printed on it, but something on it does not agree with the rest (%s). Its figures are left out until a person checks it. If a value was misread, correct it on the review page and confirm the document again; if it really belongs to another purchase, it stays out of this one.",
		capitalised(name), d.Excluded)
}

// capitalised upper-cases the first letter of a sentence's opening words, whole characters at a time.
func capitalised(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// ---- duplicates ----

// dedupeInvoices deals with an invoice that arrived more than once (the same document number).
//
//   - If every copy shows the same invoice data, the invoice is counted once and reported as a
//     possible duplicate, as always.
//   - If any two copies show different data, nothing says which is the genuine one, so none of them is
//     counted until a person decides. They are returned as held out, with a finding that names the
//     documents and what differs. Picking one (the first in whatever order they happened to arrive)
//     would put a guess into the totals.
//
// The copies are never discarded from the record. The result does not depend on the order the
// documents arrive in. Invoices without a number, and every other kind of document, pass through.
func dedupeInvoices(key string, docs []Doc) (counted []Doc, held []Held, findings []Finding) {
	groups := map[string][]Doc{}
	var order []string
	for _, d := range docs {
		ref := match.NormRef(d.Reference)
		if d.Type != Invoice || ref == "" {
			continue
		}
		if _, ok := groups[ref]; !ok {
			order = append(order, ref)
		}
		groups[ref] = append(groups[ref], d)
	}
	// A fixed order inside each group, so the same documents always give the same answer.
	for _, g := range groups {
		sort.SliceStable(g, func(i, j int) bool {
			if g[i].Filename != g[j].Filename {
				return g[i].Filename < g[j].Filename
			}
			return g[i].ID < g[j].ID
		})
	}
	equivalent := map[string]bool{}
	for _, ref := range order {
		g := groups[ref]
		same := true
		for i := range g {
			for j := i + 1; j < len(g); j++ {
				if !sameInvoiceData(g[i], g[j]) {
					same = false
				}
			}
		}
		equivalent[ref] = same
		if len(g) < 2 {
			continue
		}
		if same {
			findings = append(findings, copiesFinding(key, ref, g))
		} else {
			findings = append(findings, conflictingCopiesFinding(key, ref, g))
			for _, d := range g {
				held = append(held, Held{DocumentID: d.ID, Filename: d.Filename, Type: d.Type,
					Reason: fmt.Sprintf("it shares the invoice number %s with another document that shows different data", d.Reference)})
			}
		}
	}

	placed := map[string]bool{}
	for _, d := range docs {
		ref := match.NormRef(d.Reference)
		if d.Type != Invoice || ref == "" {
			counted = append(counted, d)
			continue
		}
		if placed[ref] {
			continue
		}
		placed[ref] = true
		if equivalent[ref] {
			counted = append(counted, groups[ref][0]) // the copies agree, so which one is counted changes nothing
		}
	}
	return counted, held, findings
}

// copiesFinding is the finding for copies that agree: counted once, worth a look.
func copiesFinding(key, ref string, g []Doc) Finding {
	var names []string
	var ev []Evidence
	for _, d := range g {
		names = append(names, d.Filename)
		ev = append(ev, invoiceEvidence(d))
	}
	return Finding{
		Kind: PossibleDuplicate, Priority: "medium",
		Summary:     fmt.Sprintf("Invoice %s arrived %d times (%s). It is counted once. Needs review: confirm these are copies of one invoice.", g[0].Reference, len(g), strings.Join(names, ", ")),
		Fingerprint: strings.Join([]string{PossibleDuplicate, key, ref}, "|"), Evidence: ev,
	}
}

// conflictingCopiesFinding is the finding for copies that do not agree. It says what differs and that
// none is counted, and accuses nobody: two documents with one number and different contents may be a
// correction, a re-issue, a misread or a typing slip.
func conflictingCopiesFinding(key, ref string, g []Doc) Finding {
	var names []string
	var ev []Evidence
	for _, d := range g {
		names = append(names, d.Filename)
		ev = append(ev, invoiceEvidence(d))
	}
	var diffs []difference
	for i := range g {
		for j := i + 1; j < len(g); j++ {
			if !sameInvoiceData(g[i], g[j]) {
				diffs = append(diffs, differencesBetween(g[i], g[j])...)
			}
		}
	}
	var told []string
	for n, d := range diffs {
		if n < 3 {
			told = append(told, d.text)
		}
		if n < 8 {
			ev = append(ev, d.evidence...)
		}
	}
	summary := fmt.Sprintf("Invoice %s arrived %d times (%s), and the copies show different information", g[0].Reference, len(g), strings.Join(names, ", "))
	if len(told) > 0 {
		summary += ": " + strings.Join(told, "; ")
		if len(diffs) > len(told) {
			summary += fmt.Sprintf("; and %d more difference(s)", len(diffs)-len(told))
		}
	}
	summary += ". It cannot be told which copy is right, so none of them is counted until a person checks. The documents are all kept. Needs review."
	return Finding{
		Kind: PossibleDuplicate, Priority: "high", Summary: summary,
		Fingerprint: strings.Join([]string{PossibleDuplicate, key, ref, "conflict"}, "|"), Evidence: ev,
	}
}

func invoiceEvidence(d Doc) Evidence {
	e := Evidence{DocumentID: d.ID, Filename: d.Filename, Page: 1, Excerpt: "Invoice " + d.Reference, Field: "reference", Value: d.Reference}
	if len(d.Items) > 0 {
		e.Page, e.Excerpt, e.LineItemID = max(d.Items[0].Page, 1), d.Items[0].Excerpt, d.Items[0].ID
	}
	return e
}

// ---- are two copies the same invoice data? ----

// sameInvoiceData reports whether two documents show the same rows, whatever order the rows are in:
// every row of one pairs with exactly one row of the other, and paired rows agree (see sameRow). Rows
// are not compared by position.
func sameInvoiceData(a, b Doc) bool {
	if len(a.Items) != len(b.Items) {
		return false
	}
	return pairsOneToOne(len(a.Items), func(i, j int) bool { return sameRow(a.Items[i], b.Items[j]) })
}

// pairsOneToOne reports whether n things on one side can each be paired with a different one of n things
// on the other, where ok says which pairs are allowed. A thing may be allowed with several partners (the
// material rule is not exact), so taking the first partner found is not enough: this finds a complete
// pairing if one exists, whichever order the rows are listed in (augmenting paths).
func pairsOneToOne(n int, ok func(i, j int) bool) bool {
	owner := make([]int, n) // for each thing on the right, the thing on the left paired with it, or -1
	for i := range owner {
		owner[i] = -1
	}
	var pair func(i int, seen []bool) bool
	pair = func(i int, seen []bool) bool {
		for j := 0; j < n; j++ {
			if seen[j] || !ok(i, j) {
				continue
			}
			seen[j] = true
			if owner[j] == -1 || pair(owner[j], seen) {
				owner[j] = i
				return true
			}
		}
		return false
	}
	for i := 0; i < n; i++ {
		if !pair(i, make([]bool, n)) {
			return false
		}
	}
	return true
}

// sameRow is true when two rows describe the same line of an invoice: the same material (by the very
// rule used to align materials elsewhere, so the two stages cannot disagree), the same unit, and the
// same quantity, unit price and printed total. A figure missing from both is the same; a figure on one
// and not the other is not: that cannot be told to be the same, so it is not assumed to be.
func sameRow(a, b Item) bool {
	return sameMaterialText(a, b) && match.SameUnit(a.Unit, b.Unit) &&
		sameNumber(a.Quantity, b.Quantity) && sameNumber(a.UnitPrice, b.UnitPrice) && sameNumber(a.Total, b.Total)
}

func sameNumber(x, y *big.Rat) bool {
	if x == nil || y == nil {
		return x == nil && y == nil
	}
	return x.Cmp(y) == 0
}

func squash(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

// sameMaterialText: the same words after tidying case and spacing, or the same material by the
// matcher's own rule (which also reads sizes, grades and specifications).
func sameMaterialText(a, b Item) bool {
	if squash(a.Description) == squash(b.Description) && squash(a.Specification) == squash(b.Specification) {
		return true
	}
	_, fit := match.MaterialFit(a.Description, a.Specification, b.Description, b.Specification)
	return fit == match.FitCompatible
}

// ---- what differs between two copies ----

type difference struct {
	text     string
	evidence []Evidence
}

func figure(r *big.Rat) string {
	if r == nil {
		return "not shown"
	}
	return Q(r)
}

func rowEvidenceFor(d Doc, it Item, field, value string) Evidence {
	return Evidence{DocumentID: d.ID, Filename: d.Filename, LineItemID: it.ID, Page: max(it.Page, 1), Excerpt: it.Excerpt, Field: field, Value: value}
}

// differencesBetween lists what differs between two copies, for the person reading the finding. It
// pairs rows by material and prefers the row with the same quantity, then reports each figure that
// does not agree, and any row that has no partner. It only explains: whether the copies count is
// decided by sameInvoiceData.
func differencesBetween(a, b Doc) []difference {
	usedB := make([]bool, len(b.Items))
	var out []difference
	partner := func(it Item, loose bool) int {
		best := -1
		for j, o := range b.Items {
			if usedB[j] {
				continue
			}
			ok := sameMaterialText(it, o)
			if loose {
				ok = match.MaterialSimilarity(it.Description, o.Description) >= match.MaterialThreshold
			}
			if !ok {
				continue
			}
			if best == -1 {
				best = j
			}
			if sameNumber(it.Quantity, o.Quantity) {
				return j
			}
		}
		return best
	}
	unmatched := []int{}
	partners := make([]int, len(a.Items))
	for i, it := range a.Items {
		partners[i] = partner(it, false)
		if partners[i] >= 0 {
			usedB[partners[i]] = true
		} else {
			unmatched = append(unmatched, i)
		}
	}
	for _, i := range unmatched {
		partners[i] = partner(a.Items[i], true) // the same words, but not the same specification
		if partners[i] >= 0 {
			usedB[partners[i]] = true
		}
	}
	for i, it := range a.Items {
		j := partners[i]
		if j < 0 {
			out = append(out, difference{
				text:     fmt.Sprintf("the row %q is on %s but has no matching row on %s", it.Description, a.Filename, b.Filename),
				evidence: []Evidence{rowEvidenceFor(a, it, "row", it.Description)}})
			continue
		}
		o := b.Items[j]
		add := func(what, x, y string) {
			out = append(out, difference{
				text:     fmt.Sprintf("the %s of %q is %s on %s but %s on %s", what, it.Description, x, a.Filename, y, b.Filename),
				evidence: []Evidence{rowEvidenceFor(a, it, what, x), rowEvidenceFor(b, o, what, y)}})
		}
		if !sameNumber(it.Quantity, o.Quantity) {
			add("quantity", figure(it.Quantity), figure(o.Quantity))
		}
		if !sameNumber(it.UnitPrice, o.UnitPrice) {
			add("unit price", figure(it.UnitPrice), figure(o.UnitPrice))
		}
		if !sameNumber(it.Total, o.Total) {
			add("line total", figure(it.Total), figure(o.Total))
		}
		if !match.SameUnit(it.Unit, o.Unit) {
			add("unit", orWord(it.Unit, "not shown"), orWord(o.Unit, "not shown"))
		}
		if !sameMaterialText(it, o) {
			add("specification", orWord(it.Specification, "not shown"), orWord(o.Specification, "not shown"))
		}
	}
	for j, o := range b.Items {
		if !usedB[j] {
			out = append(out, difference{
				text:     fmt.Sprintf("the row %q is on %s but has no matching row on %s", o.Description, b.Filename, a.Filename),
				evidence: []Evidence{rowEvidenceFor(b, o, "row", o.Description)}})
		}
	}
	return out
}

// ---- aligning rows into materials ----

type member struct {
	doc  Doc
	item Item
}

type cluster struct {
	rep     string
	members []member
}

const ambiguityGap = 0.1

// align puts the material rows of all documents into clusters, one per material. The order's
// rows are placed first, so the order names the materials. A row that fits two clusters about
// equally well is left out and raised as a question: guessing would put a quantity under the
// wrong material.
func align(docs []Doc, res *Result) []*cluster {
	ordered := make([]Doc, 0, len(docs))
	for _, t := range []string{PurchaseOrder, DeliveryNote, ReceivingReport, Invoice} {
		for _, d := range docs {
			if d.Type == t {
				ordered = append(ordered, d)
			}
		}
	}
	hasOrder := false
	for _, d := range docs {
		if d.Type == PurchaseOrder {
			hasOrder = true
		}
	}

	var clusters []*cluster
	for _, d := range ordered {
		for _, it := range d.Items {
			if strings.TrimSpace(it.Description) == "" {
				res.Questions = append(res.Questions, fmt.Sprintf("A row on %s has no description, so it could not be placed under a material.", d.Filename))
				continue
			}
			best, second := -1, -1
			var bestSim, secondSim float64
			// A cluster that is alike in words but whose specification cannot be confirmed (see
			// match.MaterialFit) is remembered, so the row can be raised as a question instead of
			// being merged or silently made a new material.
			unverified := -1
			var unverifiedSim float64
			var unverifiedItem Item
			for i, c := range clusters {
				var s, u float64
				var uItem Item
				for _, m := range c.members {
					sim, fit := match.MaterialFit(it.Description, it.Specification, m.item.Description, m.item.Specification)
					switch fit {
					case match.FitCompatible:
						s = max(s, sim)
					case match.FitUnverified:
						if sim > u {
							u, uItem = sim, m.item
						}
					}
					// FitIncompatible and FitDifferent: this cluster is not this material.
				}
				switch {
				case s > bestSim:
					second, secondSim = best, bestSim
					best, bestSim = i, s
				case s > secondSim:
					second, secondSim = i, s
				}
				if s == 0 && u > unverifiedSim {
					unverified, unverifiedSim, unverifiedItem = i, u, uItem
				}
			}
			switch {
			case best >= 0 && bestSim >= match.MaterialThreshold:
				if second >= 0 && secondSim >= match.MaterialThreshold && bestSim-secondSim < ambiguityGap {
					res.Questions = append(res.Questions, fmt.Sprintf("Could not tell which material the row %q on %s belongs to: it fits both %q and %q about equally. Its quantity is left out until a person decides.",
						it.Description, d.Filename, clusters[best].rep, clusters[second].rep))
					continue
				}
				clusters[best].members = append(clusters[best].members, member{d, it})
			case unverified >= 0:
				res.Questions = append(res.Questions, fmt.Sprintf("Could not tell whether the row %s on %s is the same material as %s: a specification is stated on one of them and nothing on the other confirms it. Its quantity is left out until a person decides.",
					describe(it), d.Filename, describe(unverifiedItem)))
				continue
			default:
				if hasOrder && d.Type != PurchaseOrder {
					res.Questions = append(res.Questions, fmt.Sprintf("%s on %s does not appear on the purchase order.", describe(it), d.Filename))
				}
				clusters = append(clusters, &cluster{rep: it.Description, members: []member{{d, it}}})
			}
		}
	}
	labelSplitMaterials(clusters)
	return clusters
}

// describe names a row for a person: its description, and its specification when it has one.
func describe(it Item) string {
	if strings.TrimSpace(it.Specification) == "" {
		return fmt.Sprintf("%q", it.Description)
	}
	return fmt.Sprintf("%q (specification: %s)", it.Description, strings.TrimSpace(it.Specification))
}

// labelSplitMaterials makes two rows that read alike but are different materials tell apart. When two
// clusters have the same description and only the specification separates them, each gets its
// specification in its name ("Reinforcement bar (12mm)", "Reinforcement bar (16mm)"), so the two rows
// of the table cannot be mistaken for one. A material with no look-alike keeps exactly its name, so
// nothing already recorded about it changes.
func labelSplitMaterials(clusters []*cluster) {
	split := make([]bool, len(clusters))
	for i := range clusters {
		for j := range clusters {
			if i != j && match.MaterialSimilarity(clusters[i].rep, clusters[j].rep) >= match.MaterialThreshold {
				split[i] = true
			}
		}
	}
	for i, c := range clusters {
		if !split[i] {
			continue
		}
		label := "no specification stated"
		for _, m := range c.members {
			if sp := strings.TrimSpace(m.item.Specification); sp != "" {
				label = sp
				break
			}
		}
		c.rep = c.rep + " (" + label + ")"
	}
}

// ---- comparing one material ----

func compare(key string, c *cluster, schedule time.Time, scheduleFrom *Evidence, res *Result) (Row, []Finding, *Outstanding) {
	row := Row{Material: c.rep, Comparable: true, Wordings: wordings(c)}

	// One unit for the material; units that cannot be compared stop the comparison.
	for _, m := range c.members {
		if strings.TrimSpace(m.item.Unit) == "" {
			continue
		}
		if row.Unit == "" {
			row.Unit = m.item.Unit
		} else if !match.SameUnit(row.Unit, m.item.Unit) {
			row.Comparable = false
		}
	}
	if !row.Comparable {
		res.Questions = append(res.Questions, fmt.Sprintf("The units for %q differ between documents (%s). Quantities are not compared until a person checks the unit.", c.rep, unitsUsed(c)))
	}

	// Totals per kind of document. A kind with an unreadable quantity has no total.
	sums := map[string]*big.Rat{}
	unknown := map[string]bool{}
	for _, m := range c.members {
		if m.item.Quantity == nil {
			unknown[m.doc.Type] = true
			res.Questions = append(res.Questions, fmt.Sprintf("The quantity of %q on %s could not be read, so that document is left out of the comparison for this material.", m.item.Description, m.doc.Filename))
			continue
		}
		if sums[m.doc.Type] == nil {
			sums[m.doc.Type] = new(big.Rat)
		}
		sums[m.doc.Type].Add(sums[m.doc.Type], m.item.Quantity)
	}
	total := func(t string) *big.Rat {
		if unknown[t] {
			return nil
		}
		return sums[t]
	}
	ord, dis, rec, inv := total(PurchaseOrder), total(DeliveryNote), total(ReceivingReport), total(Invoice)
	row.Ordered, row.Dispatched, row.Received, row.Invoiced = ord, dis, rec, inv

	if !row.Comparable {
		return row, nil, nil
	}

	var findings []Finding
	add := func(f Finding) {
		f.Material, f.Unit = c.rep, row.Unit
		findings = append(findings, f)
	}
	fp := func(variant string) string {
		return strings.Join([]string{QuantityMismatch, key, match.NormRef(c.rep), variant}, "|")
	}
	unit := orWord(row.Unit, "units")

	// Quantities are compared in one order and the first difference is the finding, so one
	// material gives one finding, not three restatements of the same gap.
	switch {
	case inv != nil && rec != nil && inv.Cmp(rec) > 0:
		diff := new(big.Rat).Sub(inv, rec)
		add(Finding{Kind: QuantityMismatch, Priority: "high", Expected: rec, Actual: inv, Difference: diff, Fingerprint: fp("invoiced-vs-received"),
			Summary:  fmt.Sprintf("%s %s of %s were invoiced but %s were recorded as received: a difference of %s %s. Needs review.", Q(inv), unit, c.rep, Q(rec), Q(diff), unit),
			Evidence: evidence(c, "quantity", ReceivingReport, Invoice), AtStake: atStake(c, diff)})
	case inv != nil && rec != nil && inv.Cmp(rec) < 0:
		diff := new(big.Rat).Sub(rec, inv)
		add(Finding{Kind: QuantityMismatch, Priority: "low", Expected: rec, Actual: inv, Difference: diff, Fingerprint: fp("invoiced-vs-received"),
			Summary:  fmt.Sprintf("%s %s of %s were recorded as received but only %s were invoiced: a difference of %s %s. The rest may be invoiced later. Needs review.", Q(rec), unit, c.rep, Q(inv), Q(diff), unit),
			Evidence: evidence(c, "quantity", ReceivingReport, Invoice)})
	case rec != nil && dis != nil && rec.Cmp(dis) != 0:
		diff := new(big.Rat).Abs(new(big.Rat).Sub(dis, rec))
		what := "fewer were recorded as received than the delivery note says were dispatched"
		if rec.Cmp(dis) > 0 {
			what = "more were recorded as received than the delivery note says were dispatched"
		}
		add(Finding{Kind: QuantityMismatch, Priority: "medium", Expected: dis, Actual: rec, Difference: diff, Fingerprint: fp("received-vs-dispatched"),
			Summary:  fmt.Sprintf("For %s, %s: %s dispatched, %s received, a difference of %s %s. Needs review.", c.rep, what, Q(dis), Q(rec), Q(diff), unit),
			Evidence: evidence(c, "quantity", DeliveryNote, ReceivingReport)})
	case rec != nil && ord != nil && rec.Cmp(ord) > 0:
		diff := new(big.Rat).Sub(rec, ord)
		add(Finding{Kind: QuantityMismatch, Priority: "low", Expected: ord, Actual: rec, Difference: diff, Fingerprint: fp("received-vs-ordered"),
			Summary:  fmt.Sprintf("%s %s of %s were recorded as received but %s were ordered: %s %s more than ordered. Needs review.", Q(rec), unit, c.rep, Q(ord), Q(diff), unit),
			Evidence: evidence(c, "quantity", PurchaseOrder, ReceivingReport)})
	}

	// A price printed on both the order and the invoice must agree.
	if po, in := firstPrice(c, PurchaseOrder), firstPrice(c, Invoice); po != nil && in != nil && po.item.UnitPrice.Cmp(in.item.UnitPrice) != 0 {
		diff := new(big.Rat).Abs(new(big.Rat).Sub(in.item.UnitPrice, po.item.UnitPrice))
		prio := "medium"
		if in.item.UnitPrice.Cmp(po.item.UnitPrice) > 0 {
			prio = "high"
		}
		add(Finding{Kind: PriceMismatch, Priority: prio, Expected: po.item.UnitPrice, Actual: in.item.UnitPrice, Difference: diff,
			Fingerprint: strings.Join([]string{PriceMismatch, key, match.NormRef(c.rep)}, "|"),
			Summary:     fmt.Sprintf("%s is invoiced at %s per %s but the purchase order says %s: a difference of %s. Needs review.", c.rep, Q(in.item.UnitPrice), orWord(row.Unit, "unit"), Q(po.item.UnitPrice), Q(diff)),
			Evidence:    evidenceOf([]member{*po, *in}, "unit price", func(i Item) *big.Rat { return i.UnitPrice })})
	}

	// What is still to come. If the invoice already claims more than was received, the gap
	// is the finding above, not something outstanding.
	var out *Outstanding
	base := rec
	if base == nil {
		base = dis
	}
	if ord != nil && base != nil && ord.Cmp(base) > 0 && !(inv != nil && rec != nil && inv.Cmp(rec) > 0) {
		out = &Outstanding{Material: c.rep, Unit: row.Unit, Quantity: new(big.Rat).Sub(ord, base), Scheduled: schedule}
		if !schedule.IsZero() {
			out.ScheduledFrom = scheduleFrom
		}
	}
	return row, findings, out
}

func unitsUsed(c *cluster) string {
	seen := map[string]bool{}
	var parts []string
	for _, m := range c.members {
		u := strings.TrimSpace(m.item.Unit)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		parts = append(parts, fmt.Sprintf("%s on %s", u, m.doc.Filename))
	}
	return strings.Join(parts, ", ")
}

func orWord(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

// wordings lists the distinct ways the cluster's rows are worded, in the order they were first met. Two
// rows are the same wording when their description and specification match once capitals and spacing are
// ignored. A material worded one way everywhere has nothing to explain, so it returns nil.
func wordings(c *cluster) []Wording {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	var out []Wording
	type wordKey struct{ description, specification string }
	index := map[wordKey]int{}
	for _, m := range c.members {
		key := wordKey{norm(m.item.Description), norm(m.item.Specification)}
		i, seen := index[key]
		if !seen {
			i = len(out)
			index[key] = i
			out = append(out, Wording{Description: strings.Join(strings.Fields(m.item.Description), " "), Specification: strings.Join(strings.Fields(m.item.Specification), " ")})
		}
		out[i].Sources = append(out[i].Sources, WordingSource{DocumentID: m.doc.ID, Filename: m.doc.Filename, Page: max(m.item.Page, 1)})
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// atStake works out what a quantity difference comes to at the invoice's own unit price. It answers only
// when every invoice row for the material that prints a price prints the same one: with two different
// prices there is no single figure to multiply by, and a guess would be a number the paper does not
// support. It adds nothing else (no tax, no discount) and says whose price it is.
func atStake(c *cluster, diff *big.Rat) *AtStake {
	var first *member
	for i := range c.members {
		m := &c.members[i]
		if m.doc.Type != Invoice || m.item.UnitPrice == nil {
			continue
		}
		if first == nil {
			first = m
		} else if first.item.UnitPrice.Cmp(m.item.UnitPrice) != 0 {
			return nil
		}
	}
	if first == nil {
		return nil
	}
	return &AtStake{
		Amount:     new(big.Rat).Mul(diff, first.item.UnitPrice),
		UnitPrice:  new(big.Rat).Set(first.item.UnitPrice),
		DocumentID: first.doc.ID, Filename: first.doc.Filename, Page: max(first.item.Page, 1),
	}
}

func firstPrice(c *cluster, docType string) *member {
	for i := range c.members {
		if c.members[i].doc.Type == docType && c.members[i].item.UnitPrice != nil {
			return &c.members[i]
		}
	}
	return nil
}

func evidence(c *cluster, field string, types ...string) []Evidence {
	var ms []member
	for _, m := range c.members {
		for _, t := range types {
			if m.doc.Type == t {
				ms = append(ms, m)
			}
		}
	}
	return evidenceOf(ms, field, func(i Item) *big.Rat { return i.Quantity })
}

func evidenceOf(ms []member, field string, value func(Item) *big.Rat) []Evidence {
	var out []Evidence
	for _, m := range ms {
		v := value(m.item)
		if v == nil {
			continue
		}
		out = append(out, Evidence{DocumentID: m.doc.ID, Filename: m.doc.Filename, LineItemID: m.item.ID,
			Page: max(m.item.Page, 1), Excerpt: m.item.Excerpt, Field: field, Value: Q(v)})
	}
	return out
}

// ---- a row's own arithmetic ----

// amountMismatches checks each row of the confirmed documents: quantity times unit price must equal the
// line total printed on the row. The comparison is exact (fractions, never floating point) and made
// only when the row is confirmed and shows all three values; a value that is missing, unreadable or
// not confirmed is never guessed, so such a row produces no finding at all.
//
// A difference is a reason to look, not a verdict: a discount, an adjustment, a price quoted per
// another unit or a typing slip on the paper could each explain it. The finding says so.
func amountMismatches(docs []Doc) []Finding {
	var out []Finding
	for _, d := range docs {
		if !d.Verified {
			continue
		}
		for n, it := range d.Items {
			if !it.Verified || it.Quantity == nil || it.UnitPrice == nil || it.Total == nil {
				continue
			}
			expected := new(big.Rat).Mul(it.Quantity, it.UnitPrice)
			if expected.Cmp(it.Total) == 0 {
				continue
			}
			diff := new(big.Rat).Abs(new(big.Rat).Sub(it.Total, expected))
			line := it.Line
			if line == 0 {
				line = n + 1
			}
			// Printed higher than the arithmetic gives, on an invoice, is the case that costs money.
			prio := "medium"
			if d.Type == Invoice && it.Total.Cmp(expected) > 0 {
				prio = "high"
			}
			out = append(out, Finding{
				Kind: AmountMismatch, Priority: prio, Material: it.Description,
				Expected: expected, Actual: it.Total, Difference: diff,
				// The row is named by its document and position, so the same finding is the same finding
				// on every run, and two rows of one document (even of one material) never share one.
				Fingerprint: strings.Join([]string{AmountMismatch, d.ID, fmt.Sprint(line)}, "|"),
				Summary: fmt.Sprintf("On %s, row %d (%s): %s multiplied by %s is %s, but the line total printed is %s: a difference of %s. A discount, an adjustment, a price quoted per another unit or a typing slip could explain it. Needs review.",
					docLabel(d), line, it.Description, Q(it.Quantity), Q(it.UnitPrice), Q(expected), Q(it.Total), Q(diff)),
				Evidence: []Evidence{
					rowEvidence(d, it, "quantity", it.Quantity),
					rowEvidence(d, it, "unit price", it.UnitPrice),
					rowEvidence(d, it, "line total", it.Total),
				},
			})
		}
	}
	return out
}

func rowEvidence(d Doc, it Item, field string, v *big.Rat) Evidence {
	return Evidence{DocumentID: d.ID, Filename: d.Filename, LineItemID: it.ID, Page: max(it.Page, 1), Excerpt: it.Excerpt, Field: field, Value: Q(v)}
}

// docLabel names a document the way a person would: its kind and its own number, or its file.
func docLabel(d Doc) string {
	kind := map[string]string{PurchaseOrder: "the purchase order", DeliveryNote: "the delivery note", ReceivingReport: "the receiving report", Invoice: "the invoice"}[d.Type]
	switch {
	case kind != "" && d.Reference != "":
		return kind + " " + d.Reference
	case d.Filename != "":
		return d.Filename
	}
	return "a document"
}

// ---- missing documents ----

// missingDocuments reports a kind of document the purchase has none of. A document that is
// there but not yet confirmed is waiting, not missing.
func missingDocuments(key string, docs []Doc, has, waiting map[string]bool) []Finding {
	fp := func(kind string) string { return strings.Join([]string{MissingDocument, key, kind}, "|") }
	var out []Finding
	var anInvoice *Doc
	for i := range docs {
		if docs[i].Type == Invoice {
			anInvoice = &docs[i]
			break
		}
	}
	evOf := func(d *Doc) []Evidence {
		if d == nil {
			return nil
		}
		return []Evidence{{DocumentID: d.ID, Filename: d.Filename, Page: 1, Excerpt: "Invoice " + d.Reference, Field: "reference", Value: d.Reference}}
	}
	if has[Invoice] && !has[ReceivingReport] && !waiting[ReceivingReport] {
		out = append(out, Finding{Kind: MissingDocument, Priority: "medium", Fingerprint: fp(ReceivingReport), Evidence: evOf(anInvoice),
			Summary: "There is an invoice but no receiving report recording that the goods arrived. Needs review."})
	}
	if has[Invoice] && !has[PurchaseOrder] && !waiting[PurchaseOrder] {
		out = append(out, Finding{Kind: MissingDocument, Priority: "medium", Fingerprint: fp(PurchaseOrder), Evidence: evOf(anInvoice),
			Summary: "There is an invoice but no purchase order for it. Needs review."})
	}
	if !has[Invoice] && !waiting[Invoice] && (has[ReceivingReport] || has[DeliveryNote]) {
		out = append(out, Finding{Kind: MissingDocument, Priority: "low", Fingerprint: fp(Invoice),
			Summary: "The goods have been delivered but no invoice has arrived for them yet."})
	}
	return out
}
