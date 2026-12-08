package storage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// safeName is the only shape of name the local storage accepts: lower-case hex, then an
// optional short extension. It has no slashes, no dots at the start and no "..", so a
// name can never point outside the storage folder.
var safeName = regexp.MustCompile(`^[0-9a-f]{16,64}(\.[a-z0-9]{1,8})?$`)

// NewName returns a fresh random name such as "3f9c...e1.pdf". 128 bits of randomness
// means two uploads never collide, and nobody can guess another file's name.
func NewName(extension string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("making a file name: %w", err)
	}
	name := hex.EncodeToString(buf)
	if extension != "" {
		name += "." + extension
	}
	if !safeName.MatchString(name) {
		return "", fmt.Errorf("extension %q is not allowed in a stored name", extension)
	}
	return name, nil
}

// Local stores files in one folder on the server's disk.
type Local struct {
	dir string
}

// NewLocal uses dir as the storage folder, creating it if needed. Keep it outside any
// folder the web server publishes: files are only ever served through the API, which
// decides who may see what.
func NewLocal(dir string) (*Local, error) {
	if dir == "" {
		return nil, errors.New("storage folder is not set")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving the storage folder: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("creating the storage folder: %w", err)
	}
	return &Local{dir: abs}, nil
}

func (l *Local) path(name string) (string, error) {
	if !safeName.MatchString(name) {
		return "", fmt.Errorf("unsafe stored file name %q", name)
	}
	return filepath.Join(l.dir, name), nil
}

// Put writes to a temporary file in the same folder and renames it into place when the
// copy has finished. A rename within one folder is atomic, so a crash or a cancelled
// upload leaves no half-written file under the real name.
func (l *Local) Put(ctx context.Context, name string, r io.Reader) (err error) {
	final, err := l.path(name)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(l.dir, ".upload-*")
	if err != nil {
		return fmt.Errorf("creating a temporary file: %w", err)
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	if _, err = io.Copy(tmp, &ctxReader{ctx: ctx, r: r}); err != nil {
		return fmt.Errorf("writing the file: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("flushing the file to disk: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("closing the file: %w", err)
	}
	if err = os.Rename(tmp.Name(), final); err != nil {
		return fmt.Errorf("moving the file into place: %w", err)
	}
	return nil
}

// Open returns the stored file for reading.
func (l *Local) Open(_ context.Context, name string) (io.ReadSeekCloser, error) {
	p, err := l.path(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("opening the file: %w", err)
	}
	return f, nil
}

// Delete removes the file. A missing file is not an error.
func (l *Local) Delete(_ context.Context, name string) error {
	p, err := l.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("deleting the file: %w", err)
	}
	return nil
}

// ctxReader stops a copy when the request is cancelled (the browser went away), so the
// server does not keep reading an upload nobody is sending any more.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
