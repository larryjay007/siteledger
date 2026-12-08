// Command server starts the HTTP API.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"siteledger/internal/config"
	"siteledger/internal/httpapi"
)

func main() {
	cfg := config.Load()

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: httpapi.NewRouter(),
		// Without a limit, a client that opens a connection and never finishes sending
		// its headers holds that connection forever. Always set these.
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// ctx is cancelled when the process receives Ctrl+C or a termination signal, which
	// is how a hosting platform asks a service to stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
