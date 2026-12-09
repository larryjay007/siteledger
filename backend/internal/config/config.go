// Package config reads the server's settings from environment variables.
//
// Why environment variables: they let the same program run on your laptop and on a
// server with different settings, and they keep secrets (database passwords, API keys)
// out of the source code and out of Git.
//
// For local development, settings can also live in a file called ".env" next to where you
// start the server. Git ignores that file. A real environment variable always wins over
// the file, so a hosting platform's settings are never overridden by a stray file.
package config

import (
	"bufio"
	"io"
	"os"
	"strconv"
	"strings"
)

// Config holds every setting the server needs.
type Config struct {
	// Port is the TCP port the HTTP server listens on.
	Port string
	// DatabaseURL is the PostgreSQL connection string. It contains the password, so it
	// must never be logged or sent to a browser.
	DatabaseURL string
	// StorageDir is the folder uploaded files are kept in. It must not be inside any
	// folder that a web server publishes.
	StorageDir string
	// StorageBackend is "local" (a folder on the server's disk) or "supabase" (a private Supabase Storage
	// bucket). It is explicit, never guessed from other settings: a host with an ephemeral disk must not
	// silently fall back to keeping files there.
	StorageBackend string
	// SupabaseURL, SupabaseBucket and SupabaseServiceKey locate the bucket. The service key is a secret
	// that can read and write every file: never log it or send it to a browser.
	SupabaseURL        string
	SupabaseBucket     string
	SupabaseServiceKey string
	// AllowedOrigins lists the web addresses (such as https://siteledger.vercel.app) whose pages may call
	// this API from a browser, comma separated. Empty means no other site may (the pages served by this
	// same server need no entry).
	AllowedOrigins []string
	// StaticDir is the folder holding the built frontend (index.html and assets). Empty means the
	// server only serves the API.
	StaticDir string
	// PdftotextPath is the program that reads text out of PDFs. The default finds it on PATH.
	PdftotextPath string
	// GeminiAPIKey is the model service's key. It is a secret: never log it or send it to a
	// browser. Empty means documents are stored and read for text but not sent to the model.
	GeminiAPIKey string
	// GeminiModel is the model that reads documents. It changes as Google retires models, so it
	// is a setting and not a constant.
	GeminiModel string
	// InvestigatorDailyCalls is the most model calls the Investigator agent may use in 24 hours, shared by
	// every visitor. One investigation uses up to six. The free model quota is small and is also what reads
	// documents, so this keeps investigations from using all of it. 0 switches investigations off.
	InvestigatorDailyCalls int
}

// Load reads the settings, using ".env" in the current directory if it exists.
func Load() Config {
	return loadFrom(".env")
}

// loadFrom is Load with the file path as a parameter, so tests can use a temporary file.
func loadFrom(path string) Config {
	loadDotEnvFile(path)
	return Config{
		Port:                   getenv("PORT", "8080"),
		DatabaseURL:            getenv("DATABASE_URL", ""),
		StorageDir:             getenv("STORAGE_DIR", "storage"),
		StorageBackend:         getenv("STORAGE_BACKEND", "local"),
		SupabaseURL:            getenv("SUPABASE_URL", ""),
		SupabaseBucket:         getenv("SUPABASE_BUCKET", "siteledger-docs"),
		SupabaseServiceKey:     getenv("SUPABASE_SERVICE_KEY", ""),
		AllowedOrigins:         splitList(getenv("ALLOWED_ORIGINS", "")),
		StaticDir:              getenv("STATIC_DIR", ""),
		PdftotextPath:          getenv("PDFTOTEXT_PATH", "pdftotext"),
		GeminiAPIKey:           getenv("GEMINI_API_KEY", ""),
		GeminiModel:            getenv("GEMINI_MODEL", "gemini-3.1-flash-lite"),
		InvestigatorDailyCalls: getenvInt("INVESTIGATOR_DAILY_CALLS", 10),
	}
}

// loadDotEnvFile copies the entries of a .env file into the process environment, except
// for names that are already set. A missing or unreadable file is not an error: in
// production there is no file and the environment is the only source.
func loadDotEnvFile(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	entries, err := parseDotEnv(file)
	if err != nil {
		return
	}
	for key, value := range entries {
		if _, alreadySet := os.LookupEnv(key); !alreadySet {
			os.Setenv(key, value)
		}
	}
}

// parseDotEnv reads lines of the form KEY=value.
//
// Blank lines, lines starting with "#" and lines without a name before the "=" are
// skipped. Only the first "=" separates the name from the value, so a value such as a
// database URL may contain more of them. One pair of matching quotes around a value is
// removed.
func parseDotEnv(r io.Reader) (map[string]string, error) {
	entries := make(map[string]string)
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !found || key == "" {
			continue
		}
		entries[key] = unquote(strings.TrimSpace(value))
	}
	return entries, scanner.Err()
}

// unquote removes one pair of matching single or double quotes around s.
func unquote(s string) string {
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if first == last && (first == '"' || first == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

// getenv returns the value of an environment variable, or fallback when it is empty.
func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// getenvInt reads a whole number setting. A missing, malformed or negative value gives the fallback, so a
// typo cannot silently change a limit to something surprising.
func getenvInt(key string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

// splitList turns "a, b ,,c" into ["a" "b" "c"]. A trailing slash is removed from each item, because a
// browser's Origin header never has one.
func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimRight(strings.TrimSpace(part), "/")
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
