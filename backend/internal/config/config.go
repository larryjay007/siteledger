// Package config reads the server's settings from environment variables.
//
// Why environment variables: they let the same program run on your laptop and on a
// server with different settings, and they keep secrets (database passwords, API keys)
// out of the source code and out of Git.
package config

import "os"

// Config holds every setting the server needs.
type Config struct {
	// Port is the TCP port the HTTP server listens on.
	Port string
}

// Load reads the settings from the environment, using a safe default when a variable
// is not set.
func Load() Config {
	return Config{
		Port: getenv("PORT", "8080"),
	}
}

// getenv returns the value of an environment variable, or fallback when it is empty.
func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
