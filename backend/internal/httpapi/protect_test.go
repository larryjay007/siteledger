package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func ok200() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
}

func do(h http.Handler, method, path, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	if ip != "" {
		req.Header.Set("CF-Connecting-IP", ip)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSecurityHeadersAreSetAndFramingIsNotForbidden(t *testing.T) {
	rec := do(withSecurityHeaders(ok200()), "GET", "/api/health", "")
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers missing: %v", rec.Header())
	}
	if rec.Header().Get("X-Frame-Options") != "" {
		t.Fatal("framing must stay possible: the review page frames the stored PDF")
	}
}

func TestExpensiveLimitStopsUploadsButNotReads(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	l := newLimiter(rateLimits{Expensive: []limit{{Max: 2, Window: time.Hour}}}, clock.now)
	h := withRateLimit(l, ok200())
	up := "/api/projects/p1/documents"
	if do(h, "POST", up, "1.1.1.1").Code != 200 || do(h, "POST", up, "1.1.1.1").Code != 200 {
		t.Fatal("first two uploads should pass")
	}
	rec := do(h, "POST", up, "1.1.1.1")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("third upload should be refused with Retry-After, got %d", rec.Code)
	}
	if do(h, "POST", up, "2.2.2.2").Code != 200 {
		t.Fatal("another visitor must not be affected")
	}
	if do(h, "GET", up, "1.1.1.1").Code != 200 {
		t.Fatal("reading the list must never be limited")
	}
	if do(h, "POST", "/api/projects/p1/documents/d1/extract", "1.1.1.1").Code != http.StatusTooManyRequests {
		t.Fatal("asking for a re-read counts against the same limit")
	}
	clock.t = clock.t.Add(61 * time.Minute)
	if do(h, "POST", up, "1.1.1.1").Code != 200 {
		t.Fatal("the window should have passed")
	}
}

func TestOrdinaryEditsAreNotCountedAsExpensive(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	l := newLimiter(rateLimits{Expensive: []limit{{Max: 1, Window: time.Hour}}}, clock.now)
	h := withRateLimit(l, ok200())
	for i := 0; i < 5; i++ {
		if do(h, "PUT", "/api/projects/p1/documents/d1/fields/supplier_name", "1.1.1.1").Code != 200 {
			t.Fatal("a field edit must not use the upload allowance")
		}
		if do(h, "POST", "/api/projects/p1/documents/d1/verify", "1.1.1.1").Code != 200 {
			t.Fatal("confirming must not use the upload allowance")
		}
	}
}

func TestWriteLimitAppliesToEditsOnly(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	l := newLimiter(rateLimits{Writes: []limit{{Max: 3, Window: time.Minute}}}, clock.now)
	h := withRateLimit(l, ok200())
	for i := 0; i < 3; i++ {
		if do(h, "PUT", "/api/projects/p1/documents/d1/type", "9.9.9.9").Code != 200 {
			t.Fatal("within the limit")
		}
	}
	if do(h, "DELETE", "/api/projects/p1/documents/d1/line-items/i1", "9.9.9.9").Code != http.StatusTooManyRequests {
		t.Fatal("fourth write in a minute should be refused")
	}
	for i := 0; i < 50; i++ {
		if do(h, "GET", "/api/projects", "9.9.9.9").Code != 200 {
			t.Fatal("reads are never limited")
		}
	}
}

func TestRefusedRequestsAreNotRecorded(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	l := newLimiter(rateLimits{Writes: []limit{{Max: 1, Window: time.Minute}}}, clock.now)
	h := withRateLimit(l, ok200())
	do(h, "PUT", "/x", "7.7.7.7")
	for i := 0; i < 10; i++ {
		do(h, "PUT", "/x", "7.7.7.7") // refused each time
	}
	clock.t = clock.t.Add(61 * time.Second)
	if do(h, "PUT", "/x", "7.7.7.7").Code != 200 {
		t.Fatal("hammering while refused must not extend the wait")
	}
}

func TestClientAddressPrefersProxyHeader(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:4444"
	if clientAddress(r) != "10.0.0.5" {
		t.Fatalf("got %q", clientAddress(r))
	}
	r.Header.Set("CF-Connecting-IP", "203.0.113.9")
	if clientAddress(r) != "203.0.113.9" {
		t.Fatalf("got %q", clientAddress(r))
	}
}

// Copying the demo stores a copy of every file in it, so it counts against the same allowance as
// uploads and cannot be used to fill the free storage.
func TestCopyingTheDemoUsesTheExpensiveAllowance(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	l := newLimiter(rateLimits{Expensive: []limit{{Max: 2, Window: time.Hour}}}, clock.now)
	h := withRateLimit(l, ok200())
	cp := "/api/projects/p1/copy"
	for i := 0; i < 2; i++ {
		if do(h, "POST", cp, "1.1.1.1").Code != 200 {
			t.Fatalf("copy %d should be allowed", i+1)
		}
	}
	if do(h, "POST", cp, "1.1.1.1").Code != 429 {
		t.Fatal("a third copy within the hour should be refused")
	}
}
