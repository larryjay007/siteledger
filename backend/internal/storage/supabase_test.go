package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeSupabase imitates the three Storage calls we use, and records the headers it was sent.
type fakeSupabase struct {
	mu      sync.Mutex
	objects map[string][]byte
	headers []http.Header
	// missingAs400 makes a missing object answer 400 with a 404 in the body, as Supabase sometimes does.
	missingAs400 bool
}

func (f *fakeSupabase) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.headers = append(f.headers, r.Header.Clone())
	const prefix = "/storage/v1/object/docs/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.Error(w, "bad path", http.StatusTeapot)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, prefix)
	switch r.Method {
	case http.MethodPost:
		if _, exists := f.objects[name]; exists {
			http.Error(w, `{"statusCode":"409","error":"Duplicate"}`, http.StatusConflict)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.objects[name] = b
		w.Write([]byte(`{"Key":"docs/` + name + `"}`))
	case http.MethodGet:
		b, ok := f.objects[name]
		if !ok {
			if f.missingAs400 {
				http.Error(w, `{"statusCode":"404","error":"not_found","message":"Object not found"}`, http.StatusBadRequest)
			} else {
				http.Error(w, `{"error":"not_found"}`, http.StatusNotFound)
			}
			return
		}
		w.Write(b)
	case http.MethodDelete:
		if _, ok := f.objects[name]; !ok {
			http.Error(w, `{"error":"not_found"}`, http.StatusNotFound)
			return
		}
		delete(f.objects, name)
		w.Write([]byte(`{"message":"Successfully deleted"}`))
	}
}

func newSupabaseFake(t *testing.T, key string) (*Supabase, *fakeSupabase) {
	t.Helper()
	fake := &fakeSupabase{objects: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	s, err := NewSupabase(srv.URL, "docs", key)
	if err != nil {
		t.Fatal(err)
	}
	return s, fake
}

func TestSupabasePutOpenDelete(t *testing.T) {
	s, _ := newSupabaseFake(t, "sb_secret_abc")
	ctx := context.Background()
	name, _ := NewName("pdf")

	if err := s.Put(ctx, name, strings.NewReader("%PDF-hello")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	f, err := s.Open(ctx, name)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, _ := io.ReadAll(f)
	// The reader must be seekable: http.ServeContent relies on it.
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		t.Errorf("Seek: %v", err)
	}
	f.Close()
	if string(got) != "%PDF-hello" {
		t.Errorf("read back %q", got)
	}
	if err := s.Delete(ctx, name); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Open(ctx, name); !errors.Is(err, ErrNotFound) {
		t.Errorf("Open after Delete = %v, want ErrNotFound", err)
	}
	if err := s.Delete(ctx, name); err != nil {
		t.Errorf("deleting a missing file should not fail: %v", err)
	}
}

func TestSupabaseMissingObjectAnsweredAs400IsStillNotFound(t *testing.T) {
	s, fake := newSupabaseFake(t, "sb_secret_abc")
	fake.missingAs400 = true
	name, _ := NewName("pdf")
	if _, err := s.Open(context.Background(), name); !errors.Is(err, ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestSupabaseNeverOverwritesAndReportsFailures(t *testing.T) {
	s, _ := newSupabaseFake(t, "sb_secret_abc")
	ctx := context.Background()
	name, _ := NewName("pdf")
	if err := s.Put(ctx, name, strings.NewReader("one")); err != nil {
		t.Fatal(err)
	}
	err := s.Put(ctx, name, strings.NewReader("two"))
	if err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("second Put error = %v, want a 409 failure", err)
	}
	f, _ := s.Open(ctx, name)
	got, _ := io.ReadAll(f)
	if string(got) != "one" {
		t.Errorf("the first file was overwritten: %q", got)
	}
}

func TestSupabaseServerDownIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	s, _ := NewSupabase(url, "docs", "sb_secret_abc")
	name, _ := NewName("pdf")
	if err := s.Put(context.Background(), name, strings.NewReader("x")); err == nil {
		t.Error("Put to an unreachable server should fail")
	}
}

func TestSupabaseKeyIsSentButNeverShownInErrors(t *testing.T) {
	const secret = "sb_secret_TOPSECRET"
	s, fake := newSupabaseFake(t, secret)
	name, _ := NewName("pdf")
	_ = s.Put(context.Background(), name, strings.NewReader("x"))
	_ = s.Put(context.Background(), name, strings.NewReader("y")) // forces an error
	if fake.headers[0].Get("apikey") != secret {
		t.Error("the key was not sent in the apikey header")
	}
	if fake.headers[0].Get("Authorization") != "" {
		t.Error("a non-JWT key must not be sent as a bearer token")
	}
	err := s.Put(context.Background(), name, strings.NewReader("z"))
	if err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Errorf("error leaks the key or is missing: %v", err)
	}

	// An older service_role key is a JWT and is also sent as a bearer token.
	s2, fake2 := newSupabaseFake(t, "eyJhbGciOi.payload.sig")
	_ = s2.Put(context.Background(), name, strings.NewReader("x"))
	if fake2.headers[0].Get("Authorization") != "Bearer eyJhbGciOi.payload.sig" {
		t.Errorf("JWT key not sent as bearer: %q", fake2.headers[0].Get("Authorization"))
	}
}

func TestSupabaseRefusesUnsafeNamesAndBadSettings(t *testing.T) {
	s, _ := newSupabaseFake(t, "k")
	for _, name := range []string{"", "../x", "a/b", "abc"} {
		if err := s.Put(context.Background(), name, strings.NewReader("x")); err == nil {
			t.Errorf("Put(%q) should be refused", name)
		}
	}
	for _, c := range [][3]string{{"", "docs", "k"}, {"ftp://x", "docs", "k"}, {"https://x.supabase.co", "Bad Bucket", "k"}, {"https://x.supabase.co", "docs", ""}} {
		if _, err := NewSupabase(c[0], c[1], c[2]); err == nil {
			t.Errorf("NewSupabase(%q, %q, key) should fail", c[0], c[1])
		}
	}
}

func TestSupabaseCheckPassesAndCleansUp(t *testing.T) {
	s, fake := newSupabaseFake(t, "sb_secret_abc")
	if err := s.Check(context.Background()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(fake.objects) != 0 {
		t.Errorf("the check left %d file(s) behind", len(fake.objects))
	}
}

func TestSupabaseCheckSaysWhyWhenTheBucketIsWrong(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"statusCode":"404","error":"Bucket not found","message":"Bucket not found"}`, http.StatusBadRequest)
	}))
	defer srv.Close()
	s, _ := NewSupabase(srv.URL, "docs", "sb_secret_TOPSECRET")
	err := s.Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Bucket not found") || strings.Contains(err.Error(), "TOPSECRET") {
		t.Errorf("error = %v", err)
	}
	// And a download from a missing bucket must be an error, not "the file is missing".
	name, _ := NewName("pdf")
	if _, err := s.Open(context.Background(), name); errors.Is(err, ErrNotFound) || err == nil {
		t.Errorf("Open on a missing bucket = %v, want a real error", err)
	}
}

func TestStoredObjectsAreLabelledByTheirType(t *testing.T) {
	cases := map[string]string{
		"0123abcd.pdf": "application/pdf",
		"0123abcd.jpg": "image/jpeg",
		"0123abcd.png": "image/png",
		"0123abcd":     "application/pdf",
	}
	for name, want := range cases {
		if got := contentTypeFor(name); got != want {
			t.Errorf("contentTypeFor(%q) = %q, want %q", name, got, want)
		}
	}
}
