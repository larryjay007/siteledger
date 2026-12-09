package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// The functions here are what a person does while reviewing a document: correct a value,
// add or remove a row, choose the type, confirm the document.
//
// Two rules hold for all of them:
//   - A correction changes the current value but never erases what the model said. The model's
//     value stays in original_value (fields) or original (rows), and its whole answer stays in
//     the run's record.
//   - Any change to a document that was confirmed reopens it (status back to "ready_for_review"),
//     so a confirmed document always matches what a person last looked at.

// inTx runs fn in a transaction after checking that the document belongs to the project, and
// reopens a confirmed document. The check makes it impossible to change a document through
// the wrong project.
func (s *Store) inTx(ctx context.Context, projectID, documentID string, reopen bool, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("starting a change: %w", err)
	}
	defer tx.Rollback(ctx)

	var one int
	err = tx.QueryRow(ctx,
		"SELECT 1 FROM documents WHERE id = $1::uuid AND project_id = $2::uuid FOR UPDATE", documentID, projectID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("checking the document: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if reopen {
		if _, err := tx.Exec(ctx,
			"UPDATE documents SET status = 'ready_for_review' WHERE id = $1::uuid AND status = 'verified'", documentID); err != nil {
			return fmt.Errorf("reopening the document: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// SetField sets a header value by hand. A value the model had read becomes "user_corrected"
// and keeps the model's text; a field the model had not found becomes "manual".
func (s *Store) SetField(ctx context.Context, projectID, documentID, name, value, normalized string) error {
	return s.inTx(ctx, projectID, documentID, true, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO document_fields (document_id, field_name, value, normalized, source, verified)
			VALUES ($1::uuid, $2, $3, $4, 'manual', false)
			ON CONFLICT (document_id, field_name) DO UPDATE SET
				value = EXCLUDED.value,
				normalized = EXCLUDED.normalized,
				source = CASE WHEN document_fields.original_value IS NULL THEN 'manual' ELSE 'user_corrected' END,
				verified = false,
				updated_at = now()`,
			documentID, name, value, normalized)
		if err != nil {
			return fmt.Errorf("saving the value: %w", err)
		}
		return nil
	})
}

// ClearField removes a header value (for example one the model got wrong). The model's answer
// is still in the run's record.
func (s *Store) ClearField(ctx context.Context, projectID, documentID, name string) error {
	return s.inTx(ctx, projectID, documentID, true, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM document_fields WHERE document_id = $1::uuid AND field_name = $2", documentID, name)
		return err
	})
}

// LineItemEdit is a row as a person wants it. Quantity, UnitPrice and Total are exact decimals
// already checked by the caller, or "" for none; the Raw values are what was typed.
type LineItemEdit struct {
	Description, Specification, Unit string
	POReference                      string
	Quantity, UnitPrice, Total       string
	RawQuantity, RawUnitPrice        string
	RawTotal                         string
}

// UpdateLineItem replaces a row's values with a person's. The model's first reading of the
// row stays in original.
func (s *Store) UpdateLineItem(ctx context.Context, projectID, documentID, itemID string, e LineItemEdit) error {
	return s.inTx(ctx, projectID, documentID, true, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE line_items SET
				description = $3, specification = $4, unit = $5,
				quantity = $6::numeric, unit_price = $7::numeric, total = $8::numeric,
				raw_quantity = $9, raw_unit_price = $10, raw_total = $11, po_reference = $12,
				source = CASE WHEN original IS NULL THEN 'manual' ELSE 'user_corrected' END,
				verified = false, updated_at = now()
			WHERE document_id = $1::uuid AND id = $2::uuid`,
			documentID, itemID, e.Description, e.Specification, e.Unit,
			nullIf(e.Quantity), nullIf(e.UnitPrice), nullIf(e.Total), e.RawQuantity, e.RawUnitPrice, e.RawTotal, e.POReference)
		if isInvalidText(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("saving the row: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// AddLineItem adds a row a person typed in, after the existing rows.
func (s *Store) AddLineItem(ctx context.Context, projectID, documentID string, e LineItemEdit) error {
	return s.inTx(ctx, projectID, documentID, true, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO line_items (document_id, line_number, description, specification, unit, quantity, unit_price, total,
				raw_quantity, raw_unit_price, raw_total, source, po_reference)
			VALUES ($1::uuid,
				(SELECT COALESCE(MAX(line_number), 0) + 1 FROM line_items WHERE document_id = $1::uuid),
				$2, $3, $4, $5::numeric, $6::numeric, $7::numeric, $8, $9, $10, 'manual', $11)`,
			documentID, e.Description, e.Specification, e.Unit,
			nullIf(e.Quantity), nullIf(e.UnitPrice), nullIf(e.Total), e.RawQuantity, e.RawUnitPrice, e.RawTotal, e.POReference)
		if err != nil {
			return fmt.Errorf("adding the row: %w", err)
		}
		return nil
	})
}

// DeleteLineItem removes a row, for example one that is not a material row at all.
func (s *Store) DeleteLineItem(ctx context.Context, projectID, documentID, itemID string) error {
	return s.inTx(ctx, projectID, documentID, true, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "DELETE FROM line_items WHERE document_id = $1::uuid AND id = $2::uuid", documentID, itemID)
		if isInvalidText(err) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("removing the row: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// SetDocumentType records the type a person chose.
func (s *Store) SetDocumentType(ctx context.Context, projectID, documentID, docType string) error {
	return s.inTx(ctx, projectID, documentID, true, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx,
			"UPDATE documents SET doc_type = $2, doc_type_source = 'user', doc_type_confidence = NULL WHERE id = $1::uuid",
			documentID, docType)
		if err != nil {
			return fmt.Errorf("saving the type: %w", err)
		}
		return nil
	})
}

// ErrNeedsType means a document cannot be confirmed until its type is known.
var ErrNeedsType = errors.New("document type is not set")

// VerifyDocument confirms a document: every value and row is marked verified and the document
// becomes "verified". Only confirmed documents are used by reconciliation.
func (s *Store) VerifyDocument(ctx context.Context, projectID, documentID string) (Document, error) {
	var out Document
	err := s.inTx(ctx, projectID, documentID, false, func(tx pgx.Tx) error {
		var docType *string
		if err := tx.QueryRow(ctx, "SELECT doc_type FROM documents WHERE id = $1::uuid", documentID).Scan(&docType); err != nil {
			return fmt.Errorf("reading the type: %w", err)
		}
		if docType == nil || *docType == "unknown" {
			return ErrNeedsType
		}
		for _, table := range []string{"document_fields", "line_items"} {
			if _, err := tx.Exec(ctx, "UPDATE "+table+" SET verified = true WHERE document_id = $1::uuid", documentID); err != nil {
				return fmt.Errorf("confirming values: %w", err)
			}
		}
		d, err := scanDocument(tx.QueryRow(ctx,
			"UPDATE documents SET status = 'verified', status_message = '' WHERE id = $1::uuid RETURNING "+documentColumns, documentID))
		if err != nil {
			return fmt.Errorf("confirming the document: %w", err)
		}
		out = d
		return nil
	})
	return out, err
}
