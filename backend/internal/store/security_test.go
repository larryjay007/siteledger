package store

import (
	"context"
	"testing"
)

// Supabase publishes every public table through a REST API that anyone holding the public key can call.
// Row level security with no policies is what keeps the data private, so a table without it is a leak.
func TestEveryTableHasRowLevelSecurity(t *testing.T) {
	pool := testPool(t)
	rows, err := pool.Query(context.Background(),
		`SELECT c.relname, c.relrowsecurity
		   FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		  WHERE n.nspname = 'public' AND c.relkind = 'r'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	tables := 0
	for rows.Next() {
		var name string
		var on bool
		if err := rows.Scan(&name, &on); err != nil {
			t.Fatal(err)
		}
		tables++
		if !on {
			t.Errorf("table %q has no row level security: add ALTER TABLE %s ENABLE ROW LEVEL SECURITY to its migration", name, name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if tables < 9 {
		t.Errorf("only %d tables found; the check is not looking at the right schema", tables)
	}
}
