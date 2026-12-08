// Command copydata copies a local SiteLedger database and its PDF files into a Supabase project, so a
// fresh deployment starts with the demo documents already read (re-reading them with the model would use up a
// free account's daily limit).
//
// It reads two settings files: backend/.env (the source, DATABASE_URL and STORAGE_DIR) and
// backend/.env.supabase (the destination). It never changes the source.
//
//	go run ./cmd/copydata                          shows what it WOULD do (a dry run: nothing is written)
//	go run ./cmd/copydata -run -exclude <id>       does it, leaving out the project with that id
//
// It refuses to write into a destination that already holds data.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"siteledger/internal/storage"
	"siteledger/internal/store"
)

// tables in an order where every table comes after the ones it refers to.
var tables = []string{"projects", "documents", "document_pages", "extractions", "document_fields", "line_items",
	"match_decisions", "discrepancies", "discrepancy_events"}

// orderBy makes a document that points at an earlier identical upload (duplicate_of) come after it.
var orderBy = map[string]string{"documents": " ORDER BY (duplicate_of IS NOT NULL)"}

func main() {
	run := flag.Bool("run", false, "really copy (without it, only report what would happen)")
	exclude := flag.String("exclude", "", "comma separated project ids to leave out")
	flag.Parse()
	if err := do(*run, splitIDs(*exclude)); err != nil {
		fmt.Println("FAIL", err)
		os.Exit(1)
	}
}

func splitIDs(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func readEnv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out, nil
}

func count(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, table string) (int, error) {
	var n int
	err := q.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n)
	return n, err
}

func do(run bool, exclude []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	srcEnv, err := readEnv(".env")
	if err != nil {
		return fmt.Errorf("reading .env: %w", err)
	}
	dstEnv, err := readEnv(".env.supabase")
	if err != nil {
		return fmt.Errorf("reading .env.supabase: %w", err)
	}
	src, err := store.Connect(ctx, srcEnv["DATABASE_URL"])
	if err != nil {
		return fmt.Errorf("source database: %w", err)
	}
	defer src.Close()
	dst, err := store.ConnectWithRetry(ctx, dstEnv["SUPABASE_DATABASE_URL"], 3, 4*time.Second, func(string, ...any) {})
	if err != nil {
		return fmt.Errorf("destination database: %w", err)
	}
	defer dst.Close()
	files, err := storage.NewSupabase(dstEnv["SUPABASE_URL"], dstEnv["SUPABASE_BUCKET"], dstEnv["SUPABASE_SERVICE_KEY"])
	if err != nil {
		return err
	}
	dir := srcEnv["STORAGE_DIR"]
	if dir == "" {
		dir = "storage"
	}

	fmt.Println("table                 source   destination (before)")
	empty := true
	for _, t := range tables {
		s, err := count(ctx, src, t)
		if err != nil {
			return fmt.Errorf("counting %s in the source: %w", t, err)
		}
		d, err := count(ctx, dst, t)
		if err != nil {
			return fmt.Errorf("counting %s in the destination (did you run supacheck -migrate?): %w", t, err)
		}
		fmt.Printf("%-20s %7d %7d\n", t, s, d)
		if d > 0 {
			empty = false
		}
	}
	for _, id := range exclude {
		var name string
		if err := src.QueryRow(ctx, "SELECT name FROM projects WHERE id = $1", id).Scan(&name); err != nil {
			return fmt.Errorf("--exclude %q is not a project in the source", id)
		}
		fmt.Printf("will leave out the project %q and everything in it\n", name)
	}
	if !empty {
		return errors.New("the destination already holds data: refusing to copy into it")
	}
	if !run {
		fmt.Println("DRY RUN: nothing was written. Run again with -run to copy.")
		return nil
	}

	// 1. The rows, in one transaction: all of them arrive or none do.
	tx, err := dst.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, t := range tables {
		if err := copyTable(ctx, src, tx, t); err != nil {
			return fmt.Errorf("copying %s: %w", t, err)
		}
	}
	for _, id := range exclude {
		// Foreign keys delete the project's documents, pages, fields and findings with it.
		if _, err := tx.Exec(ctx, "DELETE FROM projects WHERE id = $1", id); err != nil {
			return fmt.Errorf("leaving out project %s: %w", id, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Println("OK   rows copied")
	for _, t := range tables {
		d, _ := count(ctx, dst, t)
		fmt.Printf("     %-20s %d\n", t, d)
	}

	// 2. The PDF files of the documents that arrived, each checked against its recorded SHA-256 both
	// before sending and after reading back.
	rows, err := dst.Query(ctx, "SELECT stored_name, sha256, original_filename FROM documents ORDER BY stored_name")
	if err != nil {
		return err
	}
	type doc struct{ name, sum, original string }
	var docs []doc
	for rows.Next() {
		var d doc
		if err := rows.Scan(&d.name, &d.sum, &d.original); err != nil {
			return err
		}
		docs = append(docs, d)
	}
	rows.Close()
	for _, d := range docs {
		data, err := os.ReadFile(filepath.Join(dir, d.name))
		if err != nil {
			return fmt.Errorf("local file for %q is missing: %w", d.original, err)
		}
		if hash(data) != d.sum {
			return fmt.Errorf("local file for %q does not match its recorded checksum: not copying it", d.original)
		}
		if err := files.Put(ctx, d.name, bytes.NewReader(data)); err != nil && !strings.Contains(err.Error(), "409") {
			return fmt.Errorf("uploading %q: %w", d.original, err)
		}
		f, err := files.Open(ctx, d.name)
		if err != nil {
			return fmt.Errorf("reading %q back: %w", d.original, err)
		}
		back, _ := io.ReadAll(f)
		f.Close()
		if hash(back) != d.sum {
			return fmt.Errorf("%q came back different from what was sent", d.original)
		}
	}
	fmt.Printf("OK   %d PDF files uploaded; each read back and matches its checksum\n", len(docs))
	return nil
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// copyTable moves every row as JSON and lets PostgreSQL rebuild it with the table's own column types,
// so numbers, dates and JSON arrive exactly as they were.
func copyTable(ctx context.Context, src *pgxpool.Pool, dst pgx.Tx, table string) error {
	rows, err := src.Query(ctx, "SELECT to_jsonb(t)::text FROM "+table+" t"+orderBy[table])
	if err != nil {
		return err
	}
	defer rows.Close()
	var docs []string
	for rows.Next() {
		var j string
		if err := rows.Scan(&j); err != nil {
			return err
		}
		docs = append(docs, j)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, j := range docs {
		if _, err := dst.Exec(ctx, "INSERT INTO "+table+" SELECT * FROM jsonb_populate_record(NULL::"+table+", $1::jsonb)", j); err != nil {
			return err
		}
	}
	return nil
}
