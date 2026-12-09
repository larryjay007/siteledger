package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrEdited means a person has already corrected or confirmed values in this document, so a
// new model run must not overwrite them.
var ErrEdited = errors.New("document has been edited by a person")

// Field is one header value of a document, as stored.
type Field struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Value         string  `json:"value"`
	OriginalValue *string `json:"originalValue"`
	Normalized    string  `json:"normalized"`
	Source        string  `json:"source"`
	Verified      bool    `json:"verified"`
	SourcePage    *int    `json:"sourcePage"`
	SourceExcerpt string  `json:"sourceExcerpt"`
}

// LineItem is one material row of a document, as stored. Quantities and money are decimal
// text ("92.0000"), or null when the document does not show them.
type LineItem struct {
	ID            string `json:"id"`
	LineNumber    int    `json:"lineNumber"`
	Description   string `json:"description"`
	Specification string `json:"specification"`
	Unit          string `json:"unit"`
	// POReference is the purchase order this row itself names ("" when it names none).
	POReference   string          `json:"poReference"`
	Quantity      *string         `json:"quantity"`
	UnitPrice     *string         `json:"unitPrice"`
	Total         *string         `json:"total"`
	Currency      string          `json:"currency"`
	RawQuantity   string          `json:"rawQuantity"`
	RawUnitPrice  string          `json:"rawUnitPrice"`
	RawTotal      string          `json:"rawTotal"`
	Source        string          `json:"source"`
	Verified      bool            `json:"verified"`
	SourcePage    *int            `json:"sourcePage"`
	SourceExcerpt string          `json:"sourceExcerpt"`
	Original      json.RawMessage `json:"original"`
}

// ExtractionRun describes one model run.
type ExtractionRun struct {
	ID            string    `json:"id"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	PromptVersion string    `json:"promptVersion"`
	Status        string    `json:"status"`
	Error         string    `json:"error"`
	Warnings      []string  `json:"warnings"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Extraction is everything read from one document, with the latest run that produced it.
type Extraction struct {
	Run    *ExtractionRun `json:"run"`
	Fields []Field        `json:"fields"`
	Items  []LineItem     `json:"lineItems"`
}

// NewField and NewItem are values accepted by the extraction checks, ready to store.
type NewField struct {
	Name, Value, Normalized, Excerpt string
	Page                             int
}

type NewItem struct {
	Description   string `json:"description"`
	Specification string `json:"specification"`
	Unit          string `json:"unit"`
	POReference   string `json:"poReference"`
	// Exact decimals such as "92.0000", or "" for none.
	Quantity     string `json:"quantity"`
	UnitPrice    string `json:"unitPrice"`
	Total        string `json:"total"`
	RawQuantity  string `json:"rawQuantity"`
	RawUnitPrice string `json:"rawUnitPrice"`
	RawTotal     string `json:"rawTotal"`
	Page         int    `json:"page"`
	Excerpt      string `json:"excerpt"`
}

// NewExtraction is a model run that passed the checks.
type NewExtraction struct {
	Provider, Model, PromptVersion string
	RawResponse                    string
	Warnings                       []string
	DocType                        string
	DocTypeQuote                   string
	DocTypePage                    int
	Fields                         []NewField
	Items                          []NewItem
}

func nullIf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullIfZero(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

// SaveExtraction stores a successful model run: the run itself, the fields and the rows, the
// document's type and its new status "ready_for_review". It is one transaction.
//
// A second run replaces the first run's values, but only while no person has touched them:
// a correction is never silently overwritten. Then it returns ErrEdited.
func (s *Store) SaveExtraction(ctx context.Context, documentID string, n NewExtraction) (Document, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Document{}, fmt.Errorf("starting to save an extraction: %w", err)
	}
	defer tx.Rollback(ctx)

	var edited bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM document_fields WHERE document_id = $1::uuid AND (source <> 'ai' OR verified))
		    OR EXISTS (SELECT 1 FROM line_items WHERE document_id = $1::uuid AND (source <> 'ai' OR verified))`,
		documentID).Scan(&edited); err != nil {
		if isInvalidText(err) {
			return Document{}, ErrNotFound
		}
		return Document{}, fmt.Errorf("checking for edits: %w", err)
	}
	if edited {
		return Document{}, ErrEdited
	}
	for _, table := range []string{"document_fields", "line_items"} {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE document_id = $1::uuid", documentID); err != nil {
			return Document{}, fmt.Errorf("clearing earlier values: %w", err)
		}
	}

	warnings, err := json.Marshal(nonNil(n.Warnings))
	if err != nil {
		return Document{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO extractions (document_id, provider, model, prompt_version, status, raw_response, warnings, doc_type_quote, doc_type_page)
		VALUES ($1::uuid, $2, $3, $4, 'ok', $5, $6, $7, $8)`,
		documentID, n.Provider, n.Model, n.PromptVersion, n.RawResponse, warnings, n.DocTypeQuote, nullIfZero(n.DocTypePage)); err != nil {
		if isForeignKeyViolation(err) {
			return Document{}, ErrNotFound
		}
		return Document{}, fmt.Errorf("recording the model run: %w", err)
	}

	for _, f := range n.Fields {
		if _, err := tx.Exec(ctx, `
			INSERT INTO document_fields (document_id, field_name, value, original_value, normalized, source, source_page, source_excerpt)
			VALUES ($1::uuid, $2, $3, $3, $4, 'ai', $5, $6)`,
			documentID, f.Name, f.Value, f.Normalized, nullIfZero(f.Page), f.Excerpt); err != nil {
			return Document{}, fmt.Errorf("saving field %s: %w", f.Name, err)
		}
	}
	for i, it := range n.Items {
		original, _ := json.Marshal(it)
		if _, err := tx.Exec(ctx, `
			INSERT INTO line_items (document_id, line_number, description, specification, unit, quantity, unit_price, total,
				raw_quantity, raw_unit_price, raw_total, source, source_page, source_excerpt, original, po_reference)
			VALUES ($1::uuid, $2, $3, $4, $5, $6::numeric, $7::numeric, $8::numeric, $9, $10, $11, 'ai', $12, $13, $14, $15)`,
			documentID, i+1, it.Description, it.Specification, it.Unit,
			nullIf(it.Quantity), nullIf(it.UnitPrice), nullIf(it.Total),
			it.RawQuantity, it.RawUnitPrice, it.RawTotal, nullIfZero(it.Page), it.Excerpt, original, it.POReference); err != nil {
			return Document{}, fmt.Errorf("saving row %d: %w", i+1, err)
		}
	}

	row := tx.QueryRow(ctx, `
		UPDATE documents SET doc_type = $2, doc_type_source = 'ai', status = 'ready_for_review', status_message = ''
		WHERE id = $1::uuid RETURNING `+documentColumns, documentID, n.DocType)
	d, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("updating the document: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, fmt.Errorf("saving the extraction: %w", err)
	}
	return d, nil
}

// RecordExtractionFailure records a model run that produced nothing usable, and marks the
// document as failed with a message for people. The technical error stays in the run's row.
func (s *Store) RecordExtractionFailure(ctx context.Context, documentID, provider, model, promptVersion, technical, message string) (Document, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Document{}, fmt.Errorf("starting to record a failure: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO extractions (document_id, provider, model, prompt_version, status, error)
		VALUES ($1::uuid, $2, $3, $4, 'failed', $5)`, documentID, provider, model, promptVersion, technical); err != nil {
		if isForeignKeyViolation(err) || isInvalidText(err) {
			return Document{}, ErrNotFound
		}
		return Document{}, fmt.Errorf("recording the failed run: %w", err)
	}
	row := tx.QueryRow(ctx,
		"UPDATE documents SET status = 'failed', status_message = $2 WHERE id = $1::uuid RETURNING "+documentColumns,
		documentID, message)
	d, err := scanDocument(row)
	if err != nil {
		return Document{}, fmt.Errorf("marking the document as failed: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, fmt.Errorf("recording the failure: %w", err)
	}
	return d, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// GetExtraction returns what has been read from a document: the latest successful run, the
// fields and the rows. The project id is part of the lookup.
func (s *Store) GetExtraction(ctx context.Context, projectID, documentID string) (Extraction, error) {
	if _, err := s.GetDocument(ctx, projectID, documentID); err != nil {
		return Extraction{}, err
	}
	out := Extraction{Fields: []Field{}, Items: []LineItem{}}

	var run ExtractionRun
	var warnings []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, provider, model, prompt_version, status, error, warnings, created_at
		FROM extractions WHERE document_id = $1::uuid ORDER BY created_at DESC, id LIMIT 1`, documentID).
		Scan(&run.ID, &run.Provider, &run.Model, &run.PromptVersion, &run.Status, &run.Error, &warnings, &run.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return Extraction{}, fmt.Errorf("reading the latest run: %w", err)
	default:
		if err := json.Unmarshal(warnings, &run.Warnings); err != nil || run.Warnings == nil {
			run.Warnings = []string{}
		}
		out.Run = &run
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id::text, field_name, value, original_value, normalized, source, verified, source_page, source_excerpt
		FROM document_fields WHERE document_id = $1::uuid ORDER BY field_name`, documentID)
	if err != nil {
		return Extraction{}, fmt.Errorf("reading fields: %w", err)
	}
	for rows.Next() {
		var f Field
		if err := rows.Scan(&f.ID, &f.Name, &f.Value, &f.OriginalValue, &f.Normalized, &f.Source, &f.Verified, &f.SourcePage, &f.SourceExcerpt); err != nil {
			rows.Close()
			return Extraction{}, fmt.Errorf("reading a field: %w", err)
		}
		out.Fields = append(out.Fields, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Extraction{}, fmt.Errorf("reading fields: %w", err)
	}

	rows, err = s.pool.Query(ctx, `
		SELECT id::text, line_number, description, specification, unit,
		       quantity::text, unit_price::text, total::text, currency,
		       raw_quantity, raw_unit_price, raw_total, source, verified, source_page, source_excerpt, original, po_reference
		FROM line_items WHERE document_id = $1::uuid ORDER BY line_number`, documentID)
	if err != nil {
		return Extraction{}, fmt.Errorf("reading rows: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var li LineItem
		if err := rows.Scan(&li.ID, &li.LineNumber, &li.Description, &li.Specification, &li.Unit,
			&li.Quantity, &li.UnitPrice, &li.Total, &li.Currency,
			&li.RawQuantity, &li.RawUnitPrice, &li.RawTotal, &li.Source, &li.Verified, &li.SourcePage, &li.SourceExcerpt, &li.Original, &li.POReference); err != nil {
			return Extraction{}, fmt.Errorf("reading a row: %w", err)
		}
		out.Items = append(out.Items, li)
	}
	if err := rows.Err(); err != nil {
		return Extraction{}, fmt.Errorf("reading rows: %w", err)
	}
	return out, nil
}
