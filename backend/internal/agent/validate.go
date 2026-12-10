package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits on a report.
const (
	maxClaims        = 12
	maxClaimChars    = 420
	maxSummaryChars  = 500
	maxFactsPerClaim = 8
)

var placeholder = regexp.MustCompile(`\{F(\d+)\}`)

// A quotation is words between straight or curly double quotes.
var quoted = regexp.MustCompile(`"([^"]*)"|\x{201C}([^\x{201D}]*)\x{201D}`)

// Wording that states or implies a cause. A record can establish what a document says; why it says it
// is a question for a person, so an established statement may not claim one.
var causal = regexp.MustCompile(`(?i)\b(because|caused?|causing|due to|owing to|as a result|result(?:ed|s)? (?:in|from)|therefore|thus|hence|explained by|explains?|reason for|led to|leads? to|attributable)\b`)

// Wording that accuses. SiteLedger says "needs review", never anything about a person's honesty. Matching
// is on the stem, so a sentence that denies the accusation is refused too: the safe place for that
// judgement is a person.
var accusation = regexp.MustCompile(`(?i)\b(theft|thie(?:f|ves)|stole|stolen|steal\w*|fraud\w*|dishonest\w*|misconduct|cheat\w*|embezzl\w*|brib\w*|scam\w*|corrupt\w*|kickback\w*|forg(?:ed|ery|ing)|falsif\w*|deceiv\w*|deceit\w*|criminal\w*|illegal\w*|lied|lying|liars?|pilfer\w*|misappropriat\w*|collu\w*|conspir\w*)\b`)

// Spelled-out numbers. A figure must come from a fact, so "eight lengths" is as unwelcome as "8 lengths".
// "one" is left out because it is also an ordinary word ("no one", "one of the pages").
var spelled = regexp.MustCompile(`(?i)\b(two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|hundred|thousand|million|dozen|half)\b`)

// checkText applies the rules every piece of the report's wording must pass, and returns the text with
// each {F#} replaced by that fact's own value. ok is false, with a reason, when the text must be refused.
func checkText(text string, l *Ledger, allowQuotes bool) (out string, used []string, reason string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil, "it was empty"
	}
	if accusation.MatchString(text) {
		return "", nil, "it used accusatory wording; SiteLedger only says what the records show and what needs review"
	}

	// Placeholders first: each must be a fact the agent was shown, and one that carries a value.
	var bad string
	var sb strings.Builder
	last := 0
	for _, loc := range placeholder.FindAllStringSubmatchIndex(text, -1) {
		sb.WriteString(text[last:loc[0]])
		last = loc[1]
		id := "F" + text[loc[2]:loc[3]]
		f, ok := l.Get(id)
		switch {
		case !ok:
			bad = fmt.Sprintf("it refers to %s, which no tool returned", id)
			sb.WriteString(text[loc[0]:loc[1]])
			continue
		case f.Value == "":
			bad = fmt.Sprintf("it puts %s in the text, but that fact has no figure to quote", id)
			sb.WriteString(text[loc[0]:loc[1]])
			continue
		}
		used = append(used, id)
		sb.WriteString(display(f))
		if f.Unit != "" {
			sb.WriteString(" " + f.Unit)
			// The program writes the unit after the value, so a model that also writes it ("{F5} lengths")
			// must not make it appear twice.
			last += repeatedUnit(text[last:], f.Unit)
		}
	}
	sb.WriteString(text[last:])
	out = sb.String()
	if bad != "" {
		return "", nil, bad
	}

	// What remains after taking the placeholders out is the model's own wording. Any figure in it did not
	// come through a fact.
	own := placeholder.ReplaceAllString(text, " ")
	if !allowQuotes && quoted.MatchString(own) {
		return "", nil, "it contains a quotation, but this part may not quote documents"
	}
	if m := spelled.FindString(own); m != "" {
		return "", nil, fmt.Sprintf("it states a number in words (%q); write the figure as a {F#} reference to the fact that holds it", m)
	}
	for _, t := range tokens(own) {
		if isPlainNumber(t) {
			return "", nil, fmt.Sprintf("it states the figure %s directly; a figure must be written as a {F#} reference to the fact that holds it", t)
		}
		if !l.InCorpus(t) {
			return "", nil, fmt.Sprintf("it names %s, which does not appear in anything the tools returned", t)
		}
	}
	return out, used, ""
}

// validateClaim checks one claim. On success it returns the claim as a person will read it.
func (e *env) validateClaim(ctx context.Context, c RawClaim) (Claim, string) {
	if !claimKinds[c.Classification] {
		return Claim{}, fmt.Sprintf("%q is not one of the four classifications", c.Classification)
	}
	if utf8.RuneCountInString(c.Text) > maxClaimChars {
		return Claim{}, "it was too long"
	}
	if len(c.FactIDs) > maxFactsPerClaim {
		return Claim{}, "it cited too many facts"
	}
	text, used, reason := checkText(c.Text, e.ledger, true)
	if reason != "" {
		return Claim{}, reason
	}

	// The facts the claim rests on: those it lists and those it wrote into the text.
	var ids []string
	seen := map[string]bool{}
	for _, id := range append(append([]string{}, c.FactIDs...), used...) {
		id = cleanFactID(id)
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	var facts []Fact
	for _, id := range ids {
		f, ok := e.ledger.Get(id)
		if !ok {
			return Claim{}, fmt.Sprintf("it cites %s, which no tool returned", id)
		}
		facts = append(facts, f)
	}

	if c.Classification == ClaimGap {
		shown := false
		for _, f := range facts {
			shown = shown || f.Absent
		}
		if !shown {
			return Claim{}, "a statement about evidence the records do not contain must cite a fact that shows the absence (a search with no match, or a total no document gives)"
		}
	}
	if c.Classification == ClaimEstablished {
		if len(facts) == 0 {
			return Claim{}, "an established statement must cite the facts it rests on"
		}
		for _, f := range facts {
			if f.Origin == OriginEarlierAI {
				return Claim{}, fmt.Sprintf("it rests on %s, an earlier AI report, which is not evidence", f.ID)
			}
			if f.Unverified {
				return Claim{}, fmt.Sprintf("it rests on %s, whose quotation could not be found on the page it names", f.ID)
			}
		}
		if m := causal.FindString(c.Text); m != "" {
			return Claim{}, fmt.Sprintf("it states a cause (%q); the records can show what a document says, not why", m)
		}
	}

	// A quotation must be on a page of a document the claim itself points to.
	for _, m := range quoted.FindAllStringSubmatch(placeholder.ReplaceAllString(c.Text, " "), -1) {
		q := m[1] + m[2]
		if strings.TrimSpace(q) == "" {
			continue
		}
		if !e.quoteInCited(ctx, q, facts) {
			return Claim{}, fmt.Sprintf("the quotation %q is not on a page of any document it cites", q)
		}
	}

	src := []ClaimSource{} // never null in the JSON the page reads
	for _, f := range facts {
		src = append(src, ClaimSource{FactID: f.ID, Origin: f.Origin, DocumentID: f.DocumentID, Filename: f.Filename, DocType: f.DocType,
			Page: f.Page, Quote: f.Quote, Text: f.Text})
	}
	return Claim{Classification: c.Classification, Text: text, Sources: src}, ""
}

// quoteInCited reports whether the quotation is on a page that one of the cited facts names. A fact that
// names no page (a program fact) is not a page to quote from; quoteOnPage says no to it.
func (e *env) quoteInCited(ctx context.Context, q string, facts []Fact) bool {
	for _, f := range facts {
		if e.quoteOnPage(ctx, f.DocumentID, f.Page, q) {
			return true
		}
	}
	return false
}

// BuildReport turns the model's answer into the report a person reads. A statement that fails a check is
// removed and recorded; nothing the model wrote reaches the page unchecked.
func (e *env) BuildReport(ctx context.Context, raw RawReport, steps []Step) *Report {
	r := &Report{Claims: []Claim{}, Removed: []Removal{}, Examined: []string{}}

	summary, _, reason := checkText(raw.Summary, e.ledger, false)
	switch {
	case reason != "":
		r.Removed = append(r.Removed, Removal{Classification: "summary", Text: raw.Summary, Reason: reason})
		r.Summary = "The agent's own summary did not pass the checks and was removed. Read the statements below, which each passed on their own."
	case utf8.RuneCountInString(summary) > maxSummaryChars:
		r.Removed = append(r.Removed, Removal{Classification: "summary", Text: raw.Summary, Reason: "it was too long"})
		r.Summary = "The agent's own summary did not pass the checks and was removed. Read the statements below, which each passed on their own."
	case causal.MatchString(raw.Summary):
		r.Removed = append(r.Removed, Removal{Classification: "summary", Text: raw.Summary, Reason: "it stated a cause; the records cannot show why"})
		r.Summary = "The agent's own summary did not pass the checks and was removed. Read the statements below, which each passed on their own."
	default:
		r.Summary = summary
	}

	for i, c := range raw.Claims {
		if i >= maxClaims {
			r.Removed = append(r.Removed, Removal{Classification: c.Classification, Text: c.Text, Reason: "the report had more statements than are shown"})
			continue
		}
		claim, why := e.validateClaim(ctx, c)
		if why != "" {
			r.Removed = append(r.Removed, Removal{Classification: c.Classification, Text: c.Text, Reason: why})
			continue
		}
		r.Claims = append(r.Claims, claim)
	}

	// The money at stake is the program's figure, quoted. The agent does not choose or compute it.
	for _, f := range e.ledger.All() {
		if f.Kind == "amount_at_stake" {
			r.Exposure = &Exposure{FactID: f.ID, Amount: f.Value, Text: f.Text, DocumentID: f.DocumentID, Filename: f.Filename, Page: f.Page}
			break
		}
	}

	for _, s := range steps {
		if s.Kind == "tool" && s.Error == "" && s.Summary != "" {
			r.Examined = append(r.Examined, s.Summary)
		}
	}
	return r
}

// repeatedUnit returns how many bytes at the start of rest are a space and the unit again, as a whole word
// ("{F5} lengths": after the program has written "8 lengths", the model's " lengths" is dropped). 0 if not.
func repeatedUnit(rest, unit string) int {
	trimmed := strings.TrimLeft(rest, " ")
	if len(trimmed) < len(unit) || !strings.EqualFold(trimmed[:len(unit)], unit) {
		return 0
	}
	if after := trimmed[len(unit):]; after != "" {
		if r, _ := utf8.DecodeRuneInString(after); unicode.IsLetter(r) || unicode.IsDigit(r) {
			return 0
		}
	}
	return len(rest) - len(trimmed) + len(unit)
}

var groupable = regexp.MustCompile(`^(-?)(\d{4,})(\.\d+)?$`)

// display is a fact's value as the page writes it: a quantity or an amount gets thousands separators, so the
// report reads "76,000" as the rest of the page does. Only figures are changed, never a reference such as an
// order number made of digits, and the stored value stays exact.
func display(f Fact) string {
	switch f.Kind {
	case "figure", "difference", "total", "outstanding", "amount_at_stake", "row_quantity", "row_unit_price", "row_total":
	default:
		return f.Value
	}
	m := groupable.FindStringSubmatch(f.Value)
	if m == nil {
		return f.Value
	}
	digits := m[2]
	var out []byte
	for i := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, digits[i])
	}
	return m[1] + string(out) + m[3]
}

var idWithSuffix = regexp.MustCompile(`^(F\d+)\.\S*$`)

// cleanFactID cleans an id the model wrote. A model sometimes appends a citation suffix ("F3.citation.0"); the
// fact it means is plainly F3. The cleaned id must still be a fact a tool returned, so nothing is invented.
func cleanFactID(id string) string {
	id = strings.TrimSpace(id)
	if m := idWithSuffix.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return id
}
