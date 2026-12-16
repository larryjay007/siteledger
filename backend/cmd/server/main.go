// Command server starts the HTTP API.
package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"siteledger/internal/agent"
	"siteledger/internal/config"
	"siteledger/internal/httpapi"
	"siteledger/internal/llm"
	"siteledger/internal/pdftext"
	"siteledger/internal/photo"
	"siteledger/internal/pipeline"
	"siteledger/internal/storage"
	"siteledger/internal/store"
)

func main() {
	cfg := config.Load()
	if cfg.DatabaseURL == "" {
		log.Fatal("DATABASE_URL is not set. Run scripts/setup-db.ps1 to create backend/.env, or set the variable.")
	}

	// ctx is cancelled when the process receives Ctrl+C or a termination signal, which
	// is how a hosting platform asks a service to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Only the error is logged, never cfg.DatabaseURL: it contains the password.
	// On a hosted platform the database can still be waking up, so a few early failures are retried.
	pool, err := store.ConnectWithRetry(ctx, cfg.DatabaseURL, 6, 5*time.Second, log.Printf)
	if err != nil {
		log.Fatalf("starting: %v", err)
	}
	defer pool.Close()

	// Bring the schema up to date before serving, so a request never meets a missing table.
	if err := store.Migrate(ctx, pool); err != nil {
		log.Fatalf("starting: %v", err)
	}
	db := store.New(pool)

	// Nothing can be running when the server has only just started, so an investigation still marked
	// "running" was cut short by a restart. Say so, and free the single place for the next one.
	if n, err := db.InterruptRunningInvestigations(ctx); err != nil {
		log.Printf("WARNING: could not mark interrupted investigations: %v", err)
	} else if n > 0 {
		log.Printf("%d investigation(s) were cut short by the restart and are marked interrupted", n)
	}

	// Without pdftotext, uploads still work but no text is read. Say so at startup, where it
	// is easy to see, instead of leaving it to be discovered through failed uploads.
	if _, err := exec.LookPath(cfg.PdftotextPath); err != nil {
		log.Printf("WARNING: %q was not found, so uploaded PDFs cannot be read. Install Xpdf or Poppler, or set PDFTOTEXT_PATH.", cfg.PdftotextPath)
	}

	files := chooseStorage(cfg)

	// The model reads documents in the background, one at a time. Without a key the feature
	// is simply off: documents are stored and their text read, nothing more.
	var jobs httpapi.Jobs
	var photos httpapi.PhotoReader
	var investigator *httpapi.Investigator
	if cfg.GeminiAPIKey != "" {
		model := &llm.Gemini{APIKey: cfg.GeminiAPIKey, Model: cfg.GeminiModel}
		// 4 seconds between calls keeps a free account (about 15 requests a minute) within its limit.
		worker := pipeline.NewWorker(db, model, "gemini", cfg.GeminiModel, 4*time.Second)
		go worker.Run(ctx)
		worker.Resume(ctx)
		jobs = worker
		// Photos of pages (a handwritten receiving report) are written out by the same model.
		photos = &photo.Reader{Model: model}
		if cfg.InvestigatorDailyCalls > 0 {
			investigator = &httpapi.Investigator{Generator: &llm.Gemini{APIKey: cfg.GeminiAPIKey, Model: cfg.GeminiModel}, Config: agent.DefaultConfig(), DailyCalls: cfg.InvestigatorDailyCalls}
			log.Printf("the investigator may use up to %d model calls in 24 hours", cfg.InvestigatorDailyCalls)
		}
		log.Printf("documents will be read by the model %s", cfg.GeminiModel)
	} else {
		log.Print("GEMINI_API_KEY is not set: documents are stored but not read by the model.")
	}

	// With a built frontend folder the server serves the pages too.
	var web fs.FS
	if cfg.StaticDir != "" {
		if _, err := os.Stat(filepath.Join(cfg.StaticDir, "index.html")); err != nil {
			log.Fatalf("starting: STATIC_DIR %q has no index.html: build the frontend first (npm run build)", cfg.StaticDir)
		}
		web = os.DirFS(cfg.StaticDir)
		log.Printf("serving the web pages from %s", cfg.StaticDir)
	}

	srv := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: httpapi.NewRouter(httpapi.Deps{Projects: db, Documents: db, Files: files, Text: &pdftext.Pdftotext{Binary: cfg.PdftotextPath}, Photos: photos, Jobs: jobs, Matches: db,
			Copier: db, Discrepancies: db, Investigations: db, Investigator: investigator, Database: db, Web: web, AllowedOrigins: cfg.AllowedOrigins}),
		// Without a limit, a client that opens a connection and never finishes sending
		// its headers holds that connection forever. Always set these.
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// ListenAndServe blocks, so it runs in its own goroutine (a lightweight thread).
	// A channel carries its error back to main.
	serverErr := make(chan error, 1)
	go func() {
		log.Printf("API listening on http://localhost:%s", cfg.Port)
		serverErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		// ErrServerClosed is the normal result of a deliberate Shutdown, not a failure.
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server stopped unexpectedly: %v", err)
		}
	case <-ctx.Done():
		log.Print("shutting down")
		// Give requests already in progress a few seconds to finish.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown failed: %v", err)
		}
	}
}

// chooseStorage opens the file storage named by STORAGE_BACKEND. A wrong or incomplete setting stops the
// server at startup: a host whose disk is wiped on every restart must never quietly keep files there.
func chooseStorage(cfg config.Config) storage.Storage {
	switch cfg.StorageBackend {
	case "local":
		files, err := storage.NewLocal(cfg.StorageDir)
		if err != nil {
			log.Fatalf("starting: %v", err)
		}
		log.Printf("uploaded files are kept in the folder %s", cfg.StorageDir)
		return files
	case "supabase":
		files, err := storage.NewSupabase(cfg.SupabaseURL, cfg.SupabaseBucket, cfg.SupabaseServiceKey)
		if err != nil {
			log.Fatalf("starting: %v", err)
		}
		log.Printf("uploaded files are kept in the private Supabase bucket %q", cfg.SupabaseBucket)
		// Not fatal (the rest of the app still works), but loud: uploads and downloads will fail until it is fixed.
		checkCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := files.Check(checkCtx); err != nil {
			log.Printf("WARNING: the file storage check failed, so uploads and downloads will not work: %v. Check SUPABASE_URL, SUPABASE_BUCKET and SUPABASE_SERVICE_KEY (it must be the SECRET key).", err)
		} else {
			log.Print("file storage check passed (a test file was stored, read back and deleted)")
		}
		return files
	default:
		log.Fatalf("starting: STORAGE_BACKEND must be \"local\" or \"supabase\", not %q", cfg.StorageBackend)
		return nil
	}
}
