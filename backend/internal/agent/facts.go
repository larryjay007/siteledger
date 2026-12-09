package agent

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode"
)

// Where a fact came from. Only the first three may support an established fact in a report.
const (
	// OriginDocument: read from a page of a document, with a quote that was checked against the page text.
	OriginDocument = "document"
	// OriginProgram: worked out by SiteLedger's own code (the reconciliation, or a search it ran).
	OriginProgram = "program"
	// OriginPerson: something a person typed, corrected, decided or noted.
	OriginPerson = "person"
	// OriginEarlierAI: the words of an earlier investigation. Never evidence.
	OriginEarlierAI = "earlier_ai"
)

// Fact is one thing a tool told the model, labelled so that a report can point at it. The model never
// writes a fact's value into a report: it writes {F7}, and Go puts the fact's own Value there.
type Fact struct {
	ID     string `json:"id"`
	Origin string `json:"origin"`
	Kind   string `json:"kind"`
	// Text says what the fact is, in plain words.
	Text string `json:"text"`
	// Value is the exact figure or date the fact carries, or empty when it carries none.
	Value string `json:"value,omitempty"`
	Unit  string `json:"unit,omitempty"`

	DocumentID string `json:"documentId,omitempty"`
	Filename   string `json:"filename,omitempty"`
	DocType    string `json:"docType,omitempty"`
	Page       int    `json:"page,omitempty"`
	// Quote is words copied from that page. It is only kept when it was found in the stored page text.
	Quote string `json:"quote,omitempty"`
	// Unverified is true when the fact claims a place on a page but its quote could not be found there.
	// It is still shown to the model, but it can never support an established fact.
	Unverified bool `json:"unverified,omitempty"`
	// Absent is true when the fact itself shows that something is not there: a search with no match, or a
	// total no confirmed document gives. Only such a fact can support an "evidence the records do not
	// contain" statement.
	Absent bool `json:"absent,omitempty"`
}

// Ledger is every fact the agent has been shown in one investigation, and the page text it has seen.
type Ledger struct {
	facts []Fact
	byID  map[string]int
	// corpus is every identifier and number that appears in anything a tool returned, so that a reference
	// number in a report can be checked against what the tools actually said.
	corpus map[string]bool
}

// NewLedger makes an empty ledger.
func NewLedger() *Ledger {
	return &Ledger{byID: map[string]int{}, corpus: map[string]bool{}}
}

// Add gives the fact its id, stores it and returns it.
func (l *Ledger) Add(f Fact) Fact {
	f.ID = fmt.Sprintf("F%d", len(l.facts)+1)
	l.byID[f.ID] = len(l.facts)
	l.facts = append(l.facts, f)
	l.observe(f.Text)
	l.observe(f.Value)
	l.observe(f.Quote)
	l.observe(f.Filename)
	return f
}

// observe adds the identifier-like tokens of some text to the corpus.
func (l *Ledger) observe(s string) {
	for _, t := range tokens(s) {
		l.corpus[t] = true
	}
}

// Get returns a fact by its id.
func (l *Ledger) Get(id string) (Fact, bool) {
	i, ok := l.byID[id]
	if !ok {
		return Fact{}, false
	}
	return l.facts[i], true
}

// All returns every fact, in the order they were shown.
func (l *Ledger) All() []Fact { return append([]Fact(nil), l.facts...) }

// InCorpus reports whether a token appeared in something a tool returned.
func (l *Ledger) InCorpus(token string) bool { return l.corpus[strings.ToLower(token)] }

// ---- text helpers ----

// squash lowercases text and collapses every run of white space to one space, so a quotation can be
// compared with a page whose layout spacing differs.
func squash(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// contains reports whether quote appears in text once capitals and spacing are ignored.
func contains(text, quote string) bool {
	q := squash(quote)
	return q != "" && strings.Contains(squash(text), q)
}

// trimEdge removes punctuation around a token, but not a decimal point or sign inside it.
func trimEdge(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// tokens splits text into lower-case words and numbers, keeping references such as "PO/LKP2/0143" and
// "DN-88290" whole, and returns only those that contain a digit.
func tokens(s string) []string {
	var out []string
	for _, w := range strings.Fields(s) {
		t := strings.ToLower(trimEdge(w))
		if t == "" || !strings.ContainsAny(t, "0123456789") {
			continue
		}
		out = append(out, t)
		// "12mm," and "(12m)" are handled by trimEdge; "92." is "92". Also keep the pieces of
		// "9,500.00" or "1,062,000.00" without separators, so a figure matches however it is grouped.
		if strings.ContainsAny(t, ",") {
			out = append(out, strings.ReplaceAll(t, ",", ""))
		}
	}
	return out
}

// exactDecimal writes an exact decimal text without trailing zeros ("92.0000" becomes "92", "9500.50"
// stays "9500.5"). Text that is not a plain decimal is returned unchanged.
func exactDecimal(s string) string {
	t := strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if t == "" {
		return s
	}
	r, ok := new(big.Rat).SetString(t)
	if !ok {
		return s
	}
	if r.IsInt() {
		return r.Num().String()
	}
	return strings.TrimRight(strings.TrimRight(r.FloatString(8), "0"), ".")
}

var plainNumber = regexp.MustCompile(`^[0-9][0-9,]*(\.[0-9]+)?%?$`)

// isPlainNumber reports whether a token is just a number (a quantity, a price, a year), as opposed to an
// identifier like "DN-88290" or "12mm".
func isPlainNumber(token string) bool { return plainNumber.MatchString(token) }

var docTypeWords = map[string]string{
	"purchase_order":   "purchase order",
	"delivery_note":    "delivery note",
	"receiving_report": "receiving report",
	"invoice":          "invoice",
}

// docTypeWord names a document type in plain words.
func docTypeWord(t string) string {
	if w, ok := docTypeWords[t]; ok {
		return w
	}
	return "document"
}
