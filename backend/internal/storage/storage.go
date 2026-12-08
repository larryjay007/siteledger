// Package storage keeps the bytes of uploaded files.
//
// The rest of the program talks to the Storage interface, never to the disk directly.
// That keeps the choice of where files live in one place: today a folder on the server's
// disk, later possibly object storage such as S3, without touching the upload code.
package storage

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound means no file is stored under that name.
var ErrNotFound = errors.New("stored file not found")

// Storage saves, reads and deletes files by name.
//
// The names are made by the program (random, see NewName), never taken from a user, so a
// request cannot ask for "../../etc/passwd". Implementations still refuse unsafe names.
type Storage interface {
	// Put stores everything read from r under name. It never leaves a half-written file
	// under that name: either the whole file is stored or nothing is.
	Put(ctx context.Context, name string, r io.Reader) error
	// Open returns the stored file. The caller must close it.
	Open(ctx context.Context, name string) (io.ReadSeekCloser, error)
	// Delete removes the file. Deleting a file that is already gone is not an error.
	Delete(ctx context.Context, name string) error
}
