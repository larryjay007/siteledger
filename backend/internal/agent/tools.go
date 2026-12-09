package agent

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The tools. Each one is read-only, reads through the Source (so it can only see its own project), and
// answers with labelled facts rather than free text.
const (
	ToolGetFinding      = "get_finding"
	ToolGetPurchase     = "get_purchase"
	ToolGetDocument     = "get_document"
	ToolReadPage        = "read_page"
	ToolSearchDocuments = "search_documents"
	ToolGetHistory      = "get_history"
)

// ToolNames lists every tool the model may ask for.
var ToolNames = []string{ToolGetFinding, ToolGetPurchase, ToolGetDocument, ToolReadPage, ToolSearchDocuments, ToolGetHistory}

// Limits on what one tool answer may hold, so a long document cannot flood the model's input.
const (
	maxResultChars = 6000
	maxPageChars   = 3500
	maxSearchHits  = 8
	maxQuoteChars  = 220
	minQueryChars  = 2
	maxQueryChars  = 60
)

// ToolArgs are the arguments a tool call may carry. Which ones a tool reads depends on the tool.
type ToolArgs struct {
	DocumentID string `json:"document_id,omitempty"`
	Page       int    `json:"page,omitempty"`
	Query      string `json:"query,omitempty"`
}

// ToolResult is what running a tool produced.
type ToolResult struct {
	Tool string
	Args ToolArgs
	// Summary is one plain sentence for the timeline, written by Go from what actually happened.
	Summary string
	// Text is what the model is shown: its facts, labelled, and for a page its text.
	Text string
	// FactIDs are the facts this call added to the ledger.
	FactIDs []string
	// Err is set when the call could not be made (unknown tool, bad arguments, not in this project).
	// The model is told, and carries on.
	Err string
}

// env is what the tools work with during one investigation.
type env struct {
	src    Source
	ledger *Ledger
	pages  map[string]PageText
}

func newEnv(src Source, ledger *Ledger) *env {
	return &env{src: src, ledger: ledger, pages: map[string]PageText{}}
}

// page reads one page through the Source, once.
func (e *env) page(ctx context.Context, documentID string, page int) (PageText, error) {
	key := fmt.Sprintf("%s#%d", documentID, page)
	if p, ok := e.pages[key]; ok {
		return p, nil
	}
	p, err := e.src.Page(ctx, documentID, page)
	if err != nil {
		return PageText{}, err
	}
	e.pages[key] = p
	return p, nil
}

// quoteOnPage reports whether a quote is on that page of that document of the project.
func (e *env) quoteOnPage(ctx context.Context, documentID string, page int, quote string) bool {
	if documentID == "" || page < 1 || strings.TrimSpace(quote) == "" {
		return false
	}
	p, err := e.page(ctx, documentID, page)
	return err == nil && contains(p.Text, quote)
}

// docFact builds a fact that claims a place on a page. When its quote cannot be found there it is marked
// Unverified and carries no quote: it is shown to the model but can never support an established fact.
func (e *env) docFact(ctx context.Context, f Fact) Fact {
	f.Origin = OriginDocument
	if e.quoteOnPage(ctx, f.DocumentID, f.Page, f.Quote) {
		f.Quote = shorten(strings.Join(strings.Fields(f.Quote), " "), maxQuoteChars)
		return f
	}
	f.Quote = ""
	f.Unverified = true
	return f
}

// Run executes one tool call. It never returns an error: a call that cannot be made is a result with Err
// set, so the model can read why and try something else.
func (e *env) Run(ctx context.Context, name string, args ToolArgs) ToolResult {
	res := ToolResult{Tool: name, Args: args}
	var facts []Fact
	var extra string // text shown after the facts (a page's own text)
	var err error
	switch name {
	case ToolGetFinding:
		facts, res.Summary, err = e.getFinding(ctx)
	case ToolGetPurchase:
		facts, res.Summary, err = e.getPurchase(ctx)
	case ToolGetDocument:
		facts, res.Summary, err = e.getDocument(ctx, args)
	case ToolReadPage:
		facts, extra, res.Summary, err = e.readPage(ctx, args)
	case ToolSearchDocuments:
		facts, res.Summary, err = e.search(ctx, args)
	case ToolGetHistory:
		facts, res.Summary, err = e.getHistory(ctx)
	default:
		err = fmt.Errorf("there is no tool called %q; the tools are %s", name, strings.Join(ToolNames, ", "))
	}
	if err != nil {
		res.Err = err.Error()
		res.Summary = ""
		return res
	}
	res.Text, res.FactIDs = e.present(facts, extra)
	return res
}

// present adds the facts to the ledger (as many as fit in the size limit) and writes what the model is shown.
func (e *env) present(facts []Fact, extra string) (string, []string) {
	var b strings.Builder
	var ids []string
	shown := 0
	for _, f := range facts {
		line := renderFact(f)
		if b.Len()+len(line) > maxResultChars && shown > 0 {
			break
		}
		f = e.ledger.Add(f)
		line = renderFact(f)
		b.WriteString(line)
		ids = append(ids, f.ID)
		shown++
	}
	if shown < len(facts) {
		fmt.Fprintf(&b, "(%d more facts were left out to keep this answer short; ask a narrower question to see them)\n", len(facts)-shown)
	}
	if extra != "" {
		e.ledger.observe(extra)
		b.WriteString(extra)
	}
	return b.String(), ids
}

func renderFact(f Fact) string {
	var b strings.Builder
	if f.ID != "" {
		b.WriteString(f.ID + " ")
	}
	b.WriteString("[" + f.Origin)
	if f.Filename != "" {
		b.WriteString(", " + f.Filename)
		if f.Page > 0 {
			fmt.Fprintf(&b, " page %d", f.Page)
		}
	}
	b.WriteString("] " + f.Text)
	if f.Value != "" {
		b.WriteString(" | value: " + f.Value)
		if f.Unit != "" {
			b.WriteString(" " + f.Unit)
		}
	}
	if f.Quote != "" {
		fmt.Fprintf(&b, " | quote: %q", f.Quote)
	}
	if f.Unverified {
		b.WriteString(" | (its quote could not be matched to the page, so it cannot be cited as established)")
	}
	b.WriteString("\n")
	return b.String()
}

// shorten cuts text to at most n runes without splitting one.
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}

// ---- get_finding ----

func (e *env) getFinding(ctx context.Context) ([]Fact, string, error) {
	f, err := e.src.Finding(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("the finding could not be read: %w", err)
	}
	facts := []Fact{
		{Origin: OriginProgram, Kind: "finding", Text: f.Summary},
		{Origin: OriginProgram, Kind: "status", Text: fmt.Sprintf("The finding is on purchase %s, priority %s, and its status is %s. Nobody has decided it unless the status says so.", f.PurchaseLabel, f.Priority, strings.ReplaceAll(f.Status, "_", " "))},
	}
	for _, ev := range f.Evidence {
		facts = append(facts, e.docFact(ctx, Fact{
			Kind: "figure", DocumentID: ev.DocumentID, Filename: ev.Filename, DocType: ev.DocType, Page: ev.Page, Quote: ev.Excerpt,
			Text:  fmt.Sprintf("The %s says %s: %s", docTypeWord(ev.DocType), ev.Field, ev.Value),
			Value: exactDecimal(ev.Value), Unit: unitFor(ev.Field, f.Unit),
		}))
	}
	if f.Difference != "" {
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "difference", Value: exactDecimal(f.Difference), Unit: f.Unit,
			Text: "The difference between the two figures, worked out by the program"})
	}
	if a := f.AtStake; a != nil {
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "amount_at_stake", Value: exactDecimal(a.Amount),
			DocumentID: a.DocumentID, Filename: a.Filename, Page: a.Page,
			Text: fmt.Sprintf("What that difference comes to at the invoice's own unit price of %s, worked out by the program, before tax", exactDecimal(a.UnitPrice))})
	}
	return facts, "Retrieved the finding and its figures", nil
}

// unitFor gives a quantity field its unit, and leaves other fields without one.
func unitFor(field, unit string) string {
	if field == "quantity" {
		return unit
	}
	return ""
}

// ---- get_purchase ----

func (e *env) getPurchase(ctx context.Context) ([]Fact, string, error) {
	p, err := e.src.Purchase(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("the purchase could not be read: %w", err)
	}
	complete := "Every document of this purchase is confirmed."
	if !p.Complete {
		complete = "This purchase is not complete: a document is waiting to be confirmed or is held out."
	}
	facts := []Fact{{Origin: OriginProgram, Kind: "purchase", Text: fmt.Sprintf("Purchase %s. %s", p.Label, complete)}}
	for _, d := range p.Documents {
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "document", DocumentID: d.ID, Filename: d.Filename, DocType: d.Type,
			Text: fmt.Sprintf("The purchase includes the %s %s (file %s, document id %s, %s)", docTypeWord(d.Type), d.Reference, d.Filename, d.ID, d.Status)})
	}
	for _, r := range p.Rows {
		for _, t := range []struct {
			label string
			v     *string
		}{{"ordered", r.Ordered}, {"dispatched", r.Dispatched}, {"received", r.Received}, {"invoiced", r.Invoiced}} {
			if t.v == nil {
				facts = append(facts, Fact{Origin: OriginProgram, Kind: "absent_total", Absent: true,
					Text: fmt.Sprintf("No confirmed document shows %s for %s", t.label, r.Material)})
				continue
			}
			facts = append(facts, Fact{Origin: OriginProgram, Kind: "total", Value: exactDecimal(*t.v), Unit: r.Unit,
				Text: fmt.Sprintf("Total %s for %s, added up by the program from the confirmed documents", t.label, r.Material)})
		}
	}
	for _, o := range p.Outstanding {
		text := fmt.Sprintf("Still to be delivered for %s, with no delivery date given", o.Material)
		if o.Scheduled != nil {
			text = fmt.Sprintf("Still to be delivered for %s, promised for %s", o.Material, *o.Scheduled)
		}
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "outstanding", Value: exactDecimal(o.Quantity), Unit: o.Unit, Text: text})
	}
	for _, h := range p.Held {
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "held_out", Text: h})
	}
	for _, q := range p.Questions {
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "question", Text: q})
	}
	return facts, fmt.Sprintf("Examined the purchase and its %d documents", len(p.Documents)), nil
}

// ---- get_document ----

func (e *env) getDocument(ctx context.Context, a ToolArgs) ([]Fact, string, error) {
	if strings.TrimSpace(a.DocumentID) == "" {
		return nil, "", errors.New("get_document needs a document_id (the purchase's documents are listed with their ids by get_purchase)")
	}
	d, err := e.src.Document(ctx, a.DocumentID)
	if errors.Is(err, ErrOutOfScope) {
		return nil, "", errors.New("no document with that id is part of this project")
	}
	if err != nil {
		return nil, "", fmt.Errorf("the document could not be read: %w", err)
	}
	facts := []Fact{{Origin: OriginProgram, Kind: "document", DocumentID: d.ID, Filename: d.Filename, DocType: d.Type,
		Text: fmt.Sprintf("The %s %s (file %s, %s)", docTypeWord(d.Type), d.Reference, d.Filename, d.Status)}}
	if d.Status != "verified" {
		// Reconciliation counts only values a person has confirmed, and so does the agent.
		facts = append(facts, Fact{Origin: OriginProgram, Kind: "unconfirmed", DocumentID: d.ID, Filename: d.Filename, DocType: d.Type,
			Text: "A person has not confirmed this document's values yet, so they are not shown and are not in the program's figures. You can still read its pages."})
		return facts, fmt.Sprintf("Opened %s %s (not confirmed, so no values)", docTypeWord(d.Type), d.Reference), nil
	}
	for _, f := range d.Fields {
		text := fmt.Sprintf("%s: %s", strings.ReplaceAll(f.Name, "_", " "), f.Value)
		fact := Fact{Kind: "field", DocumentID: d.ID, Filename: d.Filename, DocType: d.Type, Page: f.Page, Quote: f.Excerpt, Text: text}
		if f.Name == "reference" || f.Name == "remarks" || f.Name == "supplier_name" || f.Name == "project" {
			// Words and identifiers are read from the page; they carry no value to be quoted back.
		} else {
			fact.Value = f.Value
		}
		if f.ByPerson {
			// The quote was the model's reading; what a person typed may differ from it, so it is not kept.
			fact.Origin, fact.Quote = OriginPerson, ""
			fact.Text += " (a person typed or corrected this"
			if f.OriginalValue != "" {
				fact.Text += "; the model first read " + f.OriginalValue
			}
			fact.Text += ")"
			facts = append(facts, fact)
			continue
		}
		facts = append(facts, e.docFact(ctx, fact))
	}
	for _, r := range d.Rows {
		desc := r.Description
		if r.Specification != "" {
			desc += " (" + r.Specification + ")"
		}
		for _, v := range []struct {
			kind, label, value, unit string
		}{
			{"row_quantity", "quantity", r.Quantity, r.Unit},
			{"row_unit_price", "unit price", r.UnitPrice, ""},
			{"row_total", "line total", r.Total, ""},
		} {
			if v.value == "" {
				continue
			}
			fact := Fact{Kind: v.kind, DocumentID: d.ID, Filename: d.Filename, DocType: d.Type, Page: r.Page, Quote: r.Excerpt,
				Text: fmt.Sprintf("Row %d, %s: %s", r.Line, desc, v.label), Value: exactDecimal(v.value), Unit: v.unit}
			if r.ByPerson {
				fact.Origin = OriginPerson
				fact.Quote = ""
				fact.Text += " (a person typed or corrected this row)"
				facts = append(facts, fact)
				continue
			}
			facts = append(facts, e.docFact(ctx, fact))
		}
	}
	return facts, fmt.Sprintf("Opened %s %s (%d values, %d rows)", docTypeWord(d.Type), d.Reference, len(d.Fields), len(d.Rows)), nil
}

// ---- read_page ----

func (e *env) readPage(ctx context.Context, a ToolArgs) ([]Fact, string, string, error) {
	if strings.TrimSpace(a.DocumentID) == "" || a.Page < 1 {
		return nil, "", "", errors.New("read_page needs a document_id and a page number starting at 1")
	}
	p, err := e.page(ctx, a.DocumentID, a.Page)
	switch {
	case errors.Is(err, ErrOutOfScope):
		return nil, "", "", errors.New("no document with that id is part of this project")
	case errors.Is(err, ErrNoPage):
		return nil, "", "", fmt.Errorf("that document has no page %d", a.Page)
	case err != nil:
		return nil, "", "", fmt.Errorf("the page could not be read: %w", err)
	}
	text := strings.TrimSpace(p.Text)
	cut := ""
	if utf8.RuneCountInString(text) > maxPageChars {
		text = shorten(text, maxPageChars)
		cut = " (the rest of the page was left out to keep this short)"
	}
	fact := Fact{Origin: OriginDocument, Kind: "page", DocumentID: p.DocumentID, Filename: p.Filename, DocType: p.DocType, Page: p.Page,
		Text: fmt.Sprintf("The text of page %d of the %s %s follows. Quote it exactly if you cite it", p.Page, docTypeWord(p.DocType), p.Reference)}
	body := "--- page text" + cut + " ---\n" + text + "\n--- end of page text ---\n"
	return []Fact{fact}, body, fmt.Sprintf("Read page %d of %s", p.Page, p.Filename), nil
}

// ---- search_documents ----

func (e *env) search(ctx context.Context, a ToolArgs) ([]Fact, string, error) {
	q := strings.Join(strings.Fields(a.Query), " ")
	if n := utf8.RuneCountInString(q); n < minQueryChars || n > maxQueryChars {
		return nil, "", fmt.Errorf("search_documents needs a query of %d to %d characters", minQueryChars, maxQueryChars)
	}
	pages, err := e.src.Pages(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("the pages could not be read: %w", err)
	}
	words := strings.Fields(q)
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	re := regexp.MustCompile(`(?i)` + strings.Join(words, `\s+`))

	docs := map[string]bool{}
	var hits []Fact
	matched := 0
	for _, p := range pages {
		docs[p.DocumentID] = true
		loc := re.FindStringIndex(p.Text)
		if loc == nil {
			continue
		}
		matched++
		if len(hits) >= maxSearchHits {
			continue
		}
		snippet := around(p.Text, loc[0], loc[1], 70)
		hits = append(hits, Fact{Origin: OriginDocument, Kind: "search_hit", DocumentID: p.DocumentID, Filename: p.Filename, DocType: p.DocType, Page: p.Page, Quote: snippet,
			Text: fmt.Sprintf("Found %q on page %d of the %s %s", q, p.Page, docTypeWord(p.DocType), p.Reference)})
	}
	verdict := fmt.Sprintf("%d pages match", matched)
	switch matched {
	case 0:
		verdict = "no page matches"
	case 1:
		verdict = "1 page matches"
	}
	head := Fact{Origin: OriginProgram, Kind: "search", Absent: matched == 0,
		Text: fmt.Sprintf("The program searched all %d pages of the project's %d documents for %q: %s", len(pages), len(docs), q, verdict)}
	summary := fmt.Sprintf("Searched the project for %q: %s", q, verdict)
	return append([]Fact{head}, hits...), summary, nil
}

// around cuts a snippet of the original text around a match, with white space collapsed.
func around(text string, start, end, pad int) string {
	lo, hi := start-pad, end+pad
	if lo < 0 {
		lo = 0
	}
	if hi > len(text) {
		hi = len(text)
	}
	for lo > 0 && !utf8.RuneStart(text[lo]) {
		lo--
	}
	for hi < len(text) && !utf8.RuneStart(text[hi]) {
		hi++
	}
	return strings.Join(strings.Fields(text[lo:hi]), " ")
}

// ---- get_history ----

func (e *env) getHistory(ctx context.Context) ([]Fact, string, error) {
	h, err := e.src.History(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("the history could not be read: %w", err)
	}
	var facts []Fact
	for _, n := range h.Notes {
		kind := "note"
		text := fmt.Sprintf("On %s a person recorded: %s", n.At.Format("2 Jan 2006"), n.Text)
		if n.Kind == "status" {
			kind, text = "decision", fmt.Sprintf("On %s a person changed the status: %s", n.At.Format("2 Jan 2006"), n.Text)
		}
		facts = append(facts, Fact{Origin: OriginPerson, Kind: kind, Text: text})
	}
	for _, x := range h.Earlier {
		fresh := "still current"
		if x.Stale {
			fresh = "out of date"
		}
		facts = append(facts, Fact{Origin: OriginEarlierAI, Kind: "earlier_investigation",
			Text: fmt.Sprintf("An earlier AI investigation on %s (%s, %s) said: %s. This is AI output, not evidence, and must be checked against the documents again.", x.At.Format("2 Jan 2006"), x.Status, fresh, x.Summary)})
	}
	if len(facts) == 0 {
		facts = []Fact{{Origin: OriginProgram, Kind: "history", Absent: true, Text: "No notes, decisions or earlier investigations are recorded for this finding."}}
	}
	return facts, fmt.Sprintf("Looked at the finding's history (%d notes or decisions, %d earlier investigations)", len(h.Notes), len(h.Earlier)), nil
}
