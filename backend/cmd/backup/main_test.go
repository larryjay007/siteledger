package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// A table the backup does not list is a table that is lost when the database is. Every table a migration
// creates must be in the backup, and the backup must not name a table that does not exist.
func TestTheBackupCoversEveryTableTheMigrationsCreate(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "store", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found: %v", err)
	}
	create := regexp.MustCompile(`(?im)^\s*CREATE TABLE\s+(?:IF NOT EXISTS\s+)?(\w+)`)
	made := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range create.FindAllStringSubmatch(string(b), -1) {
			made[m[1]] = true
		}
	}
	delete(made, "schema_migrations") // the migrator's own bookkeeping, rebuilt by running the migrations
	listed := map[string]bool{}
	for _, name := range tables {
		listed[name] = true
		if !made[name] {
			t.Errorf("the backup lists %q, which no migration creates", name)
		}
	}
	for name := range made {
		if !listed[name] {
			t.Errorf("the table %q is not in the backup's list: its data would be lost", name)
		}
	}
}
