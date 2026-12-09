// Command backup saves everything a SiteLedger deployment holds, and can put it back.
//
// Why it exists: the hosted database is PostgreSQL 17 and a common local pg_dump is older, so pg_dump
// refuses to run. This tool needs nothing but Go: it reads every table as JSON and downloads every PDF.
//
//	go run ./cmd/backup                       saves into backups/<date-time>/ (reads backend/.env.supabase)
//	go run ./cmd/backup -restore backups/X    restores that folder into an EMPTY database that already has the tables
//	go run ./cmd/backup -restore backups/X -migrate   same, creating the tables first (a brand new project)
//	go run ./cmd/backup -env other.env ...    uses another settings file
//
// A backup folder holds db/<table>.jsonl (one row per line), files/<stored name> (the PDFs) and
// manifest.json (row counts and file checksums). Every PDF is checked against the checksum recorded
// when it was uploaded, so a damaged copy is reported, never silently kept.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"siteledger/internal/storage"
	"siteledger/internal/store"
)

// tables in an order where every table comes after the ones it refers to.
var tables = []string{"projects", "documents", "document_pages", "extractions", "document_fields", "line_items",
	"match_decisions", "discrepancies", "discrepancy_events", "investigations"}

// orderBy makes a document that points at an earlier identical upload (duplicate_of) come after it.
var orderBy = map[string]string{"documents": " ORDER BY (duplicate_of IS NOT NULL)"}

type manifest struct {
	CreatedAt string            `json:"createdAt"`
	Rows      map[string]int    `json:"rows"`
	Files     map[string]string `json:"files"` // stored name -> sha256
}

func main() {
	envPath := flag.String("env", ".env.supabase", "settings file with SUPABASE_DATABASE_URL (and, for files, SUPABASE_URL, SUPABASE_SERVICE_KEY, SUPABASE_BUCKET)")
	out := flag.String("out", "backups", "folder to save backups in")
	restore := flag.String("restore", "", "restore this backup folder into an empty database instead of saving one")
	migrate := flag.Bool("migrate", false, "with -restore: create the tables first (for a brand new, empty project)")
	flag.Parse()
	var err error
	if *restore != "" {
		err = doRestore(*envPath, *restore, *migrate)
	} else {
		err = doBackup(*envPath, *out)
	}
	if err != nil {
		fmt.Println("FAIL", err)
		os.Exit(1)
	}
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

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func openFiles(env map[string]string) (storage.Storage, error) {
	if env["SUPABASE_URL"] == "" {
		return nil, nil
	}
	return storage.NewSupabase(env["SUPABASE_URL"], env["SUPABASE_BUCKET"], env["SUPABASE_SERVICE_KEY"])
}

func doBackup(envPath, outRoot string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	env, err := readEnv(envPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", envPath, err)
	}
	pool, err := store.ConnectWithRetry(ctx, env["SUPABASE_DATABASE_URL"], 3, 4*time.Second, func(string, ...any) {})
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	files, err := openFiles(env)
	if err != nil {
		return err
	}
	if files == nil {
		return errors.New("SUPABASE_URL is missing from the settings file, so the PDFs cannot be saved")
	}

	dir := filepath.Join(outRoot, time.Now().Format("2006-01-02_150405"))
	if err := os.MkdirAll(filepath.Join(dir, "db"), 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return err
	}

	// One read-only snapshot, so the tables agree with each other even if someone is using the site.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	m := manifest{CreatedAt: time.Now().UTC().Format(time.RFC3339), Rows: map[string]int{}, Files: map[string]string{}}
	for _, t := range tables {
		rows, err := tx.Query(ctx, "SELECT to_jsonb(t)::text FROM "+t+" t"+orderBy[t])
		if err != nil {
			return fmt.Errorf("reading %s: %w", t, err)
		}
		f, err := os.OpenFile(filepath.Join(dir, "db", t+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			rows.Close()
			return err
		}
		w := bufio.NewWriter(f)
		n := 0
		for rows.Next() {
			var j string
			if err := rows.Scan(&j); err != nil {
				rows.Close()
				f.Close()
				return err
			}
			w.WriteString(j)
			w.WriteByte('\n')
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			f.Close()
			return fmt.Errorf("reading %s: %w", t, err)
		}
		if err := w.Flush(); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		m.Rows[t] = n
		fmt.Printf("saved %-20s %d rows\n", t, n)
	}

	type doc struct{ name, sha, original string }
	var docs []doc
	rows, err := tx.Query(ctx, "SELECT stored_name, sha256, original_filename FROM documents ORDER BY stored_name")
	if err != nil {
		return err
	}
	for rows.Next() {
		var d doc
		if err := rows.Scan(&d.name, &d.sha, &d.original); err != nil {
			rows.Close()
			return err
		}
		docs = append(docs, d)
	}
	rows.Close()
	for _, d := range docs {
		r, err := files.Open(ctx, d.name)
		if err != nil {
			return fmt.Errorf("downloading %q: %w", d.original, err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return fmt.Errorf("downloading %q: %w", d.original, err)
		}
		if sum(data) != d.sha {
			return fmt.Errorf("%q came back different from what was uploaded (checksum mismatch): not saving a damaged copy", d.original)
		}
		if err := os.WriteFile(filepath.Join(dir, "files", filepath.Base(d.name)), data, 0o600); err != nil {
			return err
		}
		m.Files[d.name] = d.sha
	}
	fmt.Printf("saved %d PDF files, each matching its recorded checksum\n", len(docs))

	mj, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), mj, 0o600); err != nil {
		return err
	}
	fmt.Println("OK   backup saved in", dir)
	return nil
}

func doRestore(envPath, dir string, migrate bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	env, err := readEnv(envPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", envPath, err)
	}
	mb, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("this does not look like a backup folder: %w", err)
	}
	var m manifest
	if err := json.Unmarshal(mb, &m); err != nil {
		return err
	}
	pool, err := store.ConnectWithRetry(ctx, env["SUPABASE_DATABASE_URL"], 3, 4*time.Second, func(string, ...any) {})
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	if migrate {
		if err := store.Migrate(ctx, pool); err != nil {
			return fmt.Errorf("creating the tables: %w", err)
		}
	}
	for _, t := range tables {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+t).Scan(&n); err != nil {
			return fmt.Errorf("counting %s: %w", t, err)
		}
		if n > 0 {
			return errors.New("the database already holds data: refusing to restore into it")
		}
	}
	// Check every PDF in the backup before touching the database.
	for name, want := range m.Files {
		data, err := os.ReadFile(filepath.Join(dir, "files", filepath.Base(name)))
		if err != nil {
			return fmt.Errorf("file %s is missing from the backup: %w", name, err)
		}
		if sum(data) != want {
			return fmt.Errorf("file %s in the backup does not match its checksum", name)
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, t := range tables {
		if _, ok := m.Rows[t]; !ok {
			// A backup made before this table existed has no file for it: there is nothing to restore.
			continue
		}
		f, err := os.Open(filepath.Join(dir, "db", t+".jsonl"))
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
		n := 0
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, "INSERT INTO "+t+" SELECT * FROM jsonb_populate_record(NULL::"+t+", $1::jsonb)", string(line)); err != nil {
				f.Close()
				return fmt.Errorf("restoring %s: %w", t, err)
			}
			n++
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return err
		}
		if n != m.Rows[t] {
			return fmt.Errorf("%s has %d rows in the backup file but the manifest says %d", t, n, m.Rows[t])
		}
		fmt.Printf("restored %-20s %d rows\n", t, n)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	files, err := openFiles(env)
	if err != nil {
		return err
	}
	if files == nil {
		fmt.Println("NOTE SUPABASE_URL is not set, so the PDFs were not uploaded (database only).")
		return nil
	}
	for name, want := range m.Files {
		data, _ := os.ReadFile(filepath.Join(dir, "files", filepath.Base(name)))
		if err := files.Put(ctx, name, bytes.NewReader(data)); err != nil && !strings.Contains(err.Error(), "409") {
			return fmt.Errorf("uploading %s: %w", name, err)
		}
		r, err := files.Open(ctx, name)
		if err != nil {
			return fmt.Errorf("reading %s back: %w", name, err)
		}
		back, _ := io.ReadAll(r)
		r.Close()
		if sum(back) != want {
			return fmt.Errorf("%s came back different from what was sent", name)
		}
	}
	fmt.Printf("OK   restored; %d PDF files uploaded and read back\n", len(m.Files))
	return nil
}
