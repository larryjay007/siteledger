package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The statuses a person can give a discrepancy.
const (
	StatusNeedsReview        = "needs_review"
	StatusUnderInvestigation = "under_investigation"
	StatusExplained          = "explained"
	StatusResolved           = "resolved"
	StatusUnableToDetermine  = "unable_to_determine"
)

// ErrBadStatus means the status is not one of the five known ones.
var ErrBadStatus = errors.New("unknown discrepancy status")

// ErrNoChange means the discrepancy already has the status that was asked for.
var ErrNoChange = errors.New("the discrepancy already has that status")

// ErrEmptyNote means a note had no text.
var ErrEmptyNote = errors.New("the note is empty")

// ValidStatus reports whether s is one of the five statuses.
func ValidStatus(s string) bool {
	switch s {
	case StatusNeedsReview, StatusUnderInvestigation, StatusExplained, StatusResolved, StatusUnableToDetermine:
		return true
	}
	return false
}

// Finding is one thing the reconciler found, ready to be recorded. Quantities are exact
// decimal text.
type Finding struct {
	TransactionKey   string
	TransactionLabel string
	Fingerprint      string
	Kind             string
	Priority         string
	Summary          string
	Material         string
	Unit             string
	Expected         *string
	Actual           *string
	Difference       *string
	// Evidence is a JSON array: where each figure was read.
	Evidence json.RawMessage
}

// Discrepancy is a recorded finding with the person's status.
type Discrepancy struct {
	ID               string          `json:"id"`
	TransactionKey   string          `json:"transactionKey"`
	TransactionLabel string          `json:"transactionLabel"`
	Fingerprint      string          `json:"fingerprint"`
	Kind             string          `json:"kind"`
	Priority         string          `json:"priority"`
	Status           string          `json:"status"`
	Summary          string          `json:"summary"`
	Material         string          `json:"material"`
	Unit             string          `json:"unit"`
	Expected         *string         `json:"expected"`
	Actual           *string         `json:"actual"`
	Difference       *string         `json:"difference"`
	Evidence         json.RawMessage `json:"evidence"`
	// Active is false when the current documents no longer produce this finding.
	Active     bool      `json:"active"`
	DetectedAt time.Time `json:"detectedAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// DiscrepancyEvent is one line of a discrepancy's history.
type DiscrepancyEvent struct {
	ID         string    `json:"id"`
	EventType  string    `json:"eventType"`
	FromStatus *string   `json:"fromStatus"`
	ToStatus   *string   `json:"toStatus"`
	Note       string    `json:"note"`
	CreatedAt  time.Time `json:"createdAt"`
}

const discrepancyColumns = `id::text, transaction_key, transaction_label, fingerprint, kind, priority, status,
	summary, material, unit, expected::text, actual::text, difference::text, evidence, active,
	detected_at, last_seen_at, updated_at`

func scanDiscrepancy(row pgx.Row) (Discrepancy, error) {
	var d Discrepancy
	err := row.Scan(&d.ID, &d.TransactionKey, &d.TransactionLabel, &d.Fingerprint, &d.Kind, &d.Priority, &d.Status,
		&d.Summary, &d.Material, &d.Unit, &d.Expected, &d.Actual, &d.Difference, &d.Evidence, &d.Active,
		&d.DetectedAt, &d.LastSeenAt, &d.UpdatedAt)
	return d, err
}

func listDiscrepancies(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, projectID string) ([]Discrepancy, error) {
	rows, err := q.Query(ctx,
		`SELECT `+discrepancyColumns+` FROM discrepancies WHERE project_id = $1::uuid
		  ORDER BY CASE priority WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END, detected_at, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Discrepancy{}
	for rows.Next() {
		d, err := scanDiscrepancy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDiscrepancies returns every recorded discrepancy of a project, most urgent first.
func (s *Store) ListDiscrepancies(ctx context.Context, projectID string) ([]Discrepancy, error) {
	out, err := listDiscrepancies(ctx, s.pool, projectID)
	if err != nil {
		if isInvalidText(err) {
			return []Discrepancy{}, nil
		}
		return nil, fmt.Errorf("listing discrepancies: %w", err)
	}
	return out, nil
}

// SyncDiscrepancies records what the reconciler found and returns every discrepancy of the
// project. A finding it already knows (same fingerprint) has its facts refreshed but keeps
// the person's status. A finding that is new starts as needs_review. A finding the documents
// no longer produce is kept and marked inactive. Each change adds a line to the history.
//
// Calls for one project take turns, so two page loads cannot record the same finding twice.
func (s *Store) SyncDiscrepancies(ctx context.Context, projectID string, found []Finding) ([]Discrepancy, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("starting the sync: %w", err)
	}
	defer tx.Rollback(ctx)

	var one int
	if err := tx.QueryRow(ctx, "SELECT 1 FROM projects WHERE id = $1::uuid", projectID).Scan(&one); err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("checking the project: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "discrepancies:"+projectID); err != nil {
		return nil, fmt.Errorf("locking the project: %w", err)
	}

	seen := map[string]bool{}
	for _, f := range found {
		if seen[f.Fingerprint] {
			continue // the same finding twice in one run is recorded once
		}
		seen[f.Fingerprint] = true
		if err := syncOne(ctx, tx, projectID, f); err != nil {
			return nil, err
		}
	}

	// Findings that were active and are not found now.
	rows, err := tx.Query(ctx, `SELECT id::text, fingerprint FROM discrepancies WHERE project_id = $1::uuid AND active`, projectID)
	if err != nil {
		return nil, fmt.Errorf("reading the active discrepancies: %w", err)
	}
	var gone []string
	for rows.Next() {
		var id, fp string
		if err := rows.Scan(&id, &fp); err != nil {
			rows.Close()
			return nil, fmt.Errorf("reading a discrepancy: %w", err)
		}
		if !seen[fp] {
			gone = append(gone, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the active discrepancies: %w", err)
	}
	for _, id := range gone {
		if _, err := tx.Exec(ctx, "UPDATE discrepancies SET active = false, updated_at = now() WHERE id = $1::uuid", id); err != nil {
			return nil, fmt.Errorf("marking a discrepancy as no longer found: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO discrepancy_events (discrepancy_id, event_type, note) VALUES ($1::uuid, 'no_longer_found',
			 'The current documents no longer produce this finding. Your status and notes are kept.')`, id); err != nil {
			return nil, fmt.Errorf("recording that a discrepancy is no longer found: %w", err)
		}
	}

	out, err := listDiscrepancies(ctx, tx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing discrepancies: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("saving the sync: %w", err)
	}
	return out, nil
}

func syncOne(ctx context.Context, tx pgx.Tx, projectID string, f Finding) error {
	evidence := f.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage("[]")
	}

	var (
		id      string
		active  bool
		summary string
		changed bool
	)
	err := tx.QueryRow(ctx,
		`SELECT id::text, active, summary,
		        (priority <> $3 OR summary <> $4
		         OR expected   IS DISTINCT FROM $5::numeric
		         OR actual     IS DISTINCT FROM $6::numeric
		         OR difference IS DISTINCT FROM $7::numeric)
		   FROM discrepancies WHERE project_id = $1::uuid AND fingerprint = $2 FOR UPDATE`,
		projectID, f.Fingerprint, f.Priority, f.Summary, f.Expected, f.Actual, f.Difference).Scan(&id, &active, &summary, &changed)

	if errors.Is(err, pgx.ErrNoRows) {
		if err := tx.QueryRow(ctx,
			`INSERT INTO discrepancies (project_id, transaction_key, transaction_label, fingerprint, kind, priority,
			                            summary, material, unit, expected, actual, difference, evidence)
			 VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10::numeric, $11::numeric, $12::numeric, $13::jsonb)
			 RETURNING id::text`,
			projectID, f.TransactionKey, f.TransactionLabel, f.Fingerprint, f.Kind, f.Priority,
			f.Summary, f.Material, f.Unit, f.Expected, f.Actual, f.Difference, string(evidence)).Scan(&id); err != nil {
			return fmt.Errorf("recording a discrepancy: %w", err)
		}
		_, err := tx.Exec(ctx, `INSERT INTO discrepancy_events (discrepancy_id, event_type, note) VALUES ($1::uuid, 'detected', $2)`, id, f.Summary)
		if err != nil {
			return fmt.Errorf("recording the detection: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading a discrepancy: %w", err)
	}

	// Known finding: refresh the facts. The status is not in this statement on purpose.
	if _, err := tx.Exec(ctx,
		`UPDATE discrepancies SET transaction_key = $2, transaction_label = $3, kind = $4, priority = $5, summary = $6,
		        material = $7, unit = $8, expected = $9::numeric, actual = $10::numeric, difference = $11::numeric,
		        evidence = $12::jsonb, active = true, last_seen_at = now(),
		        updated_at = CASE WHEN $13 OR NOT active THEN now() ELSE updated_at END
		  WHERE id = $1::uuid`,
		id, f.TransactionKey, f.TransactionLabel, f.Kind, f.Priority, f.Summary,
		f.Material, f.Unit, f.Expected, f.Actual, f.Difference, string(evidence), changed); err != nil {
		return fmt.Errorf("refreshing a discrepancy: %w", err)
	}
	switch {
	case !active:
		_, err = tx.Exec(ctx, `INSERT INTO discrepancy_events (discrepancy_id, event_type, note) VALUES ($1::uuid, 'found_again', $2)`, id, f.Summary)
	case changed:
		_, err = tx.Exec(ctx, `INSERT INTO discrepancy_events (discrepancy_id, event_type, note) VALUES ($1::uuid, 'data_changed', $2)`,
			id, "The figures changed. It said: "+summary)
	}
	if err != nil {
		return fmt.Errorf("recording a change: %w", err)
	}
	return nil
}

// GetDiscrepancy returns one discrepancy of the project with its history, oldest first.
func (s *Store) GetDiscrepancy(ctx context.Context, projectID, id string) (Discrepancy, []DiscrepancyEvent, error) {
	d, err := scanDiscrepancy(s.pool.QueryRow(ctx,
		`SELECT `+discrepancyColumns+` FROM discrepancies WHERE id = $2::uuid AND project_id = $1::uuid`, projectID, id))
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Discrepancy{}, nil, ErrNotFound
	}
	if err != nil {
		return Discrepancy{}, nil, fmt.Errorf("reading a discrepancy: %w", err)
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, event_type, from_status, to_status, note, created_at
		   FROM discrepancy_events WHERE discrepancy_id = $1::uuid ORDER BY created_at, id`, id)
	if err != nil {
		return Discrepancy{}, nil, fmt.Errorf("reading the history: %w", err)
	}
	defer rows.Close()
	events := []DiscrepancyEvent{}
	for rows.Next() {
		var e DiscrepancyEvent
		if err := rows.Scan(&e.ID, &e.EventType, &e.FromStatus, &e.ToStatus, &e.Note, &e.CreatedAt); err != nil {
			return Discrepancy{}, nil, fmt.Errorf("reading an event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return Discrepancy{}, nil, fmt.Errorf("reading the history: %w", err)
	}
	return d, events, nil
}

// SetDiscrepancyStatus records a person's decision about a discrepancy, with an optional note.
func (s *Store) SetDiscrepancyStatus(ctx context.Context, projectID, id, status, note string) (Discrepancy, error) {
	if !ValidStatus(status) {
		return Discrepancy{}, ErrBadStatus
	}
	note = strings.TrimSpace(note)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Discrepancy{}, fmt.Errorf("starting the status change: %w", err)
	}
	defer tx.Rollback(ctx)

	var from string
	err = tx.QueryRow(ctx, `SELECT status FROM discrepancies WHERE id = $2::uuid AND project_id = $1::uuid FOR UPDATE`, projectID, id).Scan(&from)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidText(err) {
		return Discrepancy{}, ErrNotFound
	}
	if err != nil {
		return Discrepancy{}, fmt.Errorf("reading the status: %w", err)
	}
	if from == status {
		return Discrepancy{}, ErrNoChange
	}
	if _, err := tx.Exec(ctx, `UPDATE discrepancies SET status = $2, updated_at = now() WHERE id = $1::uuid`, id, status); err != nil {
		return Discrepancy{}, fmt.Errorf("saving the status: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO discrepancy_events (discrepancy_id, event_type, from_status, to_status, note)
		 VALUES ($1::uuid, 'status_changed', $2, $3, $4)`, id, from, status, note); err != nil {
		return Discrepancy{}, fmt.Errorf("recording the status change: %w", err)
	}
	d, err := scanDiscrepancy(tx.QueryRow(ctx, `SELECT `+discrepancyColumns+` FROM discrepancies WHERE id = $1::uuid`, id))
	if err != nil {
		return Discrepancy{}, fmt.Errorf("reading the discrepancy: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return Discrepancy{}, fmt.Errorf("saving the status change: %w", err)
	}
	return d, nil
}

// AddDiscrepancyNote adds a note to a discrepancy's history without changing its status.
func (s *Store) AddDiscrepancyNote(ctx context.Context, projectID, id, note string) error {
	note = strings.TrimSpace(note)
	if note == "" {
		return ErrEmptyNote
	}
	tag, err := s.pool.Exec(ctx,
		`INSERT INTO discrepancy_events (discrepancy_id, event_type, note)
		 SELECT d.id, 'note', $3 FROM discrepancies d WHERE d.id = $2::uuid AND d.project_id = $1::uuid`, projectID, id, note)
	if err != nil {
		if isInvalidText(err) {
			return ErrNotFound
		}
		return fmt.Errorf("saving the note: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RecentEvent is one line of history with enough about its discrepancy to read on its own.
type RecentEvent struct {
	DiscrepancyEvent
	DiscrepancyID    string `json:"discrepancyId"`
	Summary          string `json:"summary"`
	TransactionLabel string `json:"transactionLabel"`
}

// ListRecentDiscrepancyEvents returns the latest history lines across the project, newest first.
func (s *Store) ListRecentDiscrepancyEvents(ctx context.Context, projectID string, limit int) ([]RecentEvent, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT e.id::text, e.event_type, e.from_status, e.to_status, e.note, e.created_at,
		        d.id::text, d.summary, d.transaction_label
		   FROM discrepancy_events e JOIN discrepancies d ON d.id = e.discrepancy_id
		  WHERE d.project_id = $1::uuid
		  ORDER BY e.created_at DESC, e.id DESC LIMIT $2`, projectID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing recent activity: %w", err)
	}
	defer rows.Close()
	out := []RecentEvent{}
	for rows.Next() {
		var e RecentEvent
		if err := rows.Scan(&e.ID, &e.EventType, &e.FromStatus, &e.ToStatus, &e.Note, &e.CreatedAt,
			&e.DiscrepancyID, &e.Summary, &e.TransactionLabel); err != nil {
			return nil, fmt.Errorf("reading an event: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		if isInvalidText(err) {
			return []RecentEvent{}, nil
		}
		return nil, fmt.Errorf("listing recent activity: %w", err)
	}
	return out, nil
}
