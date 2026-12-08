package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func corsHandler() http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	return withCORS([]string{"https://siteledger.vercel.app"}, inner)
}

func doCORS(h http.Handler, method, origin string, extra map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/projects", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAnAllowedOriginIsAnswered(t *testing.T) {
	rec := doCORS(corsHandler(), "GET", "https://siteledger.vercel.app", nil)
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://siteledger.vercel.app" || rec.Body.String() != "ok" {
		t.Errorf("headers = %v body = %q", rec.Header(), rec.Body)
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Error("credentials must not be allowed")
	}
}

func TestAnUnknownOriginGetsNoPermission(t *testing.T) {
	rec := doCORS(corsHandler(), "GET", "https://evil.example", nil)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("an unlisted origin was allowed: %v", rec.Header())
	}
	// A near miss must not match either.
	for _, o := range []string{"https://siteledger.vercel.app.evil.example", "http://siteledger.vercel.app", "*"} {
		if doCORS(corsHandler(), "GET", o, nil).Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("origin %q was allowed", o)
		}
	}
}

func TestPreflightForAnAllowedOriginAnswersWithoutReachingTheAPI(t *testing.T) {
	rec := doCORS(corsHandler(), "OPTIONS", "https://siteledger.vercel.app",
		map[string]string{"Access-Control-Request-Method": "PUT", "Access-Control-Request-Headers": "content-type"})
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("status = %d body = %q", rec.Code, rec.Body)
	}
	if rec.Header().Get("Access-Control-Allow-Methods") == "" || rec.Header().Get("Access-Control-Allow-Headers") != "Content-Type" {
		t.Errorf("headers = %v", rec.Header())
	}
}

func TestPreflightForAnUnknownOriginIsRefused(t *testing.T) {
	rec := doCORS(corsHandler(), "OPTIONS", "https://evil.example", map[string]string{"Access-Control-Request-Method": "PUT"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

func TestRequestsWithoutAnOriginAndAnEmptyListPassThrough(t *testing.T) {
	if rec := doCORS(corsHandler(), "GET", "", nil); rec.Body.String() != "ok" || rec.Header().Get("Vary") != "" {
		t.Errorf("no-Origin request changed: %v %q", rec.Header(), rec.Body)
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	if rec := doCORS(withCORS(nil, inner), "GET", "https://siteledger.vercel.app", nil); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("with no allowed origins nothing may be allowed")
	}
}
