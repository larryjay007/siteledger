package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Document is one uploaded file. Fields that later stages fill in are pointers, so "not
// known yet" is null in the JSON and never a made-up value.
type Document struct {
	ID               string    `json:"id"`
	ProjectID        string    `json:"projectId"`
	OriginalFilename string    `json:"originalFilename"`
	SHA256           string    `json:"sha256"`
	SizeBytes        int64     `json:"sizeBytes"`
	MimeType         string    `json:"mimeType"`
	PageCount        *int      `json:"pageCount"`
	DocType          *string   `json:"docType"`
	Status           string    `json:"status"`
	StatusMessage    string    `json:"statusMessage"`
	DuplicateOf      *string   `json:"duplicateOf"`
	UploadedAt       time.Time `json:"uploadedAt"`
	// Reference is the document's own number (an order number, an invoice number), as read from the
	// document and as a person last confirmed it. It tells apart files that share a name such as
	// "scan001.pdf". Null until a number has been read or typed.
	Reference *string `json:"reference"`

	// StoredName is where the bytes are kept. It is internal and never sent to the browser.
	StoredName string `json:"-"`
}

// NewDocument is what the upload handler knows once the file is safely stored.
type NewDocument struct {
	ProjectID        string
	OriginalFilename string
	StoredName       string
	SHA256           string
	SizeBytes        int64
	MimeType         string
}

const documentColumns = `id::text, project_id::text, original_filename, stored_name, sha256, size_bytes,
	mime_type, page_count, doc_type, status, status_message, duplicate_of::text, uploaded_at,
	(SELECT f.value FROM document_fields f WHERE f.document_id = documents.id AND f.field_name = 'reference')`

func scanDocument(row pgx.Row) (Document, error) {
	var d Document
	err := row.Scan(&d.ID, &d.ProjectID, &d.OriginalFilename, &d.StoredName, &d.SHA256, &d.SizeBytes,
		&d.MimeType, &d.PageCount, &d.DocType, &d.Status, &d.StatusMessage, &d.DuplicateOf, &d.UploadedAt, &d.Reference)
	return d, err
}

// AddDocument records an uploaded file. If the project already holds a file with the same
// SHA-256, the new row points at the earliest one through DuplicateOf.
//
// The lookup and the insert are one statement. Two identical files uploaded in the same
// instant can still miss each other, because neither is visible to the other until it is
// committed; the matching stage also compares references and content, so that is caught
// later.
func (s *Store) AddDocument(ctx context.Context, n NewDocument) (Document, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO documents (project_id, original_filename, stored_name, sha256, size_bytes, mime_type, duplicate_of)
		VALUES ($1::uuid, $2, $3, $4, $5, $6,
			(SELECT id FROM documents WHERE project_id = $1::uuid AND sha256 = $4
			 ORDER BY uploaded_at, id LIMIT 1))
		RETURNING `+documentColumns,
		n.ProjectID, n.OriginalFilename, n.StoredName, n.SHA256, n.SizeBytes, n.MimeType)
	d, err := scanDocument(row)
	if err != nil {
		if isForeignKeyViolation(err) || isInvalidText(err) {
			return Document{}, ErrNotFound
		}
		return Document{}, fmt.Errorf("recording the document: %w", err)
	}
	return d, nil
}

// ListDocuments returns a project's documents, newest first.
func (s *Store) ListDocuments(ctx context.Context, projectID string) ([]Document, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT "+documentColumns+" FROM documents WHERE project_id = $1::uuid ORDER BY uploaded_at DESC, id", projectID)
	if err != nil {
		return nil, fmt.Errorf("listing documents: %w", err)
	}
	defer rows.Close()

	docs := []Document{}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("reading a document: %w", err)
		}
		docs = append(docs, d)
	}
	// pgx reports a malformed id here, after the rows are read, not when the query starts.
	if err := rows.Err(); err != nil {
		if isInvalidText(err) {
			return []Document{}, nil
		}
		return nil, fmt.Errorf("listing documents: %w", err)
	}
	return docs, nil
}

// GetDocument returns one document of a project, or ErrNotFound. The project id is part of
// the lookup, so a document cannot be fetched through the wrong project.
func (s *Store) GetDocument(ctx context.Context, projectID, id string) (Document, error) {
	row := s.pool.QueryRow(ctx,
		"SELECT "+documentColumns+" FROM documents WHERE project_id = $1::uuid AND id = $2::uuid", projectID, id)
	d, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("getting the document: %w", err)
	}
	return d, nil
}

// Page is the text of one page of a document. Page 1 is the first page.
type Page struct {
	PageNumber int    `json:"pageNumber"`
	Text       string `json:"text"`
}

// SaveDocumentText stores the text read from a document, replacing any earlier reading, and
// records the page count. It returns the document as updated.
//
// It is one transaction: either every page and the page count are saved, or none are, so a
// document never has half its pages.
func (s *Store) SaveDocumentText(ctx context.Context, id string, pages []string) (Document, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Document{}, fmt.Errorf("starting to save page text: %w", err)
	}
	// Rollback after a successful Commit does nothing, so this is always safe to defer.
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "DELETE FROM document_pages WHERE document_id = $1::uuid", id); err != nil {
		return Document{}, fmt.Errorf("clearing earlier page text: %w", err)
	}
	for i, text := range pages {
		if _, err := tx.Exec(ctx,
			"INSERT INTO document_pages (document_id, page_number, text) VALUES ($1::uuid, $2, $3)",
			id, i+1, text); err != nil {
			if isForeignKeyViolation(err) {
				return Document{}, ErrNotFound
			}
			return Document{}, fmt.Errorf("saving page %d: %w", i+1, err)
		}
	}
	row := tx.QueryRow(ctx,
		"UPDATE documents SET page_count = $2, status_message = '' WHERE id = $1::uuid RETURNING "+documentColumns,
		id, len(pages))
	d, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("recording the page count: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, fmt.Errorf("saving page text: %w", err)
	}
	return d, nil
}

// MarkDocumentFailed records that a document could not be read, with a message for people.
func (s *Store) MarkDocumentFailed(ctx context.Context, id, message string) (Document, error) {
	row := s.pool.QueryRow(ctx,
		"UPDATE documents SET status = 'failed', status_message = $2 WHERE id = $1::uuid RETURNING "+documentColumns,
		id, message)
	d, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("marking the document as failed: %w", err)
	}
	return d, nil
}

// ListPages returns a document's page text in order. The project id is part of the lookup so
// a document cannot be read through the wrong project.
func (s *Store) ListPages(ctx context.Context, projectID, documentID string) ([]Page, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.page_number, p.text
		FROM document_pages p JOIN documents d ON d.id = p.document_id
		WHERE d.project_id = $1::uuid AND d.id = $2::uuid
		ORDER BY p.page_number`, projectID, documentID)
	if err != nil {
		return nil, fmt.Errorf("listing pages: %w", err)
	}
	defer rows.Close()

	pages := []Page{}
	for rows.Next() {
		var p Page
		if err := rows.Scan(&p.PageNumber, &p.Text); err != nil {
			return nil, fmt.Errorf("reading a page: %w", err)
		}
		pages = append(pages, p)
	}
	if err := rows.Err(); err != nil {
		if isInvalidText(err) {
			return []Page{}, nil
		}
		return nil, fmt.Errorf("listing pages: %w", err)
	}
	return pages, nil
}

// SetDocumentStatus changes a document's status and the message shown with it. The database
// refuses a status that is not in its list.
func (s *Store) SetDocumentStatus(ctx context.Context, id, status, message string) (Document, error) {
	row := s.pool.QueryRow(ctx,
		"UPDATE documents SET status = $2, status_message = $3 WHERE id = $1::uuid RETURNING "+documentColumns,
		id, status, message)
	d, err := scanDocument(row)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Document{}, ErrNotFound
	}
	if err != nil {
		return Document{}, fmt.Errorf("changing the document's status: %w", err)
	}
	return d, nil
}

// ListDocumentsByStatus returns documents in every project that have the given status, oldest
// first. It is used at start-up to resume work that a restart interrupted.
func (s *Store) ListDocumentsByStatus(ctx context.Context, status string) ([]Document, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT "+documentColumns+" FROM documents WHERE status = $1 ORDER BY uploaded_at, id", status)
	if err != nil {
		return nil, fmt.Errorf("listing documents by status: %w", err)
	}
	defer rows.Close()
	docs := []Document{}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, fmt.Errorf("reading a document: %w", err)
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}
