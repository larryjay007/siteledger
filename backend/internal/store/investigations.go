package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// How an investigation stands. These are the values of the status column.
const (
	InvRunning      = "running"
	InvCompleted    = "completed"
	InvStoppedEarly = "stopped_early"
	InvFailed       = "failed"
	InvInterrupted  = "interrupted"
)

// ErrInvestigationBusy means another investigation is running. Only one runs at a time.
var ErrInvestigationBusy = errors.New("another investigation is already running")

// ErrInvestigationCap means the model calls allowed for the last 24 hours would be exceeded.
var ErrInvestigationCap = errors.New("the daily limit of model calls for investigations has been reached")

// A run that has been "running" this long is dead (a crashed or restarted server), not slow: one
// investigation is limited to a minute.
const staleRunning = 10 * time.Minute

// Investigation is one run of the Investigator agent.
type Investigation struct {
	ID            string          `json:"id"`
	ProjectID     string          `json:"projectId"`
	DiscrepancyID string          `json:"discrepancyId"`
	Status        string          `json:"status"`
	DataSignature string          `json:"-"`
	PromptVersion string          `json:"promptVersion"`
	Model         string          `json:"model"`
	CallsUsed     int             `json:"callsUsed"`
	Steps         json.RawMessage `json:"steps"`
	Facts         json.RawMessage `json:"-"`
	Report        json.RawMessage `json:"report"`
	Reason        string          `json:"reason"`
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	FinishedAt    *time.Time      `json:"finishedAt"`
}

const investigationColumns = `id::text, project_id::text, discrepancy_id::text, status, data_signature, prompt_version, model,
	calls_used, steps, facts, report, reason, created_at, updated_at, finished_at`

func scanInvestigation(row pgx.Row) (Investigation, error) {
	var v Investigation
	err := row.Scan(&v.ID, &v.ProjectID, &v.DiscrepancyID, &v.Status, &v.DataSignature, &v.PromptVersion, &v.Model,
		&v.CallsUsed, &v.Steps, &v.Facts, &v.Report, &v.Reason, &v.CreatedAt, &v.UpdatedAt, &v.FinishedAt)
	if v.Report == nil {
		v.Report = json.RawMessage("null")
	}
	return v, err
}

// StartInvestigation records that an investigation of the discrepancy has begun, and returns it. It
// refuses when one is already running anywhere, or when starting one could take the model calls of the
// last 24 hours past dailyCap (reserving maxCalls for this run). The checks and the insert happen together.
func (s *Store) StartInvestigation(ctx context.Context, projectID, discrepancyID, signature, promptVersion string, maxCalls, dailyCap int) (Investigation, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	defer tx.Rollback(ctx)

	// One at a time through this section, so the cap cannot be passed by two requests at once.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7203451)`); err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	var found bool
	err = tx.QueryRow(ctx, `SELECT true FROM discrepancies WHERE id = $2::uuid AND project_id = $1::uuid`, projectID, discrepancyID).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Investigation{}, ErrNotFound
	}
	if err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE investigations SET status = 'interrupted', finished_at = now(), updated_at = now(),
		reason = 'The server stopped or restarted while this was running.'
		WHERE status = 'running' AND updated_at < now() - $1::interval`, fmt.Sprintf("%d seconds", int(staleRunning.Seconds()))); err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	var running bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM investigations WHERE status = 'running')`).Scan(&running); err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	if running {
		return Investigation{}, ErrInvestigationBusy
	}
	var used int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sum(calls_used), 0) FROM investigations WHERE created_at > now() - interval '24 hours'`).Scan(&used); err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	if used+maxCalls > dailyCap {
		return Investigation{}, ErrInvestigationCap
	}

	v, err := scanInvestigation(tx.QueryRow(ctx,
		`INSERT INTO investigations (project_id, discrepancy_id, data_signature, prompt_version)
		 VALUES ($1::uuid, $2::uuid, $3, $4) RETURNING `+investigationColumns, projectID, discrepancyID, signature, promptVersion))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "investigations_one_running" {
		return Investigation{}, ErrInvestigationBusy
	}
	if err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Investigation{}, fmt.Errorf("starting an investigation: %w", err)
	}
	return v, nil
}

// InvestigationProgress is what a running investigation has done so far.
type InvestigationProgress struct {
	Steps     json.RawMessage
	Facts     json.RawMessage
	CallsUsed int
}

// SaveInvestigationProgress stores the steps so far. It changes only a run that is still running, so a
// late save cannot overwrite a finished investigation.
func (s *Store) SaveInvestigationProgress(ctx context.Context, id string, p InvestigationProgress) error {
	_, err := s.pool.Exec(ctx, `UPDATE investigations SET steps = $2, facts = $3, calls_used = $4, updated_at = now()
		WHERE id = $1::uuid AND status = 'running'`, id, p.Steps, p.Facts, p.CallsUsed)
	if err != nil {
		return fmt.Errorf("saving progress: %w", err)
	}
	return nil
}

// InvestigationResult is how an investigation ended.
type InvestigationResult struct {
	Status string
	Reason string
	Model  string
	Steps  json.RawMessage
	Facts  json.RawMessage
	// Report is nil when the agent produced none.
	Report    json.RawMessage
	CallsUsed int
}

// FinishInvestigation records how a running investigation ended. It does nothing to one that is no longer
// running (for example one that was marked interrupted).
func (s *Store) FinishInvestigation(ctx context.Context, id string, r InvestigationResult) error {
	switch r.Status {
	case InvCompleted, InvStoppedEarly, InvFailed, InvInterrupted:
	default:
		return fmt.Errorf("%q is not a way an investigation can end", r.Status)
	}
	var report any
	if len(r.Report) > 0 {
		report = []byte(r.Report)
	}
	_, err := s.pool.Exec(ctx, `UPDATE investigations SET status = $2, reason = $3, model = $4, steps = $5, facts = $6,
		report = $7, calls_used = $8, updated_at = now(), finished_at = now()
		WHERE id = $1::uuid AND status = 'running'`, id, r.Status, r.Reason, r.Model, r.Steps, r.Facts, report, r.CallsUsed)
	if err != nil {
		return fmt.Errorf("finishing an investigation: %w", err)
	}
	return nil
}

// InterruptRunningInvestigations marks every investigation still "running" as interrupted. It is called when
// the server starts: nothing can be running then, so any that are were cut short.
func (s *Store) InterruptRunningInvestigations(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE investigations SET status = 'interrupted', finished_at = now(), updated_at = now(),
		reason = 'The server stopped or restarted while this was running.' WHERE status = 'running'`)
	if err != nil {
		return 0, fmt.Errorf("marking interrupted investigations: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ListInvestigations returns the discrepancy's investigations, newest first (at most limit).
func (s *Store) ListInvestigations(ctx context.Context, projectID, discrepancyID string, limit int) ([]Investigation, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+investigationColumns+` FROM investigations
		WHERE project_id = $1::uuid AND discrepancy_id = $2::uuid ORDER BY created_at DESC, id LIMIT $3`, projectID, discrepancyID, limit)
	if isInvalidText(err) {
		return []Investigation{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing investigations: %w", err)
	}
	defer rows.Close()
	out := []Investigation{}
	for rows.Next() {
		v, err := scanInvestigation(rows)
		if err != nil {
			return nil, fmt.Errorf("reading an investigation: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); isInvalidText(err) {
		return []Investigation{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("listing investigations: %w", err)
	}
	return out, nil
}

// GetInvestigation returns one investigation of the project.
func (s *Store) GetInvestigation(ctx context.Context, projectID, id string) (Investigation, error) {
	v, err := scanInvestigation(s.pool.QueryRow(ctx, `SELECT `+investigationColumns+` FROM investigations
		WHERE id = $2::uuid AND project_id = $1::uuid`, projectID, id))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Investigation{}, ErrNotFound
	}
	if err != nil {
		return Investigation{}, fmt.Errorf("reading an investigation: %w", err)
	}
	return v, nil
}

// InvestigationCallsToday is the model calls the investigations of the last 24 hours have used.
func (s *Store) InvestigationCallsToday(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(sum(calls_used), 0)::int FROM investigations WHERE created_at > now() - interval '24 hours'`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting model calls: %w", err)
	}
	return n, nil
}
