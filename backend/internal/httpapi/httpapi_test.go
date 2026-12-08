package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func serve(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("response is not valid JSON: %v (body: %q)", err, rec.Body.String())
	}
	return body
}

func TestHealthReportsOK(t *testing.T) {
	rec := serve(NewRouter(Deps{}), http.MethodGet, "/api/health", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	body := decode(t, rec)
	if body["status"] != "ok" {
		t.Errorf(`status field = %v, want "ok"`, body["status"])
	}
	if _, present := body["database"]; present {
		t.Error("with no database configured the response should not mention one")
	}
}

func TestHealthReportsDatabaseUp(t *testing.T) {
	rec := serve(NewRouter(Deps{Database: fakePinger{}}), http.MethodGet, "/api/health", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := decode(t, rec); body["database"] != "ok" {
		t.Errorf(`database field = %v, want "ok"`, body["database"])
	}
}

func TestHealthReportsDatabaseDownWithoutLeakingDetails(t *testing.T) {
	secret := "connection refused to db.internal.example:5432 as siteledger"
	rec := serve(NewRouter(Deps{Database: fakePinger{err: errors.New(secret)}}), http.MethodGet, "/api/health", "")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	body := decode(t, rec)
	if body["database"] != "unavailable" || body["status"] != "degraded" {
		t.Errorf("body = %v, want a degraded status with the database unavailable", body)
	}
	if strings.Contains(rec.Body.String(), "internal.example") {
		t.Error("the response leaked the database error text")
	}
}

func TestHealthRejectsOtherMethods(t *testing.T) {
	rec := serve(NewRouter(Deps{}), http.MethodPost, "/api/health", "")

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestUnknownPathIsNotFound(t *testing.T) {
	rec := serve(NewRouter(Deps{}), http.MethodGet, "/api/nothing-here", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestProjectRoutesAreAbsentWithoutAStore(t *testing.T) {
	rec := serve(NewRouter(Deps{}), http.MethodGet, "/api/projects", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d when no project store is configured", rec.Code, http.StatusNotFound)
	}
}
