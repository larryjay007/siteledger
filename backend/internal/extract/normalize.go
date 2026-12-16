package extract

import (
	"errors"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// squash prepares text for comparing a quote with a page: lower case, every run of
// whitespace as one space, and the typographic dashes and quotes that PDFs and models swap
// around made plain. Both sides go through it, so only real wording differences remain.
func squash(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '‘', '’':
			return '\''
		case '“', '”':
			return '"'
		case '–', '—', '−':
			return '-'
		case ' ':
			return ' '
		}
		return unicode.ToLower(r)
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var (
	// An amount or quantity: optional currency marker, then digits with optional thousands
	// groups of exactly three ("1,250,000.50") and an optional decimal part.
	decimalPattern = regexp.MustCompile(`^(?:NGN|₦|N)?\s*(\d{1,3}(?:,\d{3})+|\d+)(\.\d+)?$`)
)

// errNotANumber is returned for text that is not clearly one non-negative decimal number.
var errNotANumber = errors.New("not a number")

// parseDecimal reads a printed amount or quantity as an exact fraction. It accepts "92",
// "9,500.00", "NGN 2,800,000.50" and "₦950,000". It refuses anything ambiguous, such as "1,5"
// (is that one and a half, or fifteen?), negatives, or text around the number. A refusal
// becomes an empty value for a person to fill in, never a guess.
//
// big.Rat is an exact fraction, so 0.1 stays exactly one tenth: floating point numbers are
// never used for quantities or money.
func parseDecimal(s string) (*big.Rat, error) {
	m := decimalPattern.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return nil, errNotANumber
	}
	whole := strings.ReplaceAll(m[1], ",", "")
	r, ok := new(big.Rat).SetString(whole + m[2])
	if !ok {
		return nil, errNotANumber
	}
	return r, nil
}

// decimalString writes r with exactly four decimals ("92.0000"), the precision of the
// database's NUMERIC(18,4) columns. It returns false when r has more than four decimals,
// because rounding it would change what the document says.
func decimalString(r *big.Rat) (string, bool) {
	scaled := new(big.Rat).Mul(r, big.NewRat(10000, 1))
	if !scaled.IsInt() {
		return "", false
	}
	return r.FloatString(4), true
}

var dateLayouts = []string{
	"2 Jan 2006", "2 January 2006", "Jan 2, 2006", "January 2, 2006",
	"2006-01-02",
	// Day first: this is how dates are written in Nigeria, and the documents are Nigerian.
	"2/1/2006", "2-1-2006", "2.1.2006",
	// A two-digit year, as a handwritten receiving book usually has it, is read as 20xx
	// (Go reads 00-68 as 2000-2068).
	"2/1/06", "2-1-06", "2.1.06",
}

// parseDate reads a printed date as year-month-day text ("2026-12-07"). Numeric dates are
// read day first. It returns false for anything it cannot read, so the original wording is
// kept and a person confirms the date.
func parseDate(s string) (string, bool) {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("2006-01-02"), true
		}
	}
	return "", false
}

// NormalizeNumber checks a quantity or amount typed or read as text and returns it as an
// exact decimal with four places ("9500.0000"). It is what a person's edit goes through, so
// a typed value is held to the same rules as one read from a document.
func NormalizeNumber(raw string) (string, error) {
	r, err := parseDecimal(raw)
	if err != nil {
		return "", errNotANumber
	}
	s, ok := decimalString(r)
	if !ok {
		return "", errors.New("too many decimal places")
	}
	return s, nil
}

// NormalizeField returns the computable form of a header value: an ISO date for date fields,
// an exact decimal for the total, and "" for text fields. ok is false when the value is a
// kind that must be understood (a date or an amount) but is not.
func NormalizeField(name, value string) (normalized string, ok bool) {
	switch name {
	case "document_date", "scheduled_delivery_date":
		iso, ok := parseDate(value)
		return iso, ok
	case "total_amount":
		s, err := NormalizeNumber(value)
		return s, err == nil
	}
	return "", true
}

// IsFieldName reports whether name is one of the header fields that can be stored.
func IsFieldName(name string) bool { return isFieldName(name) }

// IsDocType reports whether t is a document type that can be stored.
func IsDocType(t string) bool { return docTypes[t] }
