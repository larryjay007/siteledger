// Package extract turns the text of a document into checked, structured values.
//
// The model reads and proposes. This package decides what is accepted. Nothing the model
// says is stored unless it can be found in the document:
//   - every value must come with a quote, and the quote must appear on the page it names;
//   - the value must appear inside its quote;
//   - numbers and dates are parsed here, by the program, into exact values.
//
// Whatever fails a check is dropped and reported as a warning in plain words, so a person
// sees "we could not confirm this" instead of a wrong value.
package extract

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"
	"unicode/utf8"

	"siteledger/internal/llm"
)

// Field is one accepted header value.
type Field struct {
	Name string
	// Value is the text exactly as the model quoted it from the document.
	Value string
	// Normalized is the value in a computable form: "2026-12-07" for dates, "9500.0000" for
	// the total amount. Empty when the value is plain text or could not be parsed.
	Normalized string
	Page       int
	Quote      string
}

// Item is one accepted row of the materials table.
type Item struct {
	Description   string
	Specification string
	Unit          string
	// POReference is the purchase order number this row itself prints, or empty.
	POReference string
	// Quantity, UnitPrice and Total are exact decimals ("92.0000"), or empty when the
	// document does not show them or they could not be read.
	Quantity     string
	UnitPrice    string
	Total        string
	RawQuantity  string
	RawUnitPrice string
	RawTotal     string
	Page         int
	Quote        string
}

// Result is everything accepted from one document.
type Result struct {
	DocType string
	// DocTypeQuote is the words on the page that show the type, when they could be confirmed.
	DocTypeQuote string
	DocTypePage  int
	Fields       []Field
	Items        []Item
	// Warnings say, in plain words, what was dropped or looks wrong. They are shown to the
	// person reviewing the document.
	Warnings []string
	// Raw is the model's answer as received, kept so a result can always be explained.
	Raw   string
	Model string
}

// modelAnswer is the JSON the model returns.
type modelAnswer struct {
	DocType         string `json:"doc_type"`
	DocTypeEvidence struct {
		Page  int    `json:"page"`
		Quote string `json:"quote"`
	} `json:"doc_type_evidence"`
	Fields []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
		Page  int    `json:"page"`
		Quote string `json:"quote"`
	} `json:"fields"`
	LineItems []struct {
		Description   string `json:"description"`
		Specification string `json:"specification"`
		Quantity      string `json:"quantity"`
		Unit          string `json:"unit"`
		UnitPrice     string `json:"unit_price"`
		Total         string `json:"total"`
		POReference   string `json:"po_reference"`
		Page          int    `json:"page"`
		Quote         string `json:"quote"`
	} `json:"line_items"`
}

// PromptVersion names the current rules and schema. It is stored with every run, so a result
// can be traced to the instructions that produced it. Change it whenever either changes.
const PromptVersion = "v4"

// ErrInvalidAnswer means the model's answer was not the JSON that was asked for.
var ErrInvalidAnswer = errors.New("the model's answer was not in the expected form")

// Run asks the model to read the pages and validates what it says. pages[0] is page 1.
func Run(ctx context.Context, gen llm.Generator, pages []string) (Result, error) {
	resp, err := gen.GenerateJSON(ctx, llm.Request{
		System: systemPrompt,
		Prompt: buildPrompt(pages),
		Schema: responseSchema(),
	})
	if err != nil {
		return Result{}, err
	}
	var answer modelAnswer
	dec := json.NewDecoder(strings.NewReader(resp.Text))
	if err := dec.Decode(&answer); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidAnswer, err)
	}

	res := Result{Raw: resp.Text, Model: resp.Model}
	v := validator{squashed: make([]string, len(pages)), res: &res}
	for i, p := range pages {
		v.squashed[i] = squash(p)
	}
	v.checkType(answer)
	v.checkFields(answer)
	v.checkItems(answer)
	return res, nil
}

// buildPrompt shows the model the pages with clear markers. The markers tell it which page
// number to report for each value.
func buildPrompt(pages []string) string {
	var b strings.Builder
	b.WriteString("Read this document and return the JSON.\n")
	for i, text := range pages {
		fmt.Fprintf(&b, "\n===== PAGE %d =====\n%s\n", i+1, text)
	}
	b.WriteString("\n===== END OF DOCUMENT =====\n")
	return b.String()
}

type validator struct {
	squashed []string
	res      *Result
}

func (v *validator) warn(format string, args ...any) {
	v.res.Warnings = append(v.res.Warnings, fmt.Sprintf(format, args...))
}

// quoteOnPage reports whether quote appears on the page, ignoring case and spacing.
func (v *validator) quoteOnPage(quote string, page int) bool {
	q := squash(quote)
	if q == "" || page < 1 || page > len(v.squashed) {
		return false
	}
	return strings.Contains(v.squashed[page-1], q)
}

// valueInQuote reports whether the value appears inside its quote as a whole word or number,
// so a value cannot be attached to an unrelated real quote, and "92" is not found inside
// "192" or "92.5".
func valueInQuote(value, quote string) bool {
	val, q := squash(value), squash(quote)
	if val == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(q[from:], val)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(val)
		if boundaryBefore(q, start) && boundaryAfter(q, end) {
			return true
		}
		from = start + 1
	}
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func boundaryBefore(s string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return !isWordRune(r)
}

func boundaryAfter(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	r, size := utf8.DecodeRuneInString(s[i:])
	if isWordRune(r) {
		return false
	}
	// "92" must not match inside "92.5" or "92,000": a separator followed by a digit means
	// the number continues.
	if r == '.' || r == ',' {
		if next, _ := utf8.DecodeRuneInString(s[i+size:]); unicode.IsDigit(next) {
			return false
		}
	}
	return true
}

func (v *validator) checkType(a modelAnswer) {
	v.res.DocType = "unknown"
	if !docTypes[a.DocType] {
		v.warn("The document type could not be determined.")
		return
	}
	if a.DocType == "unknown" {
		v.warn("The document type is not clear from its text. Please choose it.")
		return
	}
	if !v.quoteOnPage(a.DocTypeEvidence.Quote, a.DocTypeEvidence.Page) {
		v.warn("The document type could not be confirmed from the text. Please choose it.")
		return
	}
	v.res.DocType = a.DocType
	v.res.DocTypeQuote = a.DocTypeEvidence.Quote
	v.res.DocTypePage = a.DocTypeEvidence.Page
}

func (v *validator) checkFields(a modelAnswer) {
	seen := map[string]bool{}
	for _, f := range a.Fields {
		label := strings.ReplaceAll(f.Name, "_", " ")
		switch {
		case !isFieldName(f.Name):
			// Not a field we asked for; ignore it quietly.
			continue
		case strings.TrimSpace(f.Value) == "":
			continue
		case seen[f.Name]:
			v.warn("The document shows more than one %s. Only the first was kept.", label)
			continue
		case !v.quoteOnPage(f.Quote, f.Page):
			v.warn("The %s %q could not be found on page %d, so it was not used.", label, f.Value, f.Page)
			continue
		case !valueInQuote(f.Value, f.Quote):
			v.warn("The %s %q is not in the text it was taken from, so it was not used.", label, f.Value)
			continue
		}
		seen[f.Name] = true

		field := Field{Name: f.Name, Value: strings.TrimSpace(f.Value), Page: f.Page, Quote: f.Quote}
		switch f.Name {
		case "document_date", "scheduled_delivery_date":
			if iso, ok := parseDate(f.Value); ok {
				field.Normalized = iso
			} else {
				v.warn("The %s %q could not be read as a date. Please check it.", label, field.Value)
			}
		case "total_amount":
			if r, err := parseDecimal(f.Value); err == nil {
				if s, ok := decimalString(r); ok {
					field.Normalized = s
				}
			}
			if field.Normalized == "" {
				v.warn("The total amount %q could not be read as an amount. Please check it.", field.Value)
			}
		}
		v.res.Fields = append(v.res.Fields, field)
	}
}

func (v *validator) checkItems(a modelAnswer) {
	for n, li := range a.LineItems {
		row := n + 1
		if strings.TrimSpace(li.Description) == "" {
			continue
		}
		if !v.quoteOnPage(li.Quote, li.Page) {
			v.warn("Row %d (%s) could not be found on page %d, so it was not used.", row, li.Description, li.Page)
			continue
		}
		if !valueInQuote(li.Description, li.Quote) {
			v.warn("Row %d (%s) is not in the text it was taken from, so it was not used.", row, li.Description)
			continue
		}
		item := Item{
			Description:   strings.TrimSpace(li.Description),
			Specification: strings.TrimSpace(li.Specification),
			Unit:          strings.TrimSpace(li.Unit),
			POReference:   strings.TrimSpace(li.POReference),
			Page:          li.Page,
			Quote:         li.Quote,
		}
		// A unit or specification that is not in the row is dropped, not kept: it would be
		// an invented detail attached to a real row.
		if item.Unit != "" && !valueInQuote(item.Unit, li.Quote) {
			v.warn("Row %d: the unit %q is not in the row, so it was left empty.", row, item.Unit)
			item.Unit = ""
		}
		if item.Specification != "" && !valueInQuote(item.Specification, li.Quote) {
			v.warn("Row %d: the specification %q is not in the row, so it was left empty.", row, item.Specification)
			item.Specification = ""
		}

		if item.POReference != "" && !valueInQuote(item.POReference, li.Quote) {
			v.warn("Row %d: the purchase order %q is not in the row, so it was left empty.", row, item.POReference)
			item.POReference = ""
		}

		var qty, price, total *big.Rat
		qty, item.Quantity, item.RawQuantity = v.number(row, "quantity", li.Quantity, li.Quote)
		price, item.UnitPrice, item.RawUnitPrice = v.number(row, "unit price", li.UnitPrice, li.Quote)
		total, item.Total, item.RawTotal = v.number(row, "amount", li.Total, li.Quote)

		// The program does the arithmetic. If a row's own numbers disagree, say so: it may be
		// a typing slip on the document, or a misread, and a person should look.
		if qty != nil && price != nil && total != nil {
			if new(big.Rat).Mul(qty, price).Cmp(total) != 0 {
				v.warn("Row %d (%s): the amount printed does not equal quantity times price. Please check the row.", row, item.Description)
			}
		}
		v.res.Items = append(v.res.Items, item)
	}
	if len(v.res.Items) == 0 && len(a.LineItems) == 0 {
		v.warn("No material rows were found in this document.")
	}
}

// number validates one numeric cell of a row: it must be in the row's quote and must parse as
// an exact decimal. The raw text is returned even when parsing fails, so it can be shown.
func (v *validator) number(row int, what, raw, quote string) (*big.Rat, string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", ""
	}
	if !valueInQuote(raw, quote) {
		v.warn("Row %d: the %s %q is not in the row, so it was left empty.", row, what, raw)
		return nil, "", ""
	}
	r, err := parseDecimal(raw)
	if err != nil {
		v.warn("Row %d: the %s %q could not be read as a number. Please enter it.", row, what, raw)
		return nil, "", raw
	}
	s, ok := decimalString(r)
	if !ok {
		v.warn("Row %d: the %s %q has more decimal places than are supported. Please check it.", row, what, raw)
		return nil, "", raw
	}
	return r, s, raw
}
