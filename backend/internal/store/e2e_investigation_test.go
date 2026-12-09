package store_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"siteledger/internal/agent"
	"siteledger/internal/httpapi"
	"siteledger/internal/llm"
	"siteledger/internal/storage"
	"siteledger/internal/store"
)

// This test runs a whole investigation the way the live server does: the real database, the real stores, the
// real HTTP layer and the real agent loop, with only the model replaced by a script. It uses scenario B of the
// synthetic demo (100 ordered, 100 dispatched, 92 received, 100 invoiced) so a failure here is a failure on
// the demo.

type script struct {
	mu      sync.Mutex
	turns   []func(prompt string) string
	prompts []string
	gate    chan struct{} // when set, the first call waits for it
}

func (s *script) GenerateJSON(_ context.Context, req llm.Request) (llm.Response, error) {
	s.mu.Lock()
	s.prompts = append(s.prompts, req.Prompt)
	i := len(s.prompts)
	s.mu.Unlock()
	if s.gate != nil && i == 1 {
		<-s.gate
	}
	if i > len(s.turns) {
		return llm.Response{}, fmt.Errorf("the script ran out at call %d", i)
	}
	return llm.Response{Text: s.turns[i-1](req.Prompt), Model: "scripted"}, nil
}

func js(v any) string { b, _ := json.Marshal(v); return string(b) }

var label = regexp.MustCompile(`(?m)^(F\d+) .*$`)

func idIn(prompt, words string) string {
	for _, m := range label.FindAllString(prompt, -1) {
		if strings.Contains(m, words) {
			return strings.SplitN(m, " ", 2)[0]
		}
	}
	return "F0"
}

func usualRun() *script {
	return &script{turns: []func(string) string{
		func(string) string {
			return js(map[string]any{"action": "use_tools", "tool_calls": []any{
				map[string]any{"tool": "get_finding", "reason": "see what the program found"},
				map[string]any{"tool": "get_purchase", "reason": "see the purchase and its documents"}}})
		},
		func(p string) string {
			// The model finds the receiving report's id in what get_purchase returned, as a real one would.
			m := regexp.MustCompile(`receiving report GRN-E2E \(file [^,]+, document id ([0-9a-f-]+)`).FindStringSubmatch(p)
			id := ""
			if m != nil {
				id = m[1]
			}
			return js(map[string]any{"action": "use_tools", "tool_calls": []any{
				map[string]any{"tool": "get_document", "reason": "the lower figure is on the receiving report", "document_id": id},
				map[string]any{"tool": "search_documents", "reason": "is damage mentioned anywhere", "query": "damaged"}}})
		},
		func(p string) string {
			diff := idIn(p, "The difference between the two figures")
			money := idIn(p, "comes to at the invoice's own unit price")
			remark := idIn(p, "remarks: Counted at offloading")
			search := idIn(p, "searched all")
			return js(map[string]any{"action": "finish", "report": map[string]any{
				"summary": "The program found a difference of {" + diff + "} between invoiced and received.",
				"claims": []any{
					map[string]any{"classification": "established_fact", "text": "The difference is {" + diff + "}, worth {" + money + "} at the invoice price.", "fact_ids": []string{diff, money}},
					map[string]any{"classification": "established_fact", "text": `The receiving report's only remark is "Counted at offloading by the store keeper".`, "fact_ids": []string{remark}},
					map[string]any{"classification": "evidence_gap", "text": "No page mentions damage or rejection.", "fact_ids": []string{search}},
				}}})
		},
	}}
}

type seeded struct {
	router    http.Handler
	st        *store.Store
	projectID string
	discID    string
	docIDs    map[string]string
}

func seed(t *testing.T, model llm.Generator, daily int) *seeded {
	t.Helper()
	pool := store.OpenTestPool(t)
	s := store.New(pool)
	ctx := context.Background()
	p, err := s.CreateProject(ctx, "E2E", "")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		desc, qty, price, excerpt string
	}
	docs := []struct {
		key, file, typ, ref string
		fields              map[string]string
		item                row
		page                string
	}{
		{"po", "01-po.pdf", "purchase_order", "PO-E2E", map[string]string{}, row{"12mm rebar, 12m", "100.0000", "9500.0000", "1  12mm rebar, 12m   100  lengths  9,500.00"},
			"PURCHASE ORDER\nOrder no PO-E2E\n1  12mm rebar, 12m   100  lengths  9,500.00"},
		{"dn", "02-dn.pdf", "delivery_note", "DN-E2E", map[string]string{"po_reference": "PO-E2E"}, row{"12mm rebar, 12m", "100.0000", "", "1  12mm rebar, 12m   100  lengths"},
			"DELIVERY NOTE\nDN-E2E  Order PO-E2E\n1  12mm rebar, 12m   100  lengths"},
		{"grn", "03-grn.pdf", "receiving_report", "GRN-E2E", map[string]string{"po_reference": "PO-E2E", "delivery_note_reference": "DN-E2E", "remarks": "Counted at offloading by the store keeper."},
			row{"12mm rebar, 12m", "92.0000", "", "1  12mm rebar, 12m    92  lengths"},
			"RECEIVING REPORT\nGRN-E2E  Order PO-E2E  Delivery DN-E2E\n1  12mm rebar, 12m    92  lengths\nRemarks   Counted at offloading   by the store keeper."},
		{"inv", "04-inv.pdf", "invoice", "INV-E2E", map[string]string{"po_reference": "PO-E2E"}, row{"12mm rebar, 12m", "100.0000", "9500.0000", "1  12mm rebar, 12m   100  lengths   9,500.00"},
			"INVOICE\nINV-E2E  Order PO-E2E\n1  12mm rebar, 12m   100  lengths   9,500.00"},
	}
	ids := map[string]string{}
	for i, d := range docs {
		doc, err := s.AddDocument(ctx, store.NewDocument{ProjectID: p.ID, OriginalFilename: d.file, StoredName: fmt.Sprintf("e2e-%d.pdf", i), SHA256: fmt.Sprintf("%064d", i+1), SizeBytes: 100, MimeType: "application/pdf"})
		if err != nil {
			t.Fatal(err)
		}
		ids[d.key] = doc.ID
		if _, err := s.SaveDocumentText(ctx, doc.ID, []string{d.page}); err != nil {
			t.Fatal(err)
		}
		fields := []store.NewField{
			{Name: "reference", Value: d.ref, Page: 1, Excerpt: d.ref},
			{Name: "supplier_name", Value: "Okafor Steel Ltd", Page: 1, Excerpt: "Okafor"},
			{Name: "project", Value: "Lekki Phase 2", Page: 1, Excerpt: "Lekki"},
		}
		for _, name := range []string{"po_reference", "delivery_note_reference", "remarks"} {
			if v, ok := d.fields[name]; ok {
				ex := v
				if name == "remarks" {
					ex = "Remarks   Counted at offloading   by the store keeper."
				}
				fields = append(fields, store.NewField{Name: name, Value: v, Page: 1, Excerpt: ex})
			}
		}
		if d.key == "po" {
			fields = fields[:len(fields)]
		}
		item := store.NewItem{Description: d.item.desc, Unit: "lengths", Quantity: d.item.qty, UnitPrice: d.item.price, RawQuantity: strings.TrimSuffix(d.item.qty, ".0000"), Page: 1, Excerpt: d.item.excerpt}
		if _, err := s.SaveExtraction(ctx, doc.ID, store.NewExtraction{Provider: "fake", Model: "fake", PromptVersion: "v4", DocType: d.typ, DocTypePage: 1, DocTypeQuote: strings.Split(d.page, "\n")[0], Fields: fields, Items: []store.NewItem{item}}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.VerifyDocument(ctx, p.ID, doc.ID); err != nil {
			t.Fatal(err)
		}
	}
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	deps := httpapi.Deps{Projects: s, Documents: s, Files: local, Matches: s, Discrepancies: s, Investigations: s, Database: nil,
		Now: func() time.Time { return time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC) }}
	if model != nil {
		deps.Investigator = &httpapi.Investigator{Generator: model, Config: agent.Config{MaxCalls: 6, Timeout: 20 * time.Second}, DailyCalls: daily}
	}
	e := &seeded{router: httpapi.NewRouter(deps), st: s, projectID: p.ID, docIDs: ids}
	rec := e.do("GET", "/reconciliation", "")
	var v struct {
		Purchases []struct {
			Findings []struct {
				DiscrepancyID string `json:"discrepancyId"`
				Kind          string `json:"kind"`
			} `json:"findings"`
		} `json:"purchases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Purchases) != 1 || len(v.Purchases[0].Findings) != 1 || v.Purchases[0].Findings[0].Kind != "quantity_mismatch" {
		t.Fatalf("the seeded scenario should give exactly one finding: %d %s", rec.Code, rec.Body)
	}
	e.discID = v.Purchases[0].Findings[0].DiscrepancyID
	return e
}

func (e *seeded) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/projects/"+e.projectID+path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *seeded) wait(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var v map[string]any
		rec := e.do("GET", "/investigations/"+id, "")
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if v["status"] != "running" {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("never finished")
	return nil
}

func TestAnInvestigationRunsEndToEndOnTheRealDatabase(t *testing.T) {
	e := seed(t, usualRun(), 10)
	rec := e.do("POST", "/discrepancies/"+e.discID+"/investigations", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var started struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	done := e.wait(t, started.ID)
	if done["status"] != "completed" || done["callsUsed"].(float64) != 3 || done["model"] != "scripted" || done["outOfDate"] != false {
		t.Fatalf("done = %v", done)
	}

	var rep agent.Report
	b, _ := json.Marshal(done["report"])
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Removed) != 0 || len(rep.Claims) != 3 {
		t.Fatalf("report = %+v", rep)
	}
	if !strings.Contains(rep.Summary, "difference of 8 lengths") || rep.Exposure == nil || rep.Exposure.Amount != "76000" {
		t.Errorf("summary %q exposure %+v", rep.Summary, rep.Exposure)
	}
	if rep.Claims[0].Text != "The difference is 8 lengths, worth 76,000 at the invoice price." {
		t.Errorf("claim = %q", rep.Claims[0].Text)
	}
	q := rep.Claims[1].Sources[0]
	if q.Filename != "03-grn.pdf" || q.Page != 1 || q.DocumentID != e.docIDs["grn"] || !strings.Contains(q.Quote, "Counted at offloading") {
		t.Errorf("remark source = %+v", q)
	}
	if !strings.Contains(rep.Claims[2].Sources[0].Text, "no page matches") {
		t.Errorf("gap source = %+v", rep.Claims[2].Sources)
	}

	// Stored and listed, current.
	rec = e.do("GET", "/discrepancies/"+e.discID+"/investigations", "")
	var l struct {
		Investigations []struct {
			ID        string
			OutOfDate bool
			Status    string
		}
		CanStart bool
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &l)
	if len(l.Investigations) != 1 || l.Investigations[0].OutOfDate || !l.CanStart {
		t.Errorf("list = %s", rec.Body)
	}

	// A person's decision does not make it stale; a correction to the data does.
	if rec := e.do("PUT", "/discrepancies/"+e.discID+"/status", `{"status":"under_investigation","note":"asked"}`); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.do("GET", "/investigations/"+started.ID, ""); strings.Contains(rec.Body.String(), `"outOfDate":true`) {
		t.Error("a status change made it stale")
	}
	if err := e.st.SetField(context.Background(), e.projectID, e.docIDs["grn"], "remarks", "Counted twice", ""); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("GET", "/investigations/"+started.ID, ""); !strings.Contains(rec.Body.String(), `"outOfDate":true`) {
		t.Errorf("a corrected document must make it stale: %s", rec.Body)
	}

	// The agent changed nothing: the finding has only the person's own history.
	d, events, err := e.st.GetDiscrepancy(context.Background(), e.projectID, e.discID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.EventType != "detected" && ev.EventType != "status_changed" && ev.EventType != "data_changed" && ev.EventType != "found_again" && ev.EventType != "no_longer_found" {
			t.Errorf("an unexpected event written by an investigation: %+v", ev)
		}
	}
	_ = d
}

func TestWhatTheModelWasShownCameFromTheDatabase(t *testing.T) {
	m := usualRun()
	e := seed(t, m, 10)
	rec := e.do("POST", "/discrepancies/"+e.discID+"/investigations", "")
	var started struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	e.wait(t, started.ID)
	p := m.prompts[2]
	for _, want := range []string{"value: 8 lengths", "value: 76000", "remarks: Counted at offloading by the store keeper.", "[document, 03-grn.pdf page 1]",
		`searched all 4 pages of the project's 4 documents for "damaged": no page matches`, "Total received for 12mm rebar, 12m", "value: 92 lengths"} {
		if !strings.Contains(p, want) {
			t.Errorf("the model was not shown %q:\n%s", want, p)
		}
	}
}

// A restart while the model is thinking must leave the investigation interrupted, not overwritten by the
// run that was cut off.
func TestARestartMidRunLeavesItInterruptedForGood(t *testing.T) {
	m := usualRun()
	m.gate = make(chan struct{})
	e := seed(t, m, 10)
	rec := e.do("POST", "/discrepancies/"+e.discID+"/investigations", "")
	var started struct{ ID string }
	_ = json.Unmarshal(rec.Body.Bytes(), &started)

	if n, err := e.st.InterruptRunningInvestigations(context.Background()); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	close(m.gate) // the cut-off run carries on and finishes
	time.Sleep(500 * time.Millisecond)
	got := e.do("GET", "/investigations/"+started.ID, "").Body.String()
	if !strings.Contains(got, `"status":"interrupted"`) || strings.Contains(got, `"status":"completed"`) {
		t.Errorf("the finished run overwrote the interruption: %s", got)
	}
	// And the next one can start.
	m2 := e.do("POST", "/discrepancies/"+e.discID+"/investigations", "")
	if m2.Code != http.StatusAccepted && m2.Code != http.StatusTooManyRequests {
		t.Errorf("%d %s", m2.Code, m2.Body)
	}
}

func TestTheDailyCapStopsAFurtherInvestigationBeforeAnyModelCall(t *testing.T) {
	m := usualRun()
	e := seed(t, m, 8) // room for one run of six, not two
	first := e.do("POST", "/discrepancies/"+e.discID+"/investigations", "")
	var started struct{ ID string }
	_ = json.Unmarshal(first.Body.Bytes(), &started)
	e.wait(t, started.ID)
	calls := len(m.prompts)
	rec := e.do("POST", "/discrepancies/"+e.discID+"/investigations", "")
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "24 hours") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if len(m.prompts) != calls {
		t.Error("a refused start must not call the model")
	}
}
