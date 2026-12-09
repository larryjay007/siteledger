package store

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// OpenTestPool lets the end-to-end test (an external test package, so it can use the HTTP layer) start from the
// same clean, migrated test database as the store's own tests.
func OpenTestPool(t *testing.T) *pgxpool.Pool { return testPool(t) }
