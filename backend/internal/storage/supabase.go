package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// maxSupabaseObject caps what one Put will hold in memory. The upload handler already refuses files over
// 20 MB; this is a second wall so a mistake elsewhere cannot make the server read without limit.
// (Supabase's free plan refuses files over 50 MB anyway.)
const maxSupabaseObject = 50 << 20

var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,62}$`)

// Supabase keeps files in a private Supabase Storage bucket, through its REST API.
//
// The key is the project's service-role (secret) key. It lives only on the server: it can read and
// write every file, so it must never reach a browser, a log or Git. The bucket must be PRIVATE:
// files are only ever served through our API, which checks the project and document first.
type Supabase struct {
	baseURL string // e.g. https://abcd.supabase.co, no trailing slash
	bucket  string
	key     string
	client  *http.Client
}

// NewSupabase checks the settings and returns a store for the bucket. It makes no network call,
// so a wrong key shows up on the first upload; the deployment guide has a check for it.
func NewSupabase(projectURL, bucket, serviceKey string) (*Supabase, error) {
	u, err := url.Parse(strings.TrimSpace(projectURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("SUPABASE_URL must look like https://<project>.supabase.co")
	}
	if !bucketName.MatchString(bucket) {
		return nil, errors.New("SUPABASE_BUCKET must be a lower-case bucket name such as siteledger-docs")
	}
	if strings.TrimSpace(serviceKey) == "" {
		return nil, errors.New("SUPABASE_SERVICE_KEY is not set")
	}
	return &Supabase{
		baseURL: strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"),
		bucket:  bucket,
		key:     strings.TrimSpace(serviceKey),
		client:  &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (s *Supabase) objectURL(name string) (string, error) {
	if !safeName.MatchString(name) {
		return "", fmt.Errorf("unsafe stored file name %q", name)
	}
	return s.baseURL + "/storage/v1/object/" + s.bucket + "/" + name, nil
}

// do sends one request. Errors never include the key; the response text is cut short.
func (s *Supabase) do(ctx context.Context, method, target, contentType string, body []byte) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, err
	}
	// The new "sb_secret_..." keys are sent in apikey only; the older service_role keys are JWTs
	// (they start "eyJ") and are also sent as a bearer token.
	req.Header.Set("apikey", s.key)
	if strings.HasPrefix(s.key, "eyJ") {
		req.Header.Set("Authorization", "Bearer "+s.key)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if method == http.MethodPost {
		req.Header.Set("x-upsert", "false") // never overwrite: names are unique
	}
	resp, err := s.client.Do(req)
	if err != nil {
		// A *url.Error holds the URL, which is not secret; the key is only in headers.
		return nil, fmt.Errorf("reaching file storage: %w", err)
	}
	return resp, nil
}

func failure(action string, resp *http.Response) error {
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	return fmt.Errorf("file storage %s failed: status %d: %s", action, resp.StatusCode, strings.TrimSpace(string(snippet)))
}

// isMissing recognises "no such object". Supabase has answered this both with 404 and with 400
// carrying a 404 in the body, so both are accepted. A missing BUCKET is a setting mistake, not a
// missing file, so it is not accepted here: it must show up as an error.
func isMissing(resp *http.Response, body []byte) bool {
	lower := bytes.ToLower(body)
	if bytes.Contains(lower, []byte("bucket")) {
		return false
	}
	if resp.StatusCode == http.StatusNotFound {
		return true
	}
	return resp.StatusCode == http.StatusBadRequest &&
		(bytes.Contains(body, []byte(`"404"`)) || bytes.Contains(lower, []byte("not_found")) || bytes.Contains(lower, []byte("not found")))
}

// Check proves the settings work: it stores a tiny file, reads it back and deletes it. The server runs it
// at start-up so a wrong URL, bucket or key shows up in the logs at once, with the reason, instead of as
// "file missing" on a user's screen. The key never appears in the error.
func (s *Supabase) Check(ctx context.Context) error {
	name, err := NewName("pdf")
	if err != nil {
		return err
	}
	probe := []byte("%PDF-1.4 SiteLedger start-up check")
	if err := s.Put(ctx, name, bytes.NewReader(probe)); err != nil {
		return fmt.Errorf("cannot store a file: %w", err)
	}
	defer s.Delete(context.Background(), name)
	f, err := s.Open(ctx, name)
	if err != nil {
		return fmt.Errorf("stored a file but cannot read it back: %w", err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, probe) {
		return errors.New("the file read back is not what was stored")
	}
	return nil
}

// contentTypeFor labels a stored object by its name's extension, which the server chose itself
// after checking the file's content (see storage.NewName). The server serves files with its own
// type header, so this label only keeps the bucket tidy.
func contentTypeFor(name string) string {
	switch {
	case strings.HasSuffix(name, ".jpg"):
		return "image/jpeg"
	case strings.HasSuffix(name, ".png"):
		return "image/png"
	}
	return "application/pdf"
}

// Put uploads the whole file or nothing: Supabase stores an object only when the upload completes.
func (s *Supabase) Put(ctx context.Context, name string, r io.Reader) error {
	target, err := s.objectURL(name)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(&ctxReader{ctx: ctx, r: r}, maxSupabaseObject+1))
	if err != nil {
		return fmt.Errorf("reading the file to store: %w", err)
	}
	if len(data) > maxSupabaseObject {
		return errors.New("file is too large to store")
	}
	resp, err := s.do(ctx, http.MethodPost, target, contentTypeFor(name), data)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return failure("upload", resp)
	}
	return nil
}

// Open downloads the file. Files are small (20 MB at most), so it is held in memory, which gives the
// caller the seekable reader that range requests and ServeContent need.
func (s *Supabase) Open(ctx context.Context, name string) (io.ReadSeekCloser, error) {
	target, err := s.objectURL(name)
	if err != nil {
		return nil, err
	}
	resp, err := s.do(ctx, http.MethodGet, target, "", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		if isMissing(resp, snippet) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("file storage download failed: status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSupabaseObject+1))
	if err != nil {
		return nil, fmt.Errorf("downloading the file: %w", err)
	}
	if len(data) > maxSupabaseObject {
		return nil, errors.New("stored file is larger than expected")
	}
	return nopCloser{bytes.NewReader(data)}, nil
}

// Delete removes the file. A file that is already gone is not an error.
func (s *Supabase) Delete(ctx context.Context, name string) error {
	target, err := s.objectURL(name)
	if err != nil {
		return err
	}
	resp, err := s.do(ctx, http.MethodDelete, target, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	if isMissing(resp, snippet) {
		return nil
	}
	return fmt.Errorf("file storage delete failed: status %d: %s", resp.StatusCode, strings.TrimSpace(string(snippet)))
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }
