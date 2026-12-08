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
	mime_type, page_count, doc_type, status, status_message, duplicate_of::text, uploaded_at`

func scanDocument(row pgx.Row) (Document, error) {
	var d Document
	err := row.Scan(&d.ID, &d.ProjectID, &d.OriginalFilename, &d.StoredName, &d.SHA256, &d.SizeBytes,
		&d.MimeType, &d.PageCount, &d.DocType, &d.Status, &d.StatusMessage, &d.DuplicateOf, &d.UploadedAt)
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
		if isInvalidText(err) {
			return []Document{}, nil
		}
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
	if err := rows.Err(); err != nil {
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
