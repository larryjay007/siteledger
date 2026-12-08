package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"siteledger/internal/store"
)

// fakeProjects is an in-memory stand-in for the database. It records what the handlers
// asked it to do, so tests can check that the handlers passed on clean values.
type fakeProjects struct {
	created  []createdCall
	list     []store.Project
	listErr  error
	getID    string
	getErr   error
	getValue store.Project
	failWith error
}

type createdCall struct{ name, description string }

func (f *fakeProjects) CreateProject(_ context.Context, name, description string) (store.Project, error) {
	if f.failWith != nil {
		return store.Project{}, f.failWith
	}
	f.created = append(f.created, createdCall{name, description})
	return store.Project{
		ID: "11111111-1111-1111-1111-111111111111", Name: name, Description: description,
		CreatedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}, nil
}

func (f *fakeProjects) ListProjects(context.Context) ([]store.Project, error) {
	return f.list, f.listErr
}

func (f *fakeProjects) GetProject(_ context.Context, id string) (store.Project, error) {
	f.getID = id
	return f.getValue, f.getErr
}

func TestCreateProjectSucceeds(t *testing.T) {
	fake := &fakeProjects{}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodPost, "/api/projects",
		`{"name":"  Lekki Phase 2  ","description":"  Four blocks of flats  "}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d (body %s)", rec.Code, http.StatusCreated, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/api/projects/11111111-1111-1111-1111-111111111111" {
		t.Errorf("Location = %q, want the new project's URL", got)
	}
	if len(fake.created) != 1 {
		t.Fatalf("store received %d create calls, want 1", len(fake.created))
	}
	// The handler must trim the text before it reaches the database.
	if fake.created[0] != (createdCall{"Lekki Phase 2", "Four blocks of flats"}) {
		t.Errorf("store received %+v, want trimmed values", fake.created[0])
	}
	body := decode(t, rec)
	if body["name"] != "Lekki Phase 2" || body["id"] == "" {
		t.Errorf("unexpected body: %v", body)
	}
}

func TestCreateProjectAllowsAnEmptyDescription(t *testing.T) {
	fake := &fakeProjects{}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodPost, "/api/projects", `{"name":"Site A"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
}

func TestCreateProjectCountsCharactersNotBytes(t *testing.T) {
	// 120 two-byte characters is 240 bytes but exactly the allowed 120 characters.
	name := strings.Repeat("é", 120)
	fake := &fakeProjects{}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodPost, "/api/projects", `{"name":"`+name+`"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("a name of 120 characters should be accepted, got status %d", rec.Code)
	}
}

func TestCreateProjectRejectsBadInput(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		wantStatus  int
		wantMessage string
	}{
		{"missing name", `{"description":"x"}`, 400, "Give the project a name."},
		{"blank name", `{"name":"   "}`, 400, "Give the project a name."},
		{"name too long", `{"name":"` + strings.Repeat("x", 121) + `"}`, 400, "at most 120 characters"},
		{"description too long", `{"name":"ok","description":"` + strings.Repeat("y", 2001) + `"}`, 400, "at most 2,000 characters"},
		{"not JSON", `this is not json`, 400, "not understood"},
		{"empty body", ``, 400, "not understood"},
		{"wrong type", `{"name":42}`, 400, "not understood"},
		{"unknown field", `{"name":"ok","descripton":"typo"}`, 400, "not understood"},
		{"two JSON values", `{"name":"a"}{"name":"b"}`, 400, "not understood"},
		{"too large", `{"name":"ok","description":"` + strings.Repeat("z", 70_000) + `"}`, 413, "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeProjects{}
			rec := serve(NewRouter(Deps{Projects: fake}), http.MethodPost, "/api/projects", tt.body)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if msg, _ := decode(t, rec)["error"].(string); !strings.Contains(msg, tt.wantMessage) {
				t.Errorf("error = %q, want it to contain %q", msg, tt.wantMessage)
			}
			if len(fake.created) != 0 {
				t.Error("a rejected request must never reach the store")
			}
		})
	}
}

func TestCreateProjectHidesStoreErrors(t *testing.T) {
	fake := &fakeProjects{failWith: errors.New(`pq: password authentication failed for user "siteledger"`)}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodPost, "/api/projects", `{"name":"Site A"}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "siteledger") {
		t.Errorf("the response leaked internal error text: %s", rec.Body.String())
	}
}

func TestListProjectsReturnsAnArrayEvenWhenEmpty(t *testing.T) {
	fake := &fakeProjects{list: []store.Project{}}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodGet, "/api/projects", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `"projects":[]`) {
		t.Errorf("body = %s, want an empty array and not null", rec.Body.String())
	}
}

func TestListProjectsReturnsWhatTheStoreHas(t *testing.T) {
	fake := &fakeProjects{list: []store.Project{{ID: "a", Name: "One"}, {ID: "b", Name: "Two"}}}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodGet, "/api/projects", "")

	body := decode(t, rec)
	projects, _ := body["projects"].([]any)
	if len(projects) != 2 {
		t.Fatalf("got %d projects, want 2 (body %s)", len(projects), rec.Body.String())
	}
}

func TestListProjectsStoreFailureIsAServerError(t *testing.T) {
	fake := &fakeProjects{listErr: errors.New("boom")}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodGet, "/api/projects", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if strings.Contains(rec.Body.String(), "boom") {
		t.Error("the response leaked the internal error")
	}
}

func TestGetProject(t *testing.T) {
	fake := &fakeProjects{getValue: store.Project{ID: "abc", Name: "Site A"}}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodGet, "/api/projects/abc", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if fake.getID != "abc" {
		t.Errorf("store was asked for %q, want the id from the path", fake.getID)
	}
	if decode(t, rec)["name"] != "Site A" {
		t.Errorf("unexpected body: %s", rec.Body.String())
	}
}

func TestGetProjectNotFound(t *testing.T) {
	fake := &fakeProjects{getErr: store.ErrNotFound}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodGet, "/api/projects/missing", "")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if msg, _ := decode(t, rec)["error"].(string); msg != "That project does not exist." {
		t.Errorf("error = %q, want a plain-language message", msg)
	}
}

func TestGetProjectStoreFailureIsAServerError(t *testing.T) {
	fake := &fakeProjects{getErr: errors.New("disk on fire")}
	rec := serve(NewRouter(Deps{Projects: fake}), http.MethodGet, "/api/projects/abc", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestProjectsRejectOtherMethods(t *testing.T) {
	router := NewRouter(Deps{Projects: &fakeProjects{}})
	for _, tc := range []struct{ method, path string }{
		{http.MethodDelete, "/api/projects"},
		{http.MethodPut, "/api/projects"},
		{http.MethodPost, "/api/projects/abc"},
	} {
		rec := serve(router, tc.method, tc.path, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: status = %d, want %d", tc.method, tc.path, rec.Code, http.StatusMethodNotAllowed)
		}
	}
}
