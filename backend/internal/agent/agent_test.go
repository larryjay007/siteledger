package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"siteledger/internal/llm"
)

// fakeModel answers each call from a script and records what it was asked, so the loop is tested with
// no network and no quota. A step of the script is a turn, a raw reply, or an error.
type fakeModel struct {
	mu      sync.Mutex
	script  []func(prompt string) (string, error)
	prompts []string
	systems []string
	schemas []json.RawMessage
}

func (f *fakeModel) GenerateJSON(ctx context.Context, req llm.Request) (llm.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, req.Prompt)
	f.systems = append(f.systems, req.System)
	f.schemas = append(f.schemas, req.Schema)
	i := len(f.prompts) - 1
	if i >= len(f.script) {
		return llm.Response{}, errors.New("the script ran out: the agent made more calls than the test expected")
	}
	text, err := f.script[i](req.Prompt)
	return llm.Response{Text: text, Model: "fake-model"}, err
}

func reply(v any) func(string) (string, error) {
	return func(string) (string, error) {
		b, _ := json.Marshal(v)
		return string(b), nil
	}
}

func raw(s string) func(string) (string, error) {
	return func(string) (string, error) { return s, nil }
}
func fail(err error) func(string) (string, error) {
	return func(string) (string, error) { return "", err }
}

type m = map[string]any

func tools(calls ...m) m { return m{"action": "use_tools", "tool_calls": calls} }
func call(tool, reason string, kv ...any) m {
	c := m{"tool": tool, "reason": reason}
	for i := 0; i+1 < len(kv); i += 2 {
		c[kv[i].(string)] = kv[i+1]
	}
	return c
}
func finish(summary string, claims ...m) m {
	if claims == nil {
		claims = []m{}
	}
	return m{"action": "finish", "report": m{"summary": summary, "claims": claims}}
}
func claim(kind, text string, ids ...string) m {
	if ids == nil {
		ids = []string{}
	}
	return m{"classification": kind, "text": text, "fact_ids": ids}
}

func runWith(t *testing.T, src Source, fm *fakeModel, mutate ...func(*Config)) Outcome {
	t.Helper()
	cfg := Config{MaxCalls: 6, Timeout: 5 * time.Second, Now: func() time.Time { return testNow }}
	for _, f := range mutate {
		f(&cfg)
	}
	return Run(context.Background(), fm, src, cfg)
}

// The ids the first two tool calls will produce on scenario B are stable, because the tools are
// deterministic. Looking one up by what it says keeps these tests honest if a tool gains a fact.
func factID(t *testing.T, o Outcome, kind, value string) string {
	t.Helper()
	for _, f := range o.Facts {
		if f.Kind == kind && (value == "" || f.Value == value) {
			return f.ID
		}
	}
	t.Fatalf("no %s fact %q", kind, value)
	return ""
}

func TestTheAgentChoosesToolsFromWhatItHasSeenAndReports(t *testing.T) {
	m := scenarioB()
	var gotFinding string
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "see what the program found"), call(ToolGetPurchase, "see the purchase"))),
		func(prompt string) (string, error) {
			gotFinding = prompt
			return reply(tools(call(ToolGetDocument, "the receiving report is where the lower figure comes from", "document_id", "doc-grn")))("")
		},
		reply(tools(call(ToolSearchDocuments, "look for any mention of damage or rejection", "query", "damaged"))),
		func(string) (string, error) {
			// Build the report from the real ids the tools produced.
			return reply(finish("The program found a difference of {F5}.",
				claim(ClaimEstablished, "The program found a difference of {F5}.", "F5")))("")
		},
	}}
	var progress, callsAt []int
	o := runWith(t, m, fm, func(c *Config) {
		c.OnStep = func(p Progress) { progress = append(progress, len(p.Steps)); callsAt = append(callsAt, p.CallsUsed) }
	})
	if o.Status != StatusCompleted || o.Report == nil || o.CallsUsed != 4 || o.Model != "fake-model" {
		t.Fatalf("status %s reason %q calls %d report %v", o.Status, o.Reason, o.CallsUsed, o.Report)
	}
	var seq []string
	for _, s := range o.Steps {
		if s.Kind == "tool" {
			seq = append(seq, s.Tool)
		}
	}
	if !reflect.DeepEqual(seq, []string{ToolGetFinding, ToolGetPurchase, ToolGetDocument, ToolSearchDocuments}) {
		t.Errorf("steps = %v", seq)
	}
	for i, s := range o.Steps {
		if s.Index != i+1 || s.Reason == "" || s.Summary == "" || s.At.IsZero() {
			t.Errorf("step %d = %+v", i, s)
		}
	}
	// Progress is announced step by step, not once at the end.
	if !reflect.DeepEqual(progress, []int{1, 2, 3, 4}) {
		t.Errorf("progress = %v", progress)
	}
	// Two tools on turn one are one model call; the count is of calls, not steps.
	if !reflect.DeepEqual(callsAt, []int{1, 1, 2, 3}) {
		t.Errorf("calls used at each step = %v", callsAt)
	}
	// What the model is shown on turn two is what the first tools really returned.
	if !strings.Contains(gotFinding, "F1 [program]") || !strings.Contains(gotFinding, "You asked for get_finding") || !strings.Contains(gotFinding, "document id doc-grn") {
		t.Errorf("turn two did not carry the tool answers:\n%s", gotFinding)
	}
	if !strings.Contains(o.Report.Summary, "8 lengths") || len(o.Report.Claims) != 1 {
		t.Errorf("report = %+v", o.Report)
	}
	for _, p := range fm.schemas {
		if !json.Valid(p) {
			t.Error("the turn schema must be valid JSON")
		}
	}
	if !strings.Contains(fm.systems[0], "Never write a number") {
		t.Error("the model must be told it never writes a figure")
	}
}

func TestEveryCallToAToolIsBoundByTheRunnerNotTheModel(t *testing.T) {
	m := scenarioB()
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetDocument, "x", "document_id", "someone-elses-doc"), call(ToolReadPage, "y", "document_id", "someone-elses-doc", "page", 1), call("drop_all_tables", "z"))),
		reply(finish("Needs review.")),
	}}
	o := runWith(t, m, fm)
	if len(o.Facts) != 0 {
		t.Errorf("nothing from another project may be learned: %+v", o.Facts)
	}
	bad := 0
	for _, s := range o.Steps {
		if s.Kind == "tool" && s.Error != "" {
			bad++
		}
	}
	if bad != 3 {
		t.Errorf("each refused call is a step that says why: %+v", o.Steps)
	}
	if !strings.Contains(fm.prompts[1], "That call could not be made") {
		t.Error("the model is told why, so it can try something else")
	}
}

func TestTheSourceHasNoWayToChangeAnything(t *testing.T) {
	typ := reflect.TypeOf((*Source)(nil)).Elem()
	allowed := map[string]bool{"Finding": true, "Purchase": true, "Document": true, "Page": true, "Pages": true, "History": true}
	for i := 0; i < typ.NumMethod(); i++ {
		name := typ.Method(i).Name
		if !allowed[name] {
			t.Errorf("Source.%s is not on the read-only list; a method that writes would give the model a way to change records", name)
		}
		for _, w := range []string{"Set", "Add", "Create", "Update", "Delete", "Write", "Save", "Send", "Confirm", "Edit"} {
			if strings.HasPrefix(name, w) {
				t.Errorf("Source.%s looks like a write", name)
			}
		}
		// Nothing takes a project or finding id: the binding is fixed when the Source is made.
		for j := 1; j < typ.Method(i).Type.NumIn(); j++ {
			if typ.Method(i).Type.In(j).Kind() == reflect.String && strings.Contains(strings.ToLower(typ.Method(i).Name), "project") {
				t.Errorf("Source.%s takes a project", name)
			}
		}
	}
	if len(ToolNames) != 6 {
		t.Errorf("the model has %d tools; the approved set is six, all read-only", len(ToolNames))
	}
}

func TestARepeatedCallIsNotRunTwice(t *testing.T) {
	m := scenarioB()
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "first"))),
		reply(tools(call(ToolGetFinding, "again"))),
		reply(finish("Needs review.")),
	}}
	o := runWith(t, m, fm)
	if m.calls["finding"] != 1 {
		t.Errorf("the finding was read %d times", m.calls["finding"])
	}
	if o.Steps[1].Error == "" || !strings.Contains(fm.prompts[2], "already made exactly this call") {
		t.Errorf("a repeat is recorded and the model is told: %+v", o.Steps)
	}
	// Whatever the spelling of the query, the same search is the same search.
	m2 := scenarioB()
	fm2 := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolSearchDocuments, "a", "query", "Store Keeper"), call(ToolSearchDocuments, "b", "query", "store keeper"))),
		reply(finish("Needs review.")),
	}}
	runWith(t, m2, fm2)
	if m2.calls["pages"] != 1 {
		t.Errorf("searched %d times", m2.calls["pages"])
	}
}

func TestOnlyThreeToolsRunInOneTurn(t *testing.T) {
	m := scenarioB()
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "1"), call(ToolGetPurchase, "2"), call(ToolGetHistory, "3"), call(ToolSearchDocuments, "4", "query", "damaged"))),
		reply(finish("Needs review.")),
	}}
	o := runWith(t, m, fm)
	n := 0
	for _, s := range o.Steps {
		if s.Kind == "tool" {
			n++
		}
	}
	if n != 3 || m.calls["pages"] != 0 {
		t.Errorf("tools run = %d, searches = %d", n, m.calls["pages"])
	}
	if o.Steps[3].Kind != "note" || !strings.Contains(o.Steps[3].Summary, "only the first 3") && !strings.Contains(o.Steps[0].Summary, "only the first 3") {
		// The note comes before the run of the three.
		found := false
		for _, s := range o.Steps {
			found = found || strings.Contains(s.Summary, "only the first 3")
		}
		if !found {
			t.Errorf("the cut must be recorded: %+v", o.Steps)
		}
	}
}

func TestTheBudgetStopsAnAgentThatNeverFinishes(t *testing.T) {
	m := scenarioB()
	var script []func(string) (string, error)
	queries := []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf"}
	for _, q := range queries {
		script = append(script, reply(tools(call(ToolSearchDocuments, "keep looking", "query", q))))
	}
	fm := &fakeModel{script: script}
	o := runWith(t, m, fm)
	if o.Status != StatusStoppedEarly || o.CallsUsed != 6 || len(fm.prompts) != 6 || o.Report != nil {
		t.Fatalf("status %s calls %d prompts %d report %v", o.Status, o.CallsUsed, len(fm.prompts), o.Report)
	}
	if !strings.Contains(o.Reason, "limit of 6 model calls") {
		t.Errorf("reason = %q", o.Reason)
	}
	// What it found is kept, and nothing is run on the last turn.
	searches := 0
	for _, s := range o.Steps {
		if s.Kind == "tool" && s.Tool == ToolSearchDocuments {
			searches++
		}
	}
	if searches != 5 {
		t.Errorf("searches run = %d, want 5 (the sixth turn's call is not run)", searches)
	}
	if !strings.Contains(fm.prompts[5], "LAST turn") || strings.Contains(fm.prompts[0], "LAST turn") || !strings.Contains(fm.prompts[4], "finish on your next turn") {
		t.Error("the model is told when it is on its last turn")
	}
	if len(o.Facts) == 0 {
		t.Error("an early stop keeps what was learned")
	}
}

func TestTheBudgetCanBeChanged(t *testing.T) {
	m := scenarioB()
	fm := &fakeModel{script: []func(string) (string, error){reply(tools(call(ToolGetFinding, "a"))), reply(tools(call(ToolGetPurchase, "b")))}}
	o := runWith(t, m, fm, func(c *Config) { c.MaxCalls = 2 })
	if o.CallsUsed != 2 || o.Status != StatusStoppedEarly || !strings.Contains(o.Reason, "limit of 2") {
		t.Errorf("%+v", o)
	}
}

func TestAnAgentThatFinishesWithoutLookingIsSentBack(t *testing.T) {
	fm := &fakeModel{script: []func(string) (string, error){
		reply(finish("Looks fine.", claim(ClaimQuestion, "Anything else?"))),
		reply(tools(call(ToolGetFinding, "now look"))),
		reply(finish("Needs review.", claim(ClaimQuestion, "Where did the lengths go?"))),
	}}
	o := runWith(t, scenarioB(), fm)
	if o.Status != StatusCompleted || o.CallsUsed != 3 || !strings.Contains(fm.prompts[1], "must look at the records") {
		t.Errorf("%s calls %d", o.Status, o.CallsUsed)
	}
}

func TestMalformedAnswersAreLostTurnsNotCrashes(t *testing.T) {
	fm := &fakeModel{script: []func(string) (string, error){
		raw(`{"action": "use_tools", "tool_calls": [`),
		raw(`{"action":"dance"}`),
		raw(`{"action":"use_tools","tool_calls":[]}`),
		raw(`{"action":"finish"}`),
		reply(tools(call(ToolGetFinding, "ok"))),
		reply(finish("Needs review.", claim(ClaimQuestion, "Where did the lengths go?"))),
	}}
	o := runWith(t, scenarioB(), fm)
	if o.Status != StatusCompleted || o.CallsUsed != 6 {
		t.Fatalf("%s %q calls %d", o.Status, o.Reason, o.CallsUsed)
	}
	notes := 0
	for _, s := range o.Steps {
		if s.Kind == "note" {
			notes++
		}
	}
	if notes != 4 {
		t.Errorf("each lost turn is recorded: %d notes", notes)
	}
	if !strings.Contains(fm.prompts[1], "could not be read") || !strings.Contains(fm.prompts[2], "must be use_tools or finish") {
		t.Error("the model is told what was wrong")
	}
}

func TestAModelThatCannotBeReached(t *testing.T) {
	// Nothing happened yet: failed.
	o := runWith(t, scenarioB(), &fakeModel{script: []func(string) (string, error){fail(llm.ErrBusy)}})
	if o.Status != StatusFailed || !strings.Contains(o.Reason, "busy") || o.CallsUsed != 1 {
		t.Errorf("%s %q", o.Status, o.Reason)
	}
	// Something happened first: what was learned is kept.
	o = runWith(t, scenarioB(), &fakeModel{script: []func(string) (string, error){reply(tools(call(ToolGetFinding, "a"))), fail(llm.ErrBusy)}})
	if o.Status != StatusStoppedEarly || len(o.Facts) == 0 || len(o.Steps) != 1 {
		t.Errorf("%s facts %d steps %d", o.Status, len(o.Facts), len(o.Steps))
	}
	for err, want := range map[error]string{llm.ErrNotConfigured: "no model is configured", llm.ErrRefused: "declined", llm.ErrTruncated: "cut off", errors.New("secret-key-abc123 leaked"): "unexpected problem"} {
		o := runWith(t, scenarioB(), &fakeModel{script: []func(string) (string, error){fail(err)}})
		if !strings.Contains(o.Reason, want) || strings.Contains(o.Reason, "secret-key") {
			t.Errorf("%v -> %q", err, o.Reason)
		}
	}
}

func TestTheTimeLimitStopsASlowModel(t *testing.T) {
	slow := func(string) (string, error) { time.Sleep(300 * time.Millisecond); return "", context.DeadlineExceeded }
	fm := &fakeModel{script: []func(string) (string, error){reply(tools(call(ToolGetFinding, "a"))), slow, reply(finish("x"))}}
	start := time.Now()
	o := runWith(t, scenarioB(), fm, func(c *Config) { c.Timeout = 100 * time.Millisecond })
	_ = start
	if o.Status != StatusStoppedEarly || !strings.Contains(o.Reason, "time limit") || len(o.Facts) == 0 {
		t.Errorf("%s %q", o.Status, o.Reason)
	}
}

func TestAReportWithRemovedStatementsGetsOneChanceToCorrectThem(t *testing.T) {
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "look"))),
		reply(finish("The program found a difference of {F5}.",
			claim(ClaimEstablished, "The program found a difference of {F5}.", "F5"),
			claim(ClaimEstablished, "The store keeper took 8 lengths."))),
		reply(finish("The program found a difference of {F5}.",
			claim(ClaimEstablished, "The program found a difference of {F5}.", "F5"),
			claim(ClaimQuestion, "Where did the missing lengths go?"))),
	}}
	o := runWith(t, scenarioB(), fm)
	if o.Status != StatusCompleted || o.CallsUsed != 3 || len(o.Report.Claims) != 2 || len(o.Report.Removed) != 0 {
		t.Fatalf("%s calls %d report %+v", o.Status, o.CallsUsed, o.Report)
	}
	if !strings.Contains(fm.prompts[2], "was removed because") || !strings.Contains(fm.prompts[2], "The store keeper took") {
		t.Errorf("the model is told what was removed and why:\n%s", fm.prompts[2])
	}
	hasNote := false
	for _, s := range o.Steps {
		hasNote = hasNote || strings.Contains(s.Summary, "asked to correct them once")
	}
	if !hasNote {
		t.Error("the correction is a recorded step")
	}
}

func TestAWorseCorrectionDoesNotReplaceTheFirstReport(t *testing.T) {
	good := claim(ClaimEstablished, "The program found a difference of {F5}.", "F5")
	bad := claim(ClaimEstablished, "The store keeper took 8 lengths.")
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "look"))),
		reply(finish("Needs review.", good, bad)),
		reply(finish("Needs review.", bad)),
	}}
	o := runWith(t, scenarioB(), fm)
	if o.Status != StatusCompleted || len(o.Report.Claims) != 1 || len(o.Report.Removed) != 1 {
		t.Errorf("the first report, with its one good claim, is kept: %+v", o.Report)
	}
}

func TestACorrectionIsOnlyAskedForOnceAndOnlyIfThereIsBudget(t *testing.T) {
	bad := claim(ClaimEstablished, "The store keeper took 8 lengths.")
	// Asked once: the second bad report is final.
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "look"))), reply(finish("Needs review.", bad)), reply(finish("Needs review.", bad)),
	}}
	o := runWith(t, scenarioB(), fm)
	if o.CallsUsed != 3 || o.Status != StatusStoppedEarly || o.Report == nil || len(o.Report.Claims) != 0 {
		t.Errorf("%s calls %d", o.Status, o.CallsUsed)
	}
	// No budget left: no correction.
	fm = &fakeModel{script: []func(string) (string, error){reply(tools(call(ToolGetFinding, "look"))), reply(finish("Needs review.", bad))}}
	o = runWith(t, scenarioB(), fm, func(c *Config) { c.MaxCalls = 2 })
	if o.CallsUsed != 2 || len(fm.prompts) != 2 || len(o.Report.Removed) != 1 {
		t.Errorf("calls %d", o.CallsUsed)
	}
}

func TestAReportWhoseEveryStatementFailedIsNotPresentedAsACompletedInvestigation(t *testing.T) {
	bad := claim(ClaimEstablished, "Fraud took place.")
	fm := &fakeModel{script: []func(string) (string, error){reply(tools(call(ToolGetFinding, "look"))), reply(finish("Needs review.", bad)), reply(finish("Needs review.", bad))}}
	o := runWith(t, scenarioB(), fm)
	if o.Status == StatusCompleted || !strings.Contains(o.Reason, "None of the agent's statements passed") || o.Report == nil || len(o.Report.Removed) == 0 {
		t.Errorf("%s %q", o.Status, o.Reason)
	}
}

func TestTheRunNeverTouchesTheSourceBeyondReading(t *testing.T) {
	m := scenarioB()
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "a"), call(ToolGetPurchase, "b"), call(ToolGetHistory, "c"))),
		reply(finish("Needs review.", claim(ClaimQuestion, "Where did the lengths go?"))),
	}}
	before := scenarioB()
	runWith(t, m, fm)
	if !reflect.DeepEqual(m.finding, before.finding) || !reflect.DeepEqual(m.purchase, before.purchase) || !reflect.DeepEqual(m.docs, before.docs) || !reflect.DeepEqual(m.pages, before.pages) {
		t.Error("an investigation must leave the records as they were")
	}
}

func TestAFinishWithNoReportAfterLookingIsSentBack(t *testing.T) {
	fm := &fakeModel{script: []func(string) (string, error){
		reply(tools(call(ToolGetFinding, "look"))),
		raw(`{"action":"finish"}`),
		reply(finish("Needs review.", claim(ClaimQuestion, "Where did the lengths go?"))),
	}}
	o := runWith(t, scenarioB(), fm)
	if o.Status != StatusCompleted || o.CallsUsed != 3 || !strings.Contains(fm.prompts[2], "gave no report") {
		t.Errorf("%s %d", o.Status, o.CallsUsed)
	}
}
