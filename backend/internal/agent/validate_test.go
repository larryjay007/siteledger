package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// seen runs the given tools against scenario B and returns the environment with everything they returned
// in its ledger, so a report can cite real facts.
func seen(t *testing.T, tools ...string) (*env, *Ledger) {
	t.Helper()
	e, l := newTestEnv(scenarioB())
	for _, name := range tools {
		args := ToolArgs{}
		switch name {
		case ToolGetDocument:
			args.DocumentID = "doc-grn"
		case ToolReadPage:
			args.DocumentID, args.Page = "doc-grn", 1
		case ToolSearchDocuments:
			args.Query = "damaged"
		}
		if r := e.Run(context.Background(), name, args); r.Err != "" {
			t.Fatalf("%s: %s", name, r.Err)
		}
	}
	return e, l
}

// idOf finds the id of the fact of a kind, optionally with a value or words in its text.
func idOf(t *testing.T, l *Ledger, kind, value, textHas string) string {
	t.Helper()
	for _, f := range l.All() {
		if f.Kind == kind && (value == "" || f.Value == value) && strings.Contains(f.Text, textHas) {
			return f.ID
		}
	}
	t.Fatalf("no %s fact (value %q, text %q) in %+v", kind, value, textHas, l.All())
	return ""
}

func checkClaim(e *env, c RawClaim) (Claim, string) { return e.validateClaim(context.Background(), c) }

func TestAClaimWritesFiguresOnlyThroughFacts(t *testing.T) {
	e, l := seen(t, ToolGetFinding, ToolGetDocument)
	rec := idOf(t, l, "row_quantity", "92", "")
	diff := idOf(t, l, "difference", "8", "")
	c, why := checkClaim(e, RawClaim{Classification: ClaimEstablished,
		Text: "The receiving report records {" + rec + "} and the program found a difference of {" + diff + "}.", FactIDs: []string{rec}})
	if why != "" {
		t.Fatal(why)
	}
	if c.Text != "The receiving report records 92 lengths and the program found a difference of 8 lengths." {
		t.Errorf("text = %q", c.Text)
	}
	// The fact written into the text counts as cited even though it was not listed.
	if len(c.Sources) != 2 || c.Sources[0].FactID != rec || c.Sources[1].FactID != diff {
		t.Errorf("sources = %+v", c.Sources)
	}
	if c.Sources[0].Filename != "03-site-receiving-report.pdf" || c.Sources[0].Page != 1 || c.Sources[0].Quote == "" || c.Sources[0].Origin != OriginDocument {
		t.Errorf("a source carries its document, page and quote, copied by the program: %+v", c.Sources[0])
	}
}

func TestAFigureTheModelWritesItselfIsRefused(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	id := idOf(t, l, "difference", "8", "")
	for name, text := range map[string]string{
		"digits":                       "The receiving report records 92 lengths.",
		"digits next to a placeholder": "{" + id + "} lengths, which is 8.",
		"a date":                       "It was received on 7 December.",
		"a year":                       "The order dates from 2026.",
		"grouped number":               "That comes to 76,000.00 in total.",
		"a percentage":                 "About 8% of the order is missing.",
		"words":                        "Eight lengths are missing.",
		"tens in words":                "Twenty lengths are missing.",
		"a fact label alone":           "See F2 for the quantity.",
	} {
		_, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: text})
		if why == "" {
			t.Errorf("%s: %q should be refused", name, text)
		}
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Where did the missing lengths go?"}); why != "" {
		t.Errorf("a sentence with no figure is fine: %s", why)
	}
	// "one" is an ordinary word.
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "No one has recorded a reason."}); why != "" {
		t.Errorf("%s", why)
	}
}

func TestAReferenceIsAllowedOnlyIfAToolShowedIt(t *testing.T) {
	e, _ := seen(t, ToolGetFinding, ToolGetPurchase, ToolGetDocument)
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Does GRN-LKP2-032 explain it?"}); why != "" {
		t.Errorf("a reference the tools showed is fine: %s", why)
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Does GRN-LKP2-099 explain it?"}); why == "" || !strings.Contains(why, "grn-lkp2-099") {
		t.Errorf("an invented reference must be refused: %q", why)
	}
	// A reference that was only ever mentioned by the model is not in the corpus.
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Is there a credit note CN-5521?"}); why == "" {
		t.Error("an invented credit note number must be refused")
	}
}

func TestAPlaceholderMustBeARealFactWithAFigure(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	noValue := idOf(t, l, "finding", "", "")
	for name, text := range map[string]string{
		"not a fact":            "The report records {F99}.",
		"a fact with no figure": "The report records {" + noValue + "}.",
	} {
		if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: text}); why == "" {
			t.Errorf("%s: should be refused", name)
		}
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "Something.", FactIDs: []string{"F99"}}); why == "" {
		t.Error("citing a fact no tool returned must be refused")
	}
}

func TestAQuotationMustBeOnAPageOfADocumentTheClaimCites(t *testing.T) {
	e, l := seen(t, ToolGetFinding, ToolGetDocument)
	remarks := idOf(t, l, "field", "", "remarks")
	inv := idOf(t, l, "figure", "100", "")
	good := RawClaim{Classification: ClaimEstablished, FactIDs: []string{remarks},
		Text: `The receiving report's only remark is "Counted at offloading by the store keeper".`}
	if _, why := checkClaim(e, good); why != "" {
		t.Errorf("an exact quote, whatever the page's spacing, is fine: %s", why)
	}
	invented := good
	invented.Text = `The receiving report's only remark is "Counted at offloading; 8 lengths rejected".`
	if _, why := checkClaim(e, invented); why == "" {
		t.Error("an invented quotation must be refused")
	}
	// The words are on the receiving report, but the claim cites the invoice.
	wrongDoc := good
	wrongDoc.FactIDs = []string{inv}
	if _, why := checkClaim(e, wrongDoc); why == "" || !strings.Contains(why, "not on a page of any document it cites") {
		t.Errorf("a quote must be on a cited document, not just somewhere: %q", why)
	}
	// Curly quotes are quotes too.
	curly := good
	curly.Text = "The remark is “Counted at offloading, then written off”."
	if _, why := checkClaim(e, curly); why == "" {
		t.Error("curly-quoted words are quotations too")
	}
}

func TestAnEstablishedFactNeedsEvidenceAndStatesNoCause(t *testing.T) {
	e, l := seen(t, ToolGetFinding, ToolGetHistory)
	diff := idOf(t, l, "difference", "8", "")
	if _, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "The documents disagree."}); why == "" {
		t.Error("an established statement with no facts must be refused")
	}
	for _, w := range []string{"The gap exists because of damage.", "The shortfall was caused by the supplier.", "It happened due to handling.", "As a result the invoice is wrong.", "Therefore the invoice is wrong.", "This is explained by the count."} {
		if _, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: w, FactIDs: []string{diff}}); why == "" {
			t.Errorf("%q states a cause in an established statement", w)
		}
		if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: w}); why != "" {
			t.Errorf("a question may wonder about a cause: %q -> %s", w, why)
		}
	}
}

func TestAnEarlierAIReportAndAnUncheckedQuoteNeverSupportAFact(t *testing.T) {
	m := scenarioB()
	m.history = HistoryInfo{Earlier: []EarlierInfo{{ID: "inv-0", Status: "completed", Summary: "Looked like a short delivery", At: testNow}}}
	m.finding.Evidence[0].Excerpt = "92 lengths of rebar, signed by J. Bello"
	e, l := newTestEnv(m)
	e.Run(context.Background(), ToolGetFinding, ToolArgs{})
	e.Run(context.Background(), ToolGetHistory, ToolArgs{})
	earlier := idOf(t, l, "earlier_investigation", "", "")
	unverified := idOf(t, l, "figure", "92", "")
	if _, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "It was a short delivery.", FactIDs: []string{earlier}}); why == "" || !strings.Contains(why, "earlier AI report") {
		t.Errorf("an earlier AI report is not evidence: %q", why)
	}
	// An earlier AI report may be cited by a question, which is how it can be followed up.
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Was it a short delivery, as an earlier report suggested?", FactIDs: []string{earlier}}); why != "" {
		t.Errorf("%s", why)
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "The report says so.", FactIDs: []string{unverified}}); why == "" || !strings.Contains(why, "could not be found") {
		t.Errorf("a fact whose quote is not on its page cannot support an established statement: %q", why)
	}
}

func TestAccusatoryWordingIsRefusedEverywhere(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	diff := idOf(t, l, "difference", "8", "")
	for _, w := range []string{"The supplier committed fraud.", "Someone stole the lengths.", "This looks like theft.", "There is no sign of fraud here.", "A dishonest count.", "Possible embezzlement.", "The store keeper cheated.", "A kickback is possible.", "The note was forged.", "This is misconduct."} {
		for _, k := range []string{ClaimEstablished, ClaimQuestion, ClaimGap, ClaimAction} {
			if _, why := checkClaim(e, RawClaim{Classification: k, Text: w, FactIDs: []string{diff}}); why == "" {
				t.Errorf("%s: %q should be refused", k, w)
			}
		}
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Is the corrected count consistent with the delivery note?"}); why != "" {
		t.Errorf("an ordinary word that merely contains a stem is fine: %s", why)
	}
}

func TestClassificationsAndSizesAreChecked(t *testing.T) {
	e, _ := seen(t, ToolGetFinding)
	if _, why := checkClaim(e, RawClaim{Classification: "proven", Text: "Fine."}); why == "" {
		t.Error("an unknown classification must be refused")
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: strings.Repeat("a ", 300)}); why == "" {
		t.Error("a very long statement must be refused")
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "  "}); why == "" {
		t.Error("an empty statement must be refused")
	}
	ids := make([]string, 9)
	for i := range ids {
		ids[i] = "F1"
	}
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "Fine.", FactIDs: ids}); why == "" {
		t.Error("too many cited facts must be refused")
	}
}

func TestTheReportKeepsWhatPassedAndRecordsWhatDidNot(t *testing.T) {
	e, l := seen(t, ToolGetFinding, ToolGetPurchase, ToolSearchDocuments)
	diff := idOf(t, l, "difference", "8", "")
	search := idOf(t, l, "search", "", "")
	steps := []Step{
		{Kind: "tool", Tool: ToolGetFinding, Summary: "Retrieved the finding and its figures"},
		{Kind: "tool", Tool: ToolGetDocument, Error: "no document with that id is part of this project"},
		{Kind: "note", Summary: "something about the run"},
		{Kind: "tool", Tool: ToolSearchDocuments, Summary: `Searched the project for "damaged": no page matches`},
	}
	raw := RawReport{
		Summary: "The program found a difference of {" + diff + "} between invoiced and received.",
		Claims: []RawClaim{
			{Classification: ClaimEstablished, Text: "The program found a difference of {" + diff + "}.", FactIDs: []string{diff}},
			{Classification: ClaimEstablished, Text: "The supplier shipped 8 fewer."},
			{Classification: ClaimGap, Text: "No page mentions damage.", FactIDs: []string{search}},
		},
	}
	r := e.BuildReport(context.Background(), raw, steps)
	if r.Summary != "The program found a difference of 8 lengths between invoiced and received." {
		t.Errorf("summary = %q", r.Summary)
	}
	if len(r.Claims) != 2 || len(r.Removed) != 1 || r.Removed[0].Text != "The supplier shipped 8 fewer." || r.Removed[0].Reason == "" {
		t.Errorf("claims %d, removed %+v", len(r.Claims), r.Removed)
	}
	if len(r.Examined) != 2 || r.Examined[0] != "Retrieved the finding and its figures" {
		t.Errorf("only steps that really ran are listed as examined: %+v", r.Examined)
	}
}

func TestASummaryThatFailsIsReplacedNotKept(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	diff := idOf(t, l, "difference", "8", "")
	for name, s := range map[string]string{
		"a figure":      "Eight lengths are missing.",
		"a quotation":   `The remark says "counted at offloading".`,
		"a cause":       "The gap exists because of the count.",
		"an accusation": "Fraud is possible.",
		"empty":         "",
		"too long":      strings.Repeat("A sentence without any figures in it. ", 20),
	} {
		r := e.BuildReport(context.Background(), RawReport{Summary: s, Claims: []RawClaim{{Classification: ClaimEstablished, Text: "The program found {" + diff + "}.", FactIDs: []string{diff}}}}, nil)
		if !strings.Contains(r.Summary, "did not pass the checks") || len(r.Removed) != 1 || r.Removed[0].Classification != "summary" {
			t.Errorf("%s: summary %q removed %+v", name, r.Summary, r.Removed)
		}
		if strings.Contains(r.Summary, s) && s != "" {
			t.Errorf("%s: the failed summary must not survive", name)
		}
		if len(r.Claims) != 1 {
			t.Errorf("%s: a failed summary must not take the claims with it", name)
		}
	}
}

// The agent never chooses the money. It is the program's figure, quoted, and only if the agent looked at the finding.
func TestTheExposureIsTheProgramsFigureNotTheModels(t *testing.T) {
	e, _ := seen(t, ToolGetFinding)
	r := e.BuildReport(context.Background(), RawReport{Summary: "Needs review."}, nil)
	if r.Exposure == nil || r.Exposure.Amount != "76000" || r.Exposure.Filename != "04-invoice.pdf" || r.Exposure.Page != 1 || !strings.Contains(r.Exposure.Text, "9500") {
		t.Errorf("exposure = %+v", r.Exposure)
	}
	e2, _ := seen(t, ToolGetPurchase)
	if r := e2.BuildReport(context.Background(), RawReport{Summary: "Needs review."}, nil); r.Exposure != nil {
		t.Errorf("no finding was read, so no money is shown: %+v", r.Exposure)
	}
}

func TestAReportShowsAtMostTwelveStatements(t *testing.T) {
	e, _ := seen(t, ToolGetFinding)
	var claims []RawClaim
	for i := 0; i < 15; i++ {
		claims = append(claims, RawClaim{Classification: ClaimQuestion, Text: "Is there something else to look at?"})
	}
	r := e.BuildReport(context.Background(), RawReport{Summary: "Needs review.", Claims: claims}, nil)
	if len(r.Claims) != maxClaims || len(r.Removed) != 3 {
		t.Errorf("claims %d removed %d", len(r.Claims), len(r.Removed))
	}
}

func TestFactLabelsAreReadWhateverTheSpacing(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	diff := idOf(t, l, "difference", "8", "")
	c, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "The program found a difference.", FactIDs: []string{"  " + diff + " "}})
	if why != "" || len(c.Sources) != 1 || c.Sources[0].FactID != diff {
		t.Errorf("%q %+v", why, c.Sources)
	}
}

// A quotation is judged by the page, not by the cited fact's own quote: a fact whose own quote failed can
// still point at a page that does contain the words.
func TestAQuotationOnACitedPageIsFineEvenIfTheFactsOwnQuoteFailed(t *testing.T) {
	m := scenarioB()
	m.finding.Evidence[0].Excerpt = "not on the page"
	e, l := newTestEnv(m)
	e.Run(context.Background(), ToolGetFinding, ToolArgs{})
	unverified := idOf(t, l, "figure", "92", "")
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, FactIDs: []string{unverified}, Text: `The page says "counted at offloading".`}); why != "" {
		t.Error(why)
	}
	// A fact with no page gives nothing to quote from.
	prog := idOf(t, l, "difference", "8", "")
	if _, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, FactIDs: []string{prog}, Text: `The page says "counted at offloading".`}); why == "" {
		t.Error("a program fact names no page")
	}
}

// The page reads sources as a list, so a statement with none must give an empty list, not null.
func TestAStatementWithNoSourcesHasAnEmptyListNotNull(t *testing.T) {
	e, _ := seen(t, ToolGetFinding)
	r := e.BuildReport(context.Background(), RawReport{Summary: "Needs review.", Claims: []RawClaim{{Classification: ClaimQuestion, Text: "Where did the lengths go?"}}}, nil)
	b, _ := json.Marshal(r)
	for _, bad := range []string{`"sources":null`, `"claims":null`, `"removed":null`, `"examined":null`} {
		if strings.Contains(string(b), bad) {
			t.Errorf("report JSON has %s: %s", bad, b)
		}
	}
	if !strings.Contains(string(b), `"sources":[]`) {
		t.Errorf("report JSON = %s", b)
	}
}

// The program writes a value's unit after it ("8 lengths"). A model that writes the unit as well
// ("{F5} lengths") must not make it read "8 lengths lengths".
func TestAUnitTheModelRepeatsIsNotWrittenTwice(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	diff := idOf(t, l, "difference", "8", "")
	for text, want := range map[string]string{
		"The difference is {" + diff + "} lengths.":           "The difference is 8 lengths.",
		"The difference is {" + diff + "} LENGTHS of rebar.":  "The difference is 8 lengths of rebar.",
		"The difference is {" + diff + "}.":                   "The difference is 8 lengths.",
		"The difference is {" + diff + "} lengthsabc.":        "The difference is 8 lengths lengthsabc.",
		"The difference is {" + diff + "} bars, not lengths.": "The difference is 8 lengths bars, not lengths.",
	} {
		c, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: text})
		if why != "" {
			t.Errorf("%q refused: %s", text, why)
			continue
		}
		if c.Text != want {
			t.Errorf("%q became %q, want %q", text, c.Text, want)
		}
	}
}

func TestFiguresAreWrittenWithThousandsSeparatorsButReferencesAreNot(t *testing.T) {
	for _, c := range []struct {
		f    Fact
		want string
	}{
		{Fact{Kind: "amount_at_stake", Value: "76000"}, "76,000"},
		{Fact{Kind: "figure", Value: "1234567.50"}, "1,234,567.50"},
		{Fact{Kind: "total", Value: "-12000"}, "-12,000"},
		{Fact{Kind: "row_unit_price", Value: "9500"}, "9,500"},
		{Fact{Kind: "row_total", Value: "950000"}, "950,000"},
		{Fact{Kind: "row_quantity", Value: "1250"}, "1,250"},
		{Fact{Kind: "difference", Value: "8"}, "8"},
		{Fact{Kind: "difference", Value: "999"}, "999"},
		{Fact{Kind: "difference", Value: "1000"}, "1,000"},
		{Fact{Kind: "field", Value: "20260143"}, "20260143"},
		{Fact{Kind: "figure", Value: "PO/0143"}, "PO/0143"},
		{Fact{Kind: "figure", Value: "0.3"}, "0.3"},
	} {
		if got := display(c.f); got != c.want {
			t.Errorf("%s %q shown as %q, want %q", c.f.Kind, c.f.Value, got, c.want)
		}
	}
	e, l := seen(t, ToolGetFinding)
	c, why := checkClaim(e, RawClaim{Classification: ClaimQuestion, Text: "It comes to {" + idOf(t, l, "amount_at_stake", "", "") + "}."})
	if why != "" || c.Text != "It comes to 76,000." {
		t.Errorf("claim = %q, %s", c.Text, why)
	}
}

// "No additional records were found" must rest on a search that found nothing (or a total no document gives);
// a search that did find pages shows the opposite, and a statement with no facts shows nothing.
func TestAnEvidenceGapMustCiteAFactThatShowsAnAbsence(t *testing.T) {
	e, l := seen(t, ToolGetFinding, ToolGetPurchase, ToolSearchDocuments)
	if r := e.Run(context.Background(), ToolSearchDocuments, ToolArgs{Query: "receiving"}); r.Err != "" {
		t.Fatal(r.Err)
	}
	var none, hits string
	for _, f := range l.All() {
		if f.Kind == "search" && f.Absent {
			none = f.ID
		}
		if f.Kind == "search" && !f.Absent {
			hits = f.ID
		}
	}
	if none == "" || hits == "" {
		t.Fatalf("need a search with no match and one with matches: %+v", l.All())
	}
	absentTotal := ""
	for _, f := range l.All() {
		if f.Kind == "absent_total" {
			absentTotal = f.ID
		}
	}
	gap := func(ids ...string) string {
		_, why := checkClaim(e, RawClaim{Classification: ClaimGap, Text: "No page records a return.", FactIDs: ids})
		return why
	}
	if why := gap(none); why != "" {
		t.Errorf("a search with no match shows an absence: %s", why)
	}
	if why := gap(hits); why == "" {
		t.Error("a search that found pages does not show an absence")
	}
	if why := gap(); why == "" {
		t.Error("a gap with no facts shows nothing")
	}
	if why := gap(hits, none); why != "" {
		t.Errorf("one fact showing the absence is enough: %s", why)
	}
	if absentTotal != "" {
		if why := gap(absentTotal); why != "" {
			t.Errorf("a total no document gives shows an absence: %s", why)
		}
	}
}

func TestAnIdWithACitationSuffixMeansItsFactButOnlyIfThatFactExists(t *testing.T) {
	e, l := seen(t, ToolGetFinding)
	diff := idOf(t, l, "difference", "8", "")
	c, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "The program found a difference.", FactIDs: []string{diff + ".citation.0"}})
	if why != "" || len(c.Sources) != 1 || c.Sources[0].FactID != diff {
		t.Errorf("claim = %+v, %s", c, why)
	}
	for _, bad := range []string{"F99.citation.0", "X1.a", "F1x", "F.1"} {
		if _, why := checkClaim(e, RawClaim{Classification: ClaimEstablished, Text: "Something.", FactIDs: []string{bad}}); why == "" {
			t.Errorf("%q must still be refused", bad)
		}
	}
}
