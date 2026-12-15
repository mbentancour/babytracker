package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// apiError returns the message of a JSON error answer, or "" when the answer
// is anything else.
func apiError(rec *httptest.ResponseRecorder) string {
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		return ""
	}
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Error
}

// Where the router has no route, the API answers in JSON and everything else
// is the web app's. The app's page with a 200 for a path the API does not
// have reads as a request that worked.
func TestUnroutedRequests(t *testing.T) {
	r := chi.NewRouter()
	done := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	r.Get("/api/things/", done)
	r.Post("/api/things/", done)
	r.Patch("/api/things/{id}/", done)
	r.Delete("/api/things/{id}/", done)
	serveRest(r, newTestSPAHandler())

	do := func(method, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}

	if rec := do(http.MethodGet, "/api/things/"); rec.Code != http.StatusNoContent {
		t.Fatalf("a route of the API = %d, want 204", rec.Code)
	}

	// Paths the API does not have, whatever the method.
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api"},
		{http.MethodGet, "/api/"},
		{http.MethodGet, "/api/nothing"},
		{http.MethodPost, "/api/nothing/"},
		{http.MethodDelete, "/api/things"},
		{http.MethodPut, "/api/things/5/more"},
		{http.MethodGet, "/api/assets/app.js"},
	} {
		rec := do(c.method, c.path)
		if rec.Code != http.StatusNotFound || apiError(rec) != "not found" {
			t.Errorf("%s %s = %d %q, want a JSON 404", c.method, c.path, rec.Code, rec.Body.String())
		}
	}

	// Paths it has, asked for with a method it has not. An escaped slash in
	// the path is part of the id, as it is for the router.
	for _, c := range []struct{ method, path, allow string }{
		{http.MethodPut, "/api/things/5/", "PATCH, DELETE"},
		{http.MethodGet, "/api/things/5/", "PATCH, DELETE"},
		{http.MethodPut, "/api/things/a%2Fb/", "PATCH, DELETE"},
		{http.MethodDelete, "/api/things/", "GET, POST"},
		{http.MethodHead, "/api/things/", "GET, POST"},
	} {
		rec := do(c.method, c.path)
		if rec.Code != http.StatusMethodNotAllowed || apiError(rec) != "method not allowed" {
			t.Errorf("%s %s = %d %q, want a JSON 405", c.method, c.path, rec.Code, rec.Body.String())
		}
		if allow := strings.Join(rec.Header().Values("Allow"), ", "); allow != c.allow {
			t.Errorf("%s %s allows %q, want %q", c.method, c.path, allow, c.allow)
		}
	}

	// The rest is the web app, as before: its page for its own routes with
	// any method, and a plain 404 for a file it does not have.
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/growth"},
		{http.MethodPost, "/growth"},
		{http.MethodGet, "/apiary"},
		{http.MethodGet, "/api-tokens"},
	} {
		rec := do(c.method, c.path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<!doctype html>") {
			t.Errorf("%s %s = %d %q, want the app's page", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
	if rec := do(http.MethodGet, "/assets/index-GONE999.js"); rec.Code != http.StatusNotFound || apiError(rec) != "" {
		t.Errorf("a missing file of the app = %d %q, want a plain 404", rec.Code, rec.Body.String())
	}
}

// The same on the real router, signed in or not.
func TestAPIAnswersForWhatItDoesNotHave(t *testing.T) {
	e := newPhotoEnv(t)
	do := func(token, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec
	}

	for _, c := range []struct {
		token, method, path string
		want                int
		message, allow      string
	}{
		{e.admin, http.MethodGet, "/api/setup/restore", http.StatusNotFound, "not found", ""},
		{e.admin, http.MethodPost, "/api/auth/change-password", http.StatusNotFound, "not found", ""},
		{e.admin, http.MethodGet, "/api/children", http.StatusNotFound, "not found", ""},
		{"", http.MethodGet, "/api/nothing/", http.StatusNotFound, "not found", ""},
		{"", http.MethodPost, "/api/nothing/", http.StatusNotFound, "not found", ""},
		{e.admin, http.MethodPut, "/api/feedings/1/", http.StatusMethodNotAllowed, "method not allowed", "PATCH, DELETE"},
		{"", http.MethodPut, "/api/feedings/1/", http.StatusMethodNotAllowed, "method not allowed", "PATCH, DELETE"},
		{"", http.MethodDelete, "/api/config", http.StatusMethodNotAllowed, "method not allowed", "GET"},
	} {
		rec := do(c.token, c.method, c.path)
		if rec.Code != c.want || apiError(rec) != c.message {
			t.Errorf("%s %s = %d %q, want a JSON %d", c.method, c.path, rec.Code, rec.Body.String(), c.want)
		}
		if allow := strings.Join(rec.Header().Values("Allow"), ", "); allow != c.allow {
			t.Errorf("%s %s allows %q, want %q", c.method, c.path, allow, c.allow)
		}
	}

	// Routes are where they were, and paths outside the API are not the
	// API's to refuse.
	if rec := do(e.admin, http.MethodGet, "/api/children/"); rec.Code != http.StatusOK {
		t.Errorf("GET /api/children/ = %d %q", rec.Code, rec.Body.String())
	}
	if rec := do("", http.MethodGet, "/api/children/"); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/children/ without signing in = %d, want 401", rec.Code)
	}
	for _, path := range []string{"/", "/growth"} {
		if rec := do("", http.MethodGet, path); apiError(rec) != "" {
			t.Errorf("GET %s = %d %q, want the web app", path, rec.Code, rec.Body.String())
		}
	}
}
