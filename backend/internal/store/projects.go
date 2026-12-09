package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Project is one construction project. The json tags are the names the web app sees.
type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// ReadOnly projects (the shared demo) cannot be changed through the API, only read and copied.
	ReadOnly  bool      `json:"readOnly"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// id is read as text ("id::text") so the Go side holds a plain string.
const projectColumns = "id::text, name, description, read_only, created_at, updated_at"

func scanProject(row pgx.Row) (Project, error) {
	var p Project
	err := row.Scan(&p.ID, &p.Name, &p.Description, &p.ReadOnly, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// CreateProject adds a project and returns it as stored.
//
// The values are passed as $1 and $2, never pasted into the SQL text. That is what
// prevents SQL injection: the database treats them strictly as data.
func (s *Store) CreateProject(ctx context.Context, name, description string) (Project, error) {
	row := s.pool.QueryRow(ctx,
		"INSERT INTO projects (name, description) VALUES ($1, $2) RETURNING "+projectColumns,
		name, description)
	p, err := scanProject(row)
	if err != nil {
		return Project{}, fmt.Errorf("creating project: %w", err)
	}
	return p, nil
}

// ListProjects returns every project, newest first.
func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+projectColumns+" FROM projects ORDER BY created_at DESC, id")
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	defer rows.Close()

	// An empty, non-nil slice, so the JSON is [] and not null.
	projects := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, fmt.Errorf("reading a project: %w", err)
		}
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	return projects, nil
}

// GetProject returns one project, or ErrNotFound. An id that is not a valid UUID is also
// "not found": from the caller's point of view no such project exists.
func (s *Store) GetProject(ctx context.Context, id string) (Project, error) {
	row := s.pool.QueryRow(ctx, "SELECT "+projectColumns+" FROM projects WHERE id = $1::uuid", id)
	p, err := scanProject(row)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("getting project: %w", err)
	}
	return p, nil
}

// isInvalidText reports PostgreSQL's "invalid input syntax" error (SQLSTATE 22P02), which
// is what a malformed UUID produces.
func isInvalidText(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "22P02"
}

// isForeignKeyViolation reports SQLSTATE 23503: the row refers to something that does not
// exist, for example a document for a project that was never created.
func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}
