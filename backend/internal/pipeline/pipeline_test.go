package pipeline

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"siteledger/internal/extract"
	"siteledger/internal/llm"
	"siteledger/internal/store"
)

type fakeStore struct {
	mu         sync.Mutex
	pages      []store.Page
	pagesErr   error
	statuses   []string // "status:message" in the order set
	saved      []store.NewExtraction
	saveErr    error
	failures   []string // technical errors recorded
	failMsgs   []string
	processing []store.Document
}

func (f *fakeStore) ListPages(context.Context, string, string) ([]store.Page, error) {
	return f.pages, f.pagesErr
}

func (f *fakeStore) SetDocumentStatus(_ context.Context, id, status, message string) (store.Document, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, status+":"+message)
	return store.Document{ID: id, Status: status, StatusMessage: message}, nil
}

func (f *fakeStore) SaveExtraction(_ context.Context, id string, n store.NewExtraction) (store.Document, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return store.Document{}, f.saveErr
	}
	f.saved = append(f.saved, n)
	return store.Document{ID: id, Status: "ready_for_review"}, nil
}

func (f *fakeStore) RecordExtractionFailure(_ context.Context, id, _, _, _, technical, message string) (store.Document, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures = append(f.failures, technical)
	f.failMsgs = append(f.failMsgs, message)
	return store.Document{ID: id, Status: "failed", StatusMessage: message}, nil
}

func (f *fakeStore) ListDocumentsByStatus(context.Context, string) ([]store.Document, error) {
	return f.processing, nil
}

type fakeModel struct {
	answer string
	err    error
	calls  int
}

func (f *fakeModel) GenerateJSON(context.Context, llm.Request) (llm.Response, error) {
	f.calls++
	return llm.Response{Text: f.answer, Model: "fake-model"}, f.err
}

const page = "INVOICE\nInvoice no. INV-1\n1  Y12 bars, 12m   100  pcs"

const goodJSON = `{"doc_type":"invoice","doc_type_evidence":{"page":1,"quote":"INVOICE"},
"fields":[{"name":"reference","value":"INV-1","page":1,"quote":"Invoice no. INV-1"}],
"line_items":[{"description":"Y12 bars, 12m","quantity":"100","unit":"pcs","page":1,"quote":"1 Y12 bars, 12m 100 pcs"}]}`

func newWorker(st *fakeStore, m *fakeModel) *Worker {
	st.pages = []store.Page{{PageNumber: 1, Text: page}}
	return NewWorker(st, m, "gemini", "configured-model", 0)
}

func TestASuccessfulReadingIsSaved(t *testing.T) {
	st, m := &fakeStore{}, &fakeModel{answer: goodJSON}
	w := newWorker(st, m)

	doc, err := w.Enqueue(context.Background(), "p1", "d1")
	if err != nil || doc.Status != "processing" {
		t.Fatalf("Enqueue = %+v, %v", doc, err)
	}
	w.process(context.Background(), <-w.queue)

	if len(st.saved) != 1 || len(st.failures) != 0 {
		t.Fatalf("saved %d, failures %v", len(st.saved), st.failures)
	}
	got := st.saved[0]
	if got.DocType != "invoice" || got.Provider != "gemini" || got.Model != "fake-model" || got.PromptVersion == "" {
		t.Errorf("saved = %+v", got)
	}
	if len(got.Fields) != 1 || got.Fields[0].Excerpt != "Invoice no. INV-1" || got.Fields[0].Page != 1 {
		t.Errorf("fields = %+v", got.Fields)
	}
	if len(got.Items) != 1 || got.Items[0].Quantity != "100.0000" || got.Items[0].RawQuantity != "100" {
		t.Errorf("items = %+v", got.Items)
	}
	if got.RawResponse == "" {
		t.Error("the model's raw answer must be saved")
	}
}

func TestFailuresAreRecordedWithWordsForPeople(t *testing.T) {
	cases := map[string]struct {
		model *fakeModel
		want  string
	}{
		"busy":        {&fakeModel{err: llm.ErrBusy}, "busy"},
		"cut off":     {&fakeModel{err: llm.ErrTruncated}, "could not read this document reliably"},
		"bad json":    {&fakeModel{answer: "not json"}, "could not read this document reliably"},
		"other error": {&fakeModel{err: errors.New("HTTP 400: API key not valid")}, "could not be read just now"},
	}
	for label, c := range cases {
		st := &fakeStore{}
		w := newWorker(st, c.model)
		w.process(context.Background(), job{"p1", "d1"})
		if len(st.failMsgs) != 1 || !strings.Contains(st.failMsgs[0], c.want) {
			t.Errorf("%s: message = %v, want it to contain %q", label, st.failMsgs, c.want)
		}
		if strings.Contains(st.failMsgs[0], "API key") || strings.Contains(st.failMsgs[0], "HTTP") {
			t.Errorf("%s: technical text reached the person: %q", label, st.failMsgs[0])
		}
		if len(st.saved) != 0 {
			t.Errorf("%s: something was saved", label)
		}
	}
}

func TestNoPageTextIsAFailureNotACrash(t *testing.T) {
	st, m := &fakeStore{}, &fakeModel{answer: goodJSON}
	w := newWorker(st, m)
	st.pages = nil
	w.process(context.Background(), job{"p1", "d1"})
	if len(st.failures) != 1 || m.calls != 0 {
		t.Errorf("failures %v, model calls %d; the model must not be called without text", st.failures, m.calls)
	}
}

func TestAPersonsEditsAreNotOverwritten(t *testing.T) {
	st, m := &fakeStore{saveErr: store.ErrEdited}, &fakeModel{answer: goodJSON}
	w := newWorker(st, m)
	w.process(context.Background(), job{"p1", "d1"})
	if len(st.failures) != 0 {
		t.Errorf("kept edits are not a failure: %v", st.failures)
	}
	if len(st.statuses) != 1 || !strings.HasPrefix(st.statuses[0], "ready_for_review:") || !strings.Contains(st.statuses[0], "kept") {
		t.Errorf("statuses = %v", st.statuses)
	}
}

func TestShuttingDownLeavesTheDocumentToBeResumed(t *testing.T) {
	st := &fakeStore{}
	m := &fakeModel{err: context.Canceled}
	w := newWorker(st, m)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.process(ctx, job{"p1", "d1"})
	if len(st.failures) != 0 {
		t.Errorf("a shutdown must not mark documents failed: %v", st.failures)
	}
}

func TestAFullQueueIsReportedAndTheDocumentIsNotLeftProcessing(t *testing.T) {
	st := &fakeStore{}
	w := newWorker(st, &fakeModel{})
	w.queue = make(chan job, 1)
	if _, err := w.Enqueue(context.Background(), "p", "d1"); err != nil {
		t.Fatal(err)
	}
	doc, err := w.Enqueue(context.Background(), "p", "d2")
	if !errors.Is(err, ErrQueueFull) || doc.Status != "failed" {
		t.Errorf("doc = %+v, err = %v; want a failed document and ErrQueueFull", doc, err)
	}
}

func TestResumeQueuesInterruptedDocuments(t *testing.T) {
	st := &fakeStore{processing: []store.Document{{ID: "d1", ProjectID: "p"}, {ID: "d2", ProjectID: "p"}}}
	w := newWorker(st, &fakeModel{})
	w.Resume(context.Background())
	if len(w.queue) != 2 {
		t.Errorf("queue has %d, want 2", len(w.queue))
	}
}

func TestRunWorksThroughTheQueueAndStopsWhenCancelled(t *testing.T) {
	st, m := &fakeStore{}, &fakeModel{answer: goodJSON}
	w := newWorker(st, m)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()

	for _, id := range []string{"d1", "d2", "d3"} {
		if _, err := w.Enqueue(context.Background(), "p", id); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st.mu.Lock()
		n := len(st.saved)
		st.mu.Unlock()
		if n == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancellation")
	}
	if len(st.saved) != 3 {
		t.Errorf("saved %d documents, want 3", len(st.saved))
	}
}

// A row's own purchase order number, accepted by the extractor, must reach what is stored.
func TestARowsPurchaseOrderIsPassedToTheStore(t *testing.T) {
	r := extract.Result{Items: []extract.Item{
		{Description: "Cement", POReference: "PO-101", Quantity: "100.0000"},
		{Description: "Sand", Quantity: "5.0000"},
	}}
	n := toNewExtraction(r, "gemini", "m")
	if len(n.Items) != 2 || n.Items[0].POReference != "PO-101" || n.Items[1].POReference != "" {
		t.Errorf("items = %+v", n.Items)
	}
}
