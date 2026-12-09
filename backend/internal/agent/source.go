// Package agent is SiteLedger's Investigator: one bounded, read-only agent that looks into a finding.
//
// The model chooses which tool to use next, and Go runs it. The model only ever sees labelled facts that
// Go built from stored records, and everything it reports is checked by Go before a person sees it (see
// validate.go). The model never calculates, never changes a record and never decides anything.
//
// This package knows nothing about HTTP or the database. It reads the project through the small Source
// interface below, which the server implements over the real stores and the tests implement in memory.
package agent

import (
	"context"
	"errors"
	"time"
)

// ErrOutOfScope means a tool asked for something that is not in the project being investigated. The model
// can name any id it likes; a Source must refuse one that does not belong to the project.
var ErrOutOfScope = errors.New("that is not part of this project")

// Source is everything the agent may read, already bound to one project and one finding. There is no
// method that writes, and no method takes a project or finding id: the binding is fixed by whoever builds
// the Source, so nothing the model says can point it at another project.
type Source interface {
	// Finding is the finding being investigated, with the program's own figures.
	Finding(ctx context.Context) (FindingInfo, error)
	// Purchase is the purchase the finding belongs to.
	Purchase(ctx context.Context) (PurchaseInfo, error)
	// Document is one document of the project. A document of another project is ErrOutOfScope.
	Document(ctx context.Context, documentID string) (DocumentInfo, error)
	// Page is the stored text of one page of one document of the project. ErrOutOfScope when the document
	// is not the project's, ErrNoPage when the page does not exist.
	Page(ctx context.Context, documentID string, page int) (PageText, error)
	// Pages is every stored page of every document of the project, for searching.
	Pages(ctx context.Context) ([]PageText, error)
	// History is what people and earlier investigations have recorded about the finding.
	History(ctx context.Context) (HistoryInfo, error)
}

// ErrNoPage means the document has no such page.
var ErrNoPage = errors.New("that page does not exist")

// Decimals travel as exact text ("92", "9500.50"), as everywhere else in SiteLedger.

// EvidenceRef is one place a figure was read from.
type EvidenceRef struct {
	DocumentID string
	Filename   string
	DocType    string
	Page       int
	Excerpt    string
	Field      string
	Value      string
}

// FindingInfo is the finding as the reconciliation engine produced it.
type FindingInfo struct {
	ID            string
	Kind          string
	Priority      string
	Status        string
	Summary       string
	Material      string
	Unit          string
	Expected      string
	Actual        string
	Difference    string
	PurchaseLabel string
	Evidence      []EvidenceRef
	// AtStake is what the difference comes to at the invoice's own unit price, worked out by the program.
	// Nil when the invoices give no single price.
	AtStake *AtStakeInfo
}

// AtStakeInfo is the program's own money figure for a quantity difference.
type AtStakeInfo struct {
	Amount     string
	UnitPrice  string
	DocumentID string
	Filename   string
	Page       int
}

// DocRef names one document of a purchase.
type DocRef struct {
	ID        string
	Filename  string
	Type      string
	Reference string
	Status    string
}

// RowTotals is one material's four totals, added up by the program. A nil total means no confirmed
// document of that kind shows the material.
type RowTotals struct {
	Material   string
	Unit       string
	Ordered    *string
	Dispatched *string
	Received   *string
	Invoiced   *string
}

// OutstandingInfo is a quantity still to be delivered.
type OutstandingInfo struct {
	Material  string
	Unit      string
	Quantity  string
	Scheduled *string
	Overdue   bool
}

// PurchaseInfo is one purchase as reconciled.
type PurchaseInfo struct {
	Label       string
	Complete    bool
	Documents   []DocRef
	Rows        []RowTotals
	Outstanding []OutstandingInfo
	Held        []string // plain sentences, one per document held out of the figures
	Questions   []string
}

// FieldInfo is one header value of a document.
type FieldInfo struct {
	Name          string
	Value         string
	Normalized    string
	Page          int
	Excerpt       string
	ByPerson      bool   // a person typed or corrected it
	OriginalValue string // what the model first read, when a person changed it
}

// RowInfo is one material row of a document.
type RowInfo struct {
	Line          int
	Description   string
	Specification string
	Unit          string
	Quantity      string
	UnitPrice     string
	Total         string
	Page          int
	Excerpt       string
	ByPerson      bool
}

// DocumentInfo is one document's confirmed content.
type DocumentInfo struct {
	DocRef
	Fields []FieldInfo
	Rows   []RowInfo
}

// PageText is the stored text of one page.
type PageText struct {
	DocumentID string
	Filename   string
	DocType    string
	Reference  string
	Page       int
	Text       string
}

// NoteInfo is one thing a person recorded about the finding.
type NoteInfo struct {
	Kind string // "note", "status" or "detected"
	Text string
	At   time.Time
}

// EarlierInfo is an earlier investigation of the finding. Its words are the model's, not evidence.
type EarlierInfo struct {
	ID      string
	Status  string
	Summary string
	At      time.Time
	Stale   bool
}

// HistoryInfo is what is already on record about the finding.
type HistoryInfo struct {
	Notes   []NoteInfo
	Earlier []EarlierInfo
}
