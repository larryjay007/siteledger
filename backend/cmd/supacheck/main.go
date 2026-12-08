// Command supacheck checks a Supabase project before the app is deployed to it:
// it reads backend/.env.supabase, connects to the database, optionally applies the migrations, and
// proves the storage bucket works and is private. It prints names and lengths of settings, never values.
//
//	go run ./cmd/supacheck            (checks only)
//	go run ./cmd/supacheck -migrate   (also creates the tables)
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"siteledger/internal/storage"
	"siteledger/internal/store"
)

func main() {
	migrate := flag.Bool("migrate", false, "also apply the database migrations")
	file := flag.String("file", ".env.supabase", "settings file")
	flag.Parse()
	if !run(*file, *migrate) {
		os.Exit(1)
	}
}

func say(ok bool, format string, args ...any) bool {
	mark := "OK   "
	if !ok {
		mark = "FAIL "
	}
	fmt.Printf("%s%s\n", mark, fmt.Sprintf(format, args...))
	return ok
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

func run(path string, migrate bool) bool {
	env, err := readEnv(path)
	if err != nil {
		return say(false, "cannot read %s: %v", path, err)
	}
	good := true
	for _, name := range []string{"SUPABASE_DATABASE_URL", "SUPABASE_URL", "SUPABASE_SERVICE_KEY", "SUPABASE_BUCKET"} {
		v := env[name]
		good = say(v != "", "%s is set (%d characters)", name, len(v)) && good
		if strings.ContainsAny(v, "\"' ") {
			good = say(false, "%s contains a quote or a space: remove it", name) && good
		}
	}
	if !good {
		return false
	}

	// 1. The database address: the direct host is IPv6 only, which Render's free tier cannot reach.
	u, err := url.Parse(env["SUPABASE_DATABASE_URL"])
	if err != nil || u.Host == "" || u.User == nil {
		return say(false, "SUPABASE_DATABASE_URL is not a valid connection string (a password with symbols such as @ / # must be percent-encoded: use letters and digits only)")
	}
	switch {
	case strings.HasPrefix(u.Hostname(), "db.") && strings.HasSuffix(u.Hostname(), ".supabase.co"):
		return say(false, "this is the DIRECT address (IPv6 only). Use the Session pooler string from Connect instead")
	case u.Port() == "6543":
		say(true, "port 6543 is the transaction pooler: it works, but the session pooler (port 5432) is preferred")
	case u.Port() != "5432":
		say(false, "unexpected port %q", u.Port())
	default:
		say(true, "using the session pooler address (%s:%s)", u.Hostname(), u.Port())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// 2. The database.
	pool, err := store.ConnectWithRetry(ctx, env["SUPABASE_DATABASE_URL"], 3, 4*time.Second, func(f string, a ...any) { fmt.Printf("     "+f+"\n", a...) })
	if err != nil {
		say(false, "cannot reach the database: %v", err)
		fmt.Println("     Common causes: wrong password, project still being created (wait 2 minutes), project paused, or a typo in the address.")
		return false
	}
	defer pool.Close()
	var version string
	if err := pool.QueryRow(ctx, "SHOW server_version").Scan(&version); err != nil {
		return say(false, "connected, but a query failed: %v", err)
	}
	say(true, "database reachable, PostgreSQL %s", version)
	if migrate {
		if err := store.Migrate(ctx, pool); err != nil {
			return say(false, "migrations failed: %v", err)
		}
		var n int
		_ = pool.QueryRow(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&n)
		say(true, "migrations applied; the public schema now has %d tables", n)
	}

	// 3. Storage: write, read back, check the bucket is private, delete.
	files, err := storage.NewSupabase(env["SUPABASE_URL"], env["SUPABASE_BUCKET"], env["SUPABASE_SERVICE_KEY"])
	if err != nil {
		return say(false, "storage settings: %v", err)
	}
	name, _ := storage.NewName("pdf")
	payload := []byte("%PDF-1.4 SiteLedger storage check (SYNTHETIC)")
	if err := files.Put(ctx, name, bytes.NewReader(payload)); err != nil {
		say(false, "upload failed: %v", err)
		fmt.Println("     Common causes: the bucket does not exist or is spelled differently, or the key is not the SECRET key.")
		return false
	}
	say(true, "uploaded a test file to the bucket")
	defer files.Delete(context.Background(), name)
	f, err := files.Open(ctx, name)
	if err != nil {
		return say(false, "read back failed: %v", err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	say(bytes.Equal(got, payload), "the file read back is identical (%d bytes)", len(got))

	// Anyone on the internet asking for the public address must NOT get the file.
	pub := strings.TrimRight(env["SUPABASE_URL"], "/") + "/storage/v1/object/public/" + env["SUPABASE_BUCKET"] + "/" + name
	resp, err := http.Get(pub)
	if err != nil {
		say(false, "could not test whether the bucket is private: %v", err)
	} else {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
		resp.Body.Close()
		isPublic := resp.StatusCode == 200 && bytes.Equal(body, payload)
		if isPublic {
			say(false, "THE BUCKET IS PUBLIC: anyone with a file's address can download it. Turn off \"Public bucket\" in Storage > the bucket's settings")
			good = false
		} else {
			say(true, "the bucket is private (public address answered %d)", resp.StatusCode)
		}
	}
	if err := files.Delete(ctx, name); err != nil {
		say(false, "cleanup failed: %v", err)
	} else {
		say(true, "test file deleted")
	}
	return good
}
