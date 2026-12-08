package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// MatchDecision is a person's answer about one suggested match.
type MatchDecision struct {
	DocumentID     string    `json:"documentId"`
	TransactionKey string    `json:"transactionKey"`
	Decision       string    `json:"decision"` // "confirmed" or "rejected"
	DecidedAt      time.Time `json:"decidedAt"`
}

// ListMatchDecisions returns every decision made in a project.
func (s *Store) ListMatchDecisions(ctx context.Context, projectID string) ([]MatchDecision, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT document_id::text, transaction_key, decision, decided_at
		   FROM match_decisions WHERE project_id = $1::uuid ORDER BY decided_at, id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing match decisions: %w", err)
	}
	defer rows.Close()
	out := []MatchDecision{}
	for rows.Next() {
		var d MatchDecision
		if err := rows.Scan(&d.DocumentID, &d.TransactionKey, &d.Decision, &d.DecidedAt); err != nil {
			return nil, fmt.Errorf("reading a match decision: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		if isInvalidText(err) {
			return []MatchDecision{}, nil
		}
		return nil, fmt.Errorf("listing match decisions: %w", err)
	}
	return out, nil
}

// SaveMatchDecision records that a document does (confirmed) or does not (rejected) belong to
// the purchase named by key. It replaces an earlier answer about the same pair. Confirming
// also withdraws any earlier confirmation of the same document into another purchase,
// because a document sits in one purchase. The document must belong to the project.
func (s *Store) SaveMatchDecision(ctx context.Context, projectID, documentID, key, decision string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("starting the match decision: %w", err)
	}
	defer tx.Rollback(ctx)

	// INSERT ... SELECT so the row exists only if the document is in this project. The check
	// comes first: nothing is withdrawn on behalf of a document the project does not own.
	tag, err := tx.Exec(ctx,
		`INSERT INTO match_decisions (project_id, document_id, transaction_key, decision)
		 SELECT d.project_id, d.id, $3, 'rejected' FROM documents d
		  WHERE d.id = $2::uuid AND d.project_id = $1::uuid
		 ON CONFLICT (document_id, transaction_key) DO NOTHING`,
		projectID, documentID, key)
	if err != nil {
		if isInvalidText(err) {
			return ErrNotFound
		}
		return fmt.Errorf("saving the match decision: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Either no such document in this project, or the pair already has a row.
		var one int
		err := tx.QueryRow(ctx, "SELECT 1 FROM documents WHERE id = $2::uuid AND project_id = $1::uuid", projectID, documentID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("checking the document: %w", err)
		}
	}
	if decision == "confirmed" {
		// A document sits in one purchase: withdraw an earlier confirmation elsewhere.
		if _, err := tx.Exec(ctx,
			`DELETE FROM match_decisions
			  WHERE document_id = $1::uuid AND decision = 'confirmed' AND transaction_key <> $2`,
			documentID, key); err != nil {
			return fmt.Errorf("withdrawing the earlier confirmation: %w", err)
		}
	}
	if _, err := tx.Exec(ctx,
		`UPDATE match_decisions SET decision = $3, decided_at = now()
		  WHERE document_id = $1::uuid AND transaction_key = $2`,
		documentID, key, decision); err != nil {
		return fmt.Errorf("saving the match decision: %w", err)
	}
	return tx.Commit(ctx)
}

// DeleteMatchDecision takes back a decision, so the pair is suggested (or left alone) again.
func (s *Store) DeleteMatchDecision(ctx context.Context, projectID, documentID, key string) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM match_decisions
		  WHERE project_id = $1::uuid AND document_id = $2::uuid AND transaction_key = $3`,
		projectID, documentID, key)
	if err != nil {
		if isInvalidText(err) {
			return ErrNotFound
		}
		return fmt.Errorf("deleting the match decision: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
