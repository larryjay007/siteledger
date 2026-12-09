package store

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ErrNotCopyable means the project is not read-only. Only the shared demo can be copied: a copy of
// someone's working project is not something this service offers.
var ErrNotCopyable = errors.New("only a read-only project can be copied")

// newUUID makes a random (version 4) identifier. The copy's rows get their ids here, in one place,
// so every statement below can refer to the same old-to-new pairing.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("making an identifier: %w", err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// CopyProject makes an ordinary, editable project out of a read-only one, in one transaction:
// everything arrives or nothing does.
//
// What is copied is what a person would have by uploading, reading and reviewing the same files:
// the documents, the text of their pages, every model run, every header value and row (with the
// model's original reading next to any correction), and the decisions about which purchase a
// document belongs to. The findings are not copied. They are worked out from the documents each time
// they are read, and the copy starts with no decisions of its own.
//
// names maps each stored file name of the source to the name its copy was saved under: a document's
// stored name is unique, so the copy cannot share the original's file. The caller copies the bytes
// first and removes them again if this fails.
func (s *Store) CopyProject(ctx context.Context, sourceID, name, description string, names map[string]string) (Project, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Project{}, fmt.Errorf("starting a copy: %w", err)
	}
	defer tx.Rollback(ctx)

	var readOnly bool
	err = tx.QueryRow(ctx, "SELECT read_only FROM projects WHERE id = $1::uuid FOR SHARE", sourceID).Scan(&readOnly)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("checking the project to copy: %w", err)
	}
	if !readOnly {
		return Project{}, ErrNotCopyable
	}

	rows, err := tx.Query(ctx, "SELECT id::text, stored_name FROM documents WHERE project_id = $1::uuid ORDER BY uploaded_at, id", sourceID)
	if err != nil {
		return Project{}, fmt.Errorf("listing the documents to copy: %w", err)
	}
	type pair struct {
		Old    string `json:"old"`
		New    string `json:"new"`
		Stored string `json:"stored"`
	}
	var pairs []pair
	for rows.Next() {
		var p pair
		var stored string
		if err := rows.Scan(&p.Old, &stored); err != nil {
			rows.Close()
			return Project{}, fmt.Errorf("reading a document to copy: %w", err)
		}
		copyName, ok := names[stored]
		if !ok || copyName == "" {
			rows.Close()
			return Project{}, fmt.Errorf("no file name was given for a document of the project")
		}
		p.Stored = copyName
		if p.New, err = newUUID(); err != nil {
			rows.Close()
			return Project{}, err
		}
		pairs = append(pairs, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Project{}, fmt.Errorf("listing the documents to copy: %w", err)
	}
	if pairs == nil {
		pairs = []pair{}
	}
	// One text value, so the statements work the same on every connection mode (the hosted pooler
	// sends statements whole, without a separate step for typed arrays).
	mapping, err := json.Marshal(pairs)
	if err != nil {
		return Project{}, fmt.Errorf("preparing the copy: %w", err)
	}

	project, err := scanProject(tx.QueryRow(ctx,
		"INSERT INTO projects (name, description) VALUES ($1, $2) RETURNING "+projectColumns, name, description))
	if err != nil {
		return Project{}, fmt.Errorf("creating the copy: %w", err)
	}

	const m = "jsonb_to_recordset($1::jsonb) AS m(old uuid, new uuid, stored text)"
	steps := []struct {
		what string
		sql  string
		args []any
	}{
		{"documents", `
			INSERT INTO documents (id, project_id, original_filename, stored_name, sha256, size_bytes, mime_type, page_count,
			                       doc_type, doc_type_confidence, doc_type_source, status, status_message, uploaded_at)
			SELECT m.new, $2::uuid, d.original_filename, m.stored, d.sha256, d.size_bytes, d.mime_type, d.page_count,
			       d.doc_type, d.doc_type_confidence, d.doc_type_source,
			       CASE WHEN d.status = 'processing' THEN 'uploaded' ELSE d.status END, d.status_message, d.uploaded_at
			FROM documents d JOIN ` + m + ` ON m.old = d.id`, []any{string(mapping), project.ID}},
		// A copy points at its own earlier upload, never at the original's.
		{"duplicate links", `
			UPDATE documents c SET duplicate_of = m2.new
			FROM ` + m + `
			JOIN documents o ON o.id = m.old
			JOIN jsonb_to_recordset($1::jsonb) AS m2(old uuid, new uuid, stored text) ON m2.old = o.duplicate_of
			WHERE c.id = m.new`, []any{string(mapping)}},
		{"page text", `
			INSERT INTO document_pages (document_id, page_number, text)
			SELECT m.new, p.page_number, p.text FROM document_pages p JOIN ` + m + ` ON m.old = p.document_id`, []any{string(mapping)}},
		{"model runs", `
			INSERT INTO extractions (document_id, provider, model, prompt_version, status, raw_response, error, warnings,
			                         doc_type_quote, doc_type_page, created_at)
			SELECT m.new, e.provider, e.model, e.prompt_version, e.status, e.raw_response, e.error, e.warnings,
			       e.doc_type_quote, e.doc_type_page, e.created_at
			FROM extractions e JOIN ` + m + ` ON m.old = e.document_id`, []any{string(mapping)}},
		{"values", `
			INSERT INTO document_fields (document_id, field_name, value, original_value, normalized, source, verified,
			                             source_page, source_excerpt, updated_at)
			SELECT m.new, f.field_name, f.value, f.original_value, f.normalized, f.source, f.verified,
			       f.source_page, f.source_excerpt, f.updated_at
			FROM document_fields f JOIN ` + m + ` ON m.old = f.document_id`, []any{string(mapping)}},
		{"rows", `
			INSERT INTO line_items (document_id, line_number, description, specification, unit, quantity, unit_price, total,
			                        currency, raw_quantity, raw_unit_price, raw_total, source, verified, source_page,
			                        source_excerpt, original, updated_at, po_reference)
			SELECT m.new, i.line_number, i.description, i.specification, i.unit, i.quantity, i.unit_price, i.total,
			       i.currency, i.raw_quantity, i.raw_unit_price, i.raw_total, i.source, i.verified, i.source_page,
			       i.source_excerpt, i.original, i.updated_at, i.po_reference
			FROM line_items i JOIN ` + m + ` ON m.old = i.document_id`, []any{string(mapping)}},
		{"match decisions", `
			INSERT INTO match_decisions (project_id, document_id, transaction_key, decision, decided_at)
			SELECT $2::uuid, m.new, x.transaction_key, x.decision, x.decided_at
			FROM match_decisions x JOIN ` + m + ` ON m.old = x.document_id`, []any{string(mapping), project.ID}},
	}
	for _, st := range steps {
		if _, err := tx.Exec(ctx, st.sql, st.args...); err != nil {
			return Project{}, fmt.Errorf("copying the %s: %w", st.what, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Project{}, fmt.Errorf("saving the copy: %w", err)
	}
	return project, nil
}
