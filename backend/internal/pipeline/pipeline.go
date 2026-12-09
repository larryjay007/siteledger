// Package pipeline runs the slow part of handling a document in the background: asking the
// model to read it, checking the answer and saving the result.
//
// Why a queue and a single worker: the model service limits how many requests per minute a
// free account may send. Reading documents one at a time, with a pause between them, stays
// inside that limit, so uploading a folder of twenty files does not make most of them fail.
package pipeline

import (
	"context"
	"errors"
	"log"
	"time"

	"siteledger/internal/extract"
	"siteledger/internal/llm"
	"siteledger/internal/store"
)

// Store is what the worker needs from the database layer.
type Store interface {
	ListPages(ctx context.Context, projectID, documentID string) ([]store.Page, error)
	SetDocumentStatus(ctx context.Context, id, status, message string) (store.Document, error)
	SaveExtraction(ctx context.Context, documentID string, n store.NewExtraction) (store.Document, error)
	RecordExtractionFailure(ctx context.Context, documentID, provider, model, promptVersion, technical, message string) (store.Document, error)
	ListDocumentsByStatus(ctx context.Context, status string) ([]store.Document, error)
}

// ErrQueueFull means too many documents are waiting. The caller reports it as "try again".
var ErrQueueFull = errors.New("too many documents are waiting to be read")

// What a person is told when reading fails. Each says what they can do next.
const (
	msgBusy    = "The reading service is busy right now. Try reading this document again in a minute."
	msgUnclear = "The reading service could not read this document reliably. You can enter its values by hand."
	msgOther   = "This document could not be read just now. Try again, or enter its values by hand."
	msgKept    = "Values you changed were kept. The new reading was not applied."
)

type job struct{ projectID, documentID string }

// Worker reads documents one at a time.
type Worker struct {
	Store    Store
	Model    llm.Generator
	Provider string // for the record, e.g. "gemini"
	Name     string // the model name, for the record
	// Interval is the pause between two model calls. Zero means none (tests).
	Interval time.Duration
	// Timeout caps one document's reading.
	Timeout time.Duration

	queue chan job
}

// NewWorker makes a worker with room for 256 waiting documents.
func NewWorker(st Store, model llm.Generator, provider, name string, interval time.Duration) *Worker {
	return &Worker{
		Store: st, Model: model, Provider: provider, Name: name,
		Interval: interval, Timeout: 3 * time.Minute,
		queue: make(chan job, 256),
	}
}

// Enqueue marks the document as being read and puts it in the queue. It returns the document
// as updated. Reading happens later, in Run.
func (w *Worker) Enqueue(ctx context.Context, projectID, documentID string) (store.Document, error) {
	doc, err := w.Store.SetDocumentStatus(ctx, documentID, "processing", "")
	if err != nil {
		return store.Document{}, err
	}
	select {
	case w.queue <- job{projectID, documentID}:
		return doc, nil
	default:
		// Undo the status, so the document is not stuck "being read" with nothing reading it.
		if d, e := w.Store.SetDocumentStatus(ctx, documentID, "failed", msgBusy); e == nil {
			doc = d
		}
		return doc, ErrQueueFull
	}
}

// Resume queues every document a restart left in the "processing" state.
func (w *Worker) Resume(ctx context.Context) {
	docs, err := w.Store.ListDocumentsByStatus(ctx, "processing")
	if err != nil {
		log.Printf("looking for interrupted documents: %v", err)
		return
	}
	for _, d := range docs {
		select {
		case w.queue <- job{d.ProjectID, d.ID}:
		default:
			log.Printf("the queue is full; document %s will stay interrupted", d.ID)
		}
	}
	if len(docs) > 0 {
		log.Printf("resuming %d interrupted document(s)", len(docs))
	}
}

// Run reads queued documents until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-w.queue:
			w.process(ctx, j)
			if w.Interval > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(w.Interval):
				}
			}
		}
	}
}

func (w *Worker) process(parent context.Context, j job) {
	timeout := w.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	pageRows, err := w.Store.ListPages(ctx, j.projectID, j.documentID)
	if err != nil || len(pageRows) == 0 {
		log.Printf("reading document %s: no page text (%v)", j.documentID, err)
		w.fail(j, "no page text", msgOther)
		return
	}
	pages := make([]string, len(pageRows))
	for i, p := range pageRows {
		pages[i] = p.Text
	}

	res, err := extract.Run(ctx, w.Model, pages)
	if err != nil {
		if parent.Err() != nil {
			// The server is shutting down. Leave the document "processing"; it is resumed at the next start.
			return
		}
		log.Printf("reading document %s: %v", j.documentID, err)
		w.fail(j, err.Error(), messageFor(err))
		return
	}

	_, err = w.Store.SaveExtraction(ctx, j.documentID, toNewExtraction(res, w.Provider, w.Name))
	switch {
	case errors.Is(err, store.ErrEdited):
		if _, e := w.Store.SetDocumentStatus(ctx, j.documentID, "ready_for_review", msgKept); e != nil {
			log.Printf("restoring document %s: %v", j.documentID, e)
		}
	case err != nil:
		log.Printf("saving the reading of document %s: %v", j.documentID, err)
		w.fail(j, err.Error(), msgOther)
	}
}

func (w *Worker) fail(j job, technical, message string) {
	// A fresh context: the reading's own may have run out of time, and the failure must still be recorded.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := w.Store.RecordExtractionFailure(ctx, j.documentID, w.Provider, w.Name, extract.PromptVersion, technical, message); err != nil {
		log.Printf("recording the failure of document %s: %v", j.documentID, err)
	}
}

// messageFor turns an error into words for a person. The technical text stays in the log and
// in the run's record.
func messageFor(err error) string {
	switch {
	case errors.Is(err, llm.ErrBusy):
		return msgBusy
	case errors.Is(err, llm.ErrRefused), errors.Is(err, llm.ErrTruncated),
		errors.Is(err, llm.ErrBadAnswer), errors.Is(err, extract.ErrInvalidAnswer):
		return msgUnclear
	default:
		return msgOther
	}
}

func toNewExtraction(r extract.Result, provider, model string) store.NewExtraction {
	n := store.NewExtraction{
		Provider: provider, Model: firstNonEmpty(r.Model, model), PromptVersion: extract.PromptVersion,
		RawResponse: r.Raw, Warnings: r.Warnings,
		DocType: r.DocType, DocTypeQuote: r.DocTypeQuote, DocTypePage: r.DocTypePage,
	}
	for _, f := range r.Fields {
		n.Fields = append(n.Fields, store.NewField{Name: f.Name, Value: f.Value, Normalized: f.Normalized, Page: f.Page, Excerpt: f.Quote})
	}
	for _, it := range r.Items {
		n.Items = append(n.Items, store.NewItem{
			Description: it.Description, Specification: it.Specification, Unit: it.Unit, POReference: it.POReference,
			Quantity: it.Quantity, UnitPrice: it.UnitPrice, Total: it.Total,
			RawQuantity: it.RawQuantity, RawUnitPrice: it.RawUnitPrice, RawTotal: it.RawTotal,
			Page: it.Page, Excerpt: it.Quote,
		})
	}
	return n
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
