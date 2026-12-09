package agent

import (
	"context"
	"strings"
	"testing"
)

func newTestEnv(m *memSource) (*env, *Ledger) {
	l := NewLedger()
	return newEnv(m, l), l
}

func factByKind(l *Ledger, kind string) []Fact {
	var out []Fact
	for _, f := range l.All() {
		if f.Kind == kind {
			out = append(out, f)
		}
	}
	return out
}

func TestGetFindingGivesTheProgramsFiguresAndTheMoney(t *testing.T) {
	e, l := newTestEnv(scenarioB())
	r := e.Run(context.Background(), ToolGetFinding, ToolArgs{})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	diff := factByKind(l, "difference")
	if len(diff) != 1 || diff[0].Value != "8" || diff[0].Origin != OriginProgram || diff[0].Unit != "lengths" {
		t.Errorf("difference = %+v", diff)
	}
	money := factByKind(l, "amount_at_stake")
	if len(money) != 1 || money[0].Value != "76000" || money[0].Origin != OriginProgram || !strings.Contains(money[0].Text, "9500") {
		t.Errorf("amount at stake = %+v", money)
	}
	figs := factByKind(l, "figure")
	if len(figs) != 2 {
		t.Fatalf("figures = %+v", figs)
	}
	for _, f := range figs {
		if f.Origin != OriginDocument || f.Unverified || f.Quote == "" || f.Page != 1 {
			t.Errorf("a figure from a document should carry a verified quote: %+v", f)
		}
	}
	if figs[0].Value != "92" || figs[1].Value != "100" {
		t.Errorf("figure values = %q, %q", figs[0].Value, figs[1].Value)
	}
	for _, id := range r.FactIDs {
		if !strings.Contains(r.Text, id+" ") {
			t.Errorf("the model must be shown %s", id)
		}
	}
}

// A figure whose quote is not on the page it names is shown, but marked, and keeps no quote.
func TestAFigureWhoseQuoteIsNotOnItsPageIsMarkedUnverified(t *testing.T) {
	m := scenarioB()
	m.finding.Evidence[0].Excerpt = "Y12 bars, 12m   92 lengths — damaged in transit"
	e, l := newTestEnv(m)
	e.Run(context.Background(), ToolGetFinding, ToolArgs{})
	figs := factByKind(l, "figure")
	if !figs[0].Unverified || figs[0].Quote != "" {
		t.Errorf("a made-up quote must not be kept: %+v", figs[0])
	}
	if figs[1].Unverified {
		t.Errorf("the other figure is fine: %+v", figs[1])
	}
}

func TestGetPurchaseShowsTotalsDocumentsAndWhatIsMissing(t *testing.T) {
	m := scenarioB()
	m.purchase.Rows[0].Dispatched = nil
	m.purchase.Outstanding = []OutstandingInfo{{Material: "12mm bar", Unit: "lengths", Quantity: "40.0000", Scheduled: str("2026-12-18")}}
	e, l := newTestEnv(m)
	r := e.Run(context.Background(), ToolGetPurchase, ToolArgs{})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	totals := factByKind(l, "total")
	if len(totals) != 3 || totals[0].Value != "100" || totals[1].Value != "92" || totals[2].Value != "100" {
		t.Errorf("totals = %+v", totals)
	}
	if got := factByKind(l, "absent_total"); len(got) != 1 || !strings.Contains(got[0].Text, "dispatched") {
		t.Errorf("a total that is on no document must be said to be absent, never 0: %+v", got)
	}
	if got := factByKind(l, "outstanding"); len(got) != 1 || got[0].Value != "40" {
		t.Errorf("outstanding = %+v", got)
	}
	if !strings.Contains(r.Text, "document id doc-grn") {
		t.Errorf("the model needs each document's id to open it:\n%s", r.Text)
	}
}

func TestGetDocumentGivesFieldsRowsAndTheirSources(t *testing.T) {
	e, l := newTestEnv(scenarioB())
	r := e.Run(context.Background(), ToolGetDocument, ToolArgs{DocumentID: "doc-grn"})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	var remarks, qty *Fact
	for _, f := range l.All() {
		f := f
		if f.Kind == "field" && strings.HasPrefix(f.Text, "remarks") {
			remarks = &f
		}
		if f.Kind == "row_quantity" {
			qty = &f
		}
	}
	if remarks == nil || remarks.Unverified || !contains(remarks.Quote, "counted at offloading by the store keeper") || remarks.Value != "" {
		t.Errorf("remarks = %+v", remarks)
	}
	if qty == nil || qty.Value != "92" || qty.Unit != "lengths" || qty.Unverified {
		t.Errorf("quantity = %+v", qty)
	}
}

func TestAValueAPersonCorrectedIsLabelledAsTheirs(t *testing.T) {
	m := scenarioB()
	d := m.docs["doc-grn"]
	d.Rows[0].ByPerson = true
	d.Fields[1].ByPerson, d.Fields[1].OriginalValue = true, "Counted at offloading"
	m.docs["doc-grn"] = d
	e, l := newTestEnv(m)
	e.Run(context.Background(), ToolGetDocument, ToolArgs{DocumentID: "doc-grn"})
	person := 0
	for _, f := range l.All() {
		if f.Origin == OriginPerson {
			person++
			if f.Quote != "" || !strings.Contains(f.Text, "a person typed or corrected") {
				t.Errorf("a person's value has no page quote and says whose it is: %+v", f)
			}
		}
	}
	if person != 2 {
		t.Errorf("person facts = %d, want the remarks and the quantity", person)
	}
}

// The model can name any id. One that is not in the project is refused, and nothing is learned.
func TestADocumentOutsideTheProjectIsRefused(t *testing.T) {
	m := scenarioB()
	e, l := newTestEnv(m)
	for _, call := range []struct {
		tool string
		args ToolArgs
	}{
		{ToolGetDocument, ToolArgs{DocumentID: "someone-elses-doc"}},
		{ToolReadPage, ToolArgs{DocumentID: "someone-elses-doc", Page: 1}},
	} {
		r := e.Run(context.Background(), call.tool, call.args)
		if r.Err == "" || len(r.FactIDs) != 0 || r.Text != "" {
			t.Errorf("%s: %+v", call.tool, r)
		}
		if !strings.Contains(r.Err, "part of this project") {
			t.Errorf("the model should be told why: %q", r.Err)
		}
	}
	if len(l.All()) != 0 {
		t.Errorf("nothing may enter the ledger: %+v", l.All())
	}
}

func TestBadArgumentsAreReportedNotCrashed(t *testing.T) {
	e, _ := newTestEnv(scenarioB())
	for name, c := range map[string]struct {
		tool string
		args ToolArgs
	}{
		"no document id":    {ToolGetDocument, ToolArgs{}},
		"no page":           {ToolReadPage, ToolArgs{DocumentID: "doc-grn"}},
		"page zero":         {ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 0}},
		"page past the end": {ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 9}},
		"empty query":       {ToolSearchDocuments, ToolArgs{Query: "  "}},
		"one letter":        {ToolSearchDocuments, ToolArgs{Query: "x"}},
		"huge query":        {ToolSearchDocuments, ToolArgs{Query: strings.Repeat("a", 200)}},
		"unknown tool":      {"drop_all_tables", ToolArgs{}},
	} {
		r := e.Run(context.Background(), c.tool, c.args)
		if r.Err == "" || r.Text != "" {
			t.Errorf("%s: want an error, got %+v", name, r)
		}
	}
	if r := e.Run(context.Background(), "drop_all_tables", ToolArgs{}); !strings.Contains(r.Err, "get_finding") {
		t.Errorf("an unknown tool should be told the real ones: %q", r.Err)
	}
}

func TestReadPageShowsTheTextAndAllowsQuotingIt(t *testing.T) {
	e, l := newTestEnv(scenarioB())
	r := e.Run(context.Background(), ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 1})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	if !strings.Contains(r.Text, "by  the  store  keeper") || !strings.Contains(r.Text, "--- page text") {
		t.Errorf("the page text should be shown as it is stored:\n%s", r.Text)
	}
	pf := factByKind(l, "page")
	if len(pf) != 1 || pf[0].DocumentID != "doc-grn" || pf[0].Page != 1 || pf[0].Origin != OriginDocument {
		t.Errorf("page fact = %+v", pf)
	}
	if !l.InCorpus("GRN-LKP2-032") || !l.InCorpus("DN-88290") {
		t.Error("references on a page the tools showed must be recognised later")
	}
}

func TestALongPageIsCutAndSaysSo(t *testing.T) {
	m := scenarioB()
	m.pages[2].Text = strings.Repeat("line of text\n", 1000)
	e, _ := newTestEnv(m)
	r := e.Run(context.Background(), ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 1})
	if len(r.Text) > maxPageChars+600 || !strings.Contains(r.Text, "left out to keep this short") {
		t.Errorf("a long page must be cut and say so (len %d)", len(r.Text))
	}
}

func TestSearchFindsAWordWhateverTheSpacingOrCapitals(t *testing.T) {
	e, l := newTestEnv(scenarioB())
	r := e.Run(context.Background(), ToolSearchDocuments, ToolArgs{Query: "Store Keeper"})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	hits := factByKind(l, "search_hit")
	if len(hits) != 1 || hits[0].DocumentID != "doc-grn" || hits[0].Page != 1 || hits[0].Unverified {
		t.Fatalf("hits = %+v", hits)
	}
	// Whatever snippet is shown is copied from the page, so it can be quoted back.
	if !e.quoteOnPage(context.Background(), "doc-grn", 1, hits[0].Quote) || !strings.Contains(squash(hits[0].Quote), "store keeper") {
		t.Errorf("snippet = %q", hits[0].Quote)
	}
	head := factByKind(l, "search")
	if len(head) != 1 || head[0].Origin != OriginProgram || !strings.Contains(head[0].Text, "1 page matches") || !strings.Contains(head[0].Text, "all 4 pages") {
		t.Errorf("search fact = %+v", head)
	}
	if r.Summary != `Searched the project for "Store Keeper": 1 page matches` {
		t.Errorf("summary = %q", r.Summary)
	}
}

// A search that finds nothing is itself a fact, so an absence can be cited and is never silent.
func TestASearchThatFindsNothingSaysSo(t *testing.T) {
	e, l := newTestEnv(scenarioB())
	r := e.Run(context.Background(), ToolSearchDocuments, ToolArgs{Query: "damaged"})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	if len(factByKind(l, "search_hit")) != 0 {
		t.Error("there is no hit to show")
	}
	head := factByKind(l, "search")
	if len(head) != 1 || !strings.Contains(head[0].Text, "no page matches") || !strings.Contains(head[0].Text, `"damaged"`) {
		t.Errorf("search fact = %+v", head)
	}
	if r.Summary != `Searched the project for "damaged": no page matches` {
		t.Errorf("summary = %q", r.Summary)
	}
}

func TestSearchShowsAtMostEightHitsButCountsAll(t *testing.T) {
	m := scenarioB()
	for i := 0; i < 20; i++ {
		m.pages = append(m.pages, PageText{DocumentID: "doc-po", Filename: "x.pdf", DocType: "purchase_order", Page: 100 + i, Text: "Lekki Phase 2 site"})
	}
	e, l := newTestEnv(m)
	e.Run(context.Background(), ToolSearchDocuments, ToolArgs{Query: "Lekki Phase 2"})
	if got := len(factByKind(l, "search_hit")); got != maxSearchHits {
		t.Errorf("hits shown = %d, want %d", got, maxSearchHits)
	}
	if h := factByKind(l, "search"); len(h) != 1 || !strings.Contains(h[0].Text, "21 pages match") {
		t.Errorf("the count must cover every match: %+v", h)
	}
}

func TestHistoryLabelsAnEarlierAIReportAsNotEvidence(t *testing.T) {
	m := scenarioB()
	m.history = HistoryInfo{
		Notes:   []NoteInfo{{Kind: "note", Text: "Rang the store keeper, will confirm.", At: testNow}},
		Earlier: []EarlierInfo{{ID: "inv-1", Status: "completed", Summary: "The cause was damage in transit", At: testNow, Stale: true}},
	}
	e, l := newTestEnv(m)
	r := e.Run(context.Background(), ToolGetHistory, ToolArgs{})
	if r.Err != "" {
		t.Fatal(r.Err)
	}
	note, ai := factByKind(l, "note"), factByKind(l, "earlier_investigation")
	if len(note) != 1 || note[0].Origin != OriginPerson || !strings.Contains(note[0].Text, "Rang the store keeper") {
		t.Errorf("note = %+v", note)
	}
	if len(ai) != 1 || ai[0].Origin != OriginEarlierAI || !strings.Contains(ai[0].Text, "not evidence") || !strings.Contains(ai[0].Text, "out of date") {
		t.Errorf("earlier AI report = %+v", ai)
	}
}

func TestEmptyHistoryIsSaid(t *testing.T) {
	e, l := newTestEnv(scenarioB())
	e.Run(context.Background(), ToolGetHistory, ToolArgs{})
	if h := factByKind(l, "history"); len(h) != 1 || !strings.Contains(h[0].Text, "No notes") {
		t.Errorf("history = %+v", h)
	}
}

func TestAnAnswerTooLongToShowKeepsOnlyWhatItShowed(t *testing.T) {
	m := scenarioB()
	for i := 0; i < 400; i++ {
		m.purchase.Questions = append(m.purchase.Questions, strings.Repeat("a question about something ", 4))
	}
	e, l := newTestEnv(m)
	r := e.Run(context.Background(), ToolGetPurchase, ToolArgs{})
	if len(r.Text) > maxResultChars+400 || !strings.Contains(r.Text, "more facts were left out") {
		t.Errorf("an oversize answer must be cut and say so (len %d)", len(r.Text))
	}
	if len(l.All()) != len(r.FactIDs) {
		t.Errorf("only facts the model was shown may be in the ledger: %d vs %d", len(l.All()), len(r.FactIDs))
	}
}

func TestExactDecimalNeverRounds(t *testing.T) {
	for in, want := range map[string]string{
		"92.0000": "92", "9500.5000": "9500.5", "9,500.00": "9500", "0.30": "0.3", "100": "100",
		"1062000.0000": "1062000", "0.12345678": "0.12345678", "07 Dec 2026": "07 Dec 2026", "": "",
	} {
		if got := exactDecimal(in); got != want {
			t.Errorf("exactDecimal(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTokensKeepReferencesWholeAndFigureGroupingsEqual(t *testing.T) {
	got := tokens("See PO/LKP2/0143, DN-88290 (12mm) and 9,500.00 for 92 lengths.")
	has := map[string]bool{}
	for _, g := range got {
		has[g] = true
	}
	for _, want := range []string{"po/lkp2/0143", "dn-88290", "12mm", "9,500.00", "9500.00", "92"} {
		if !has[want] {
			t.Errorf("missing token %q in %v", want, got)
		}
	}
	if isPlainNumber("dn-88290") || isPlainNumber("12mm") || !isPlainNumber("92") || !isPlainNumber("9,500.00") || !isPlainNumber("2026") {
		t.Error("plain numbers are numbers only; references and sizes are not")
	}
}

// Only a quantity carries the material's unit. A price or a date on the same finding does not.
func TestOnlyAQuantityCarriesTheUnit(t *testing.T) {
	m := scenarioB()
	m.finding.Evidence = append(m.finding.Evidence, EvidenceRef{DocumentID: "doc-inv", Filename: "04-invoice.pdf", DocType: "invoice", Page: 1,
		Field: "unit price", Value: "9,500.00", Excerpt: "1   12mm reinforcement bar, 12m       100   lengths    9,500.00     950,000.00"})
	e, l := newTestEnv(m)
	e.Run(context.Background(), ToolGetFinding, ToolArgs{})
	for _, f := range factByKind(l, "figure") {
		if strings.Contains(f.Text, "unit price") && f.Unit != "" {
			t.Errorf("a price is not measured in lengths: %+v", f)
		}
		if strings.Contains(f.Text, "quantity") && f.Unit != "lengths" {
			t.Errorf("a quantity is: %+v", f)
		}
	}
}

func TestPageZeroIsToldTheNumberingStartsAtOne(t *testing.T) {
	e, _ := newTestEnv(scenarioB())
	r := e.Run(context.Background(), ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 0})
	if !strings.Contains(r.Err, "starting at 1") {
		t.Errorf("err = %q", r.Err)
	}
	if r := e.Run(context.Background(), ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 9}); !strings.Contains(r.Err, "has no page 9") {
		t.Errorf("err = %q", r.Err)
	}
}

func TestAnUnconfirmedDocumentShowsNoValuesJustAsReconciliationCountsNone(t *testing.T) {
	m := scenarioB()
	d := m.docs["doc-grn"]
	d.Status = "ready_for_review"
	d.Fields, d.Rows = nil, nil
	m.docs["doc-grn"] = d
	e, l := newTestEnv(m)
	r := e.Run(context.Background(), ToolGetDocument, ToolArgs{DocumentID: "doc-grn"})
	if r.Err != "" || len(factByKind(l, "unconfirmed")) != 1 || len(factByKind(l, "row_quantity")) != 0 {
		t.Errorf("%+v %+v", r, l.All())
	}
	if !strings.Contains(r.Summary, "not confirmed") {
		t.Errorf("summary = %q", r.Summary)
	}
	// Its pages can still be read.
	if r := e.Run(context.Background(), ToolReadPage, ToolArgs{DocumentID: "doc-grn", Page: 1}); r.Err != "" {
		t.Error(r.Err)
	}
}
