package storage

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newLocal(t *testing.T) *Local {
	t.Helper()
	l, err := NewLocal(filepath.Join(t.TempDir(), "files"))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestPutOpenDelete(t *testing.T) {
	l := newLocal(t)
	ctx := context.Background()
	name, err := NewName("pdf")
	if err != nil {
		t.Fatal(err)
	}

	if err := l.Put(ctx, name, strings.NewReader("hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	f, err := l.Open(ctx, name)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if string(got) != "hello" {
		t.Errorf("read back %q, want hello", got)
	}

	if err := l.Delete(ctx, name); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := l.Open(ctx, name); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open after Delete error = %v, want ErrNotFound", err)
	}
	if err := l.Delete(ctx, name); err != nil {
		t.Errorf("deleting a missing file should not fail: %v", err)
	}
}

func TestUnsafeNamesAreRefused(t *testing.T) {
	l := newLocal(t)
	ctx := context.Background()
	for _, name := range []string{
		"", "../secret", "..\\secret", "a/b", "/etc/passwd", ".hidden",
		"C:\\windows\\system.ini", "abc", "0123456789abcdef.pdf/../x",
		"0123456789ABCDEF0123456789ABCDEF.pdf", // upper case is not something we generate
	} {
		if err := l.Put(ctx, name, strings.NewReader("x")); err == nil {
			t.Errorf("Put(%q) was accepted", name)
		}
		if _, err := l.Open(ctx, name); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("Open(%q) error = %v, want a refusal", name, err)
		}
		if err := l.Delete(ctx, name); err == nil {
			t.Errorf("Delete(%q) was accepted", name)
		}
	}
}

type failingReader struct{ n int }

func (f *failingReader) Read(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("connection reset")
	}
	f.n--
	return copy(p, bytes.Repeat([]byte("x"), 10)), nil
}

func TestFailedPutLeavesNothingBehind(t *testing.T) {
	l := newLocal(t)
	name, _ := NewName("pdf")
	if err := l.Put(context.Background(), name, &failingReader{n: 3}); err == nil {
		t.Fatal("expected the failing reader to fail the Put")
	}
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the folder should be empty after a failed Put, found %d entries", len(entries))
	}
}

func TestCancelledPutLeavesNothingBehind(t *testing.T) {
	l := newLocal(t)
	name, _ := NewName("pdf")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.Put(ctx, name, strings.NewReader("data")); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if entries, _ := os.ReadDir(l.dir); len(entries) != 0 {
		t.Errorf("folder not empty after a cancelled Put: %d entries", len(entries))
	}
}

func TestNewNameIsRandomAndSafe(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		n, err := NewName("pdf")
		if err != nil {
			t.Fatal(err)
		}
		if !safeName.MatchString(n) {
			t.Fatalf("generated name %q is not accepted by the storage itself", n)
		}
		if seen[n] {
			t.Fatalf("duplicate name %q", n)
		}
		seen[n] = true
	}
	if _, err := NewName("../x"); err == nil {
		t.Error("an extension with a path in it was accepted")
	}
}
