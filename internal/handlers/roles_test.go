package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
)

// who is the caller of a test request, described to the handler the way the
// Auth middleware does it. The zero value is somebody who has not signed in.
type who struct {
	userID  int
	admin   bool
	tokenID int // set for a request made with an API token
}

// send calls a handler as c. params are the URL parameters the router would
// have taken from the path: name, value, name, value.
func (c who) send(h http.HandlerFunc, method, body string, params ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx := req.Context()
	if c.userID != 0 {
		ctx = context.WithValue(ctx, middleware.UserIDKey, c.userID)
		ctx = context.WithValue(ctx, middleware.IsAdminKey, c.admin)
	}
	if c.tokenID != 0 {
		ctx = context.WithValue(ctx, middleware.TokenIDKey, c.tokenID)
		ctx = context.WithValue(ctx, middleware.TokenScopeKey, models.TokenAdmin)
	}
	rctx := chi.NewRouteContext()
	for i := 0; i+1 < len(params); i += 2 {
		rctx.URLParams.Add(params[i], params[i+1])
	}
	ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(ctx))
	return rec
}

func wantStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("got %d, want %d (body: %s)", rec.Code, want, rec.Body.String())
	}
}

// idIn reads the id of the object a handler answered with.
func idIn(t *testing.T, rec *httptest.ResponseRecorder) int {
	t.Helper()
	var obj struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &obj); err != nil || obj.ID == 0 {
		t.Fatalf("no id in the answer: %s", rec.Body.String())
	}
	return obj.ID
}

// wantRolePermissions checks what is stored for a role, feature by feature.
func wantRolePermissions(t *testing.T, db *sqlx.DB, role int, want map[string]string) {
	t.Helper()
	perms, err := models.GetRolePermissions(db, role)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range perms {
		got[p.Feature] = p.AccessLevel
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("role %d has %v, want %v", role, got, want)
	}
}

// TestRolePermissionsAreChecked: a role is given levels for the features
// there are. A name that gates nothing, or a level that is none of the three,
// is refused before anything is saved.
func TestRolePermissionsAreChecked(t *testing.T) {
	db := setupDB(t)
	users := NewUsersHandler(db, authHandler(t, db, false))
	admin := who{userID: mkUser(t, db, "admin", true), admin: true}

	bad := []string{
		`{"feedings":"write"}`,
		`{"feeding":"admin"}`,
		`{"feeding":""}`,
		`{"":"read"}`,
		`{"sleep":"read","photos":"read"}`,
	}
	for _, perms := range bad {
		rec := admin.send(users.CreateRole, http.MethodPost, `{"name":"nanny","permissions":`+perms+`}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("new role with %s: got %d, want 400", perms, rec.Code)
		}
	}
	if n := countRows(t, db, `SELECT count(*) FROM roles`); n != 0 {
		t.Errorf("%d roles were created from requests that were refused", n)
	}

	role := mkRole(t, db, "nanny")
	grantPerm(t, db, role, "sleep", "none")
	for _, perms := range bad {
		rec := admin.send(users.UpdateRolePermissions, http.MethodPut, `{"permissions":`+perms+`}`, "id", strconv.Itoa(role))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("update with %s: got %d, want 400", perms, rec.Code)
		}
	}
	// Refused as a whole: the good half of a request is not saved either.
	wantRolePermissions(t, db, role, map[string]string{"sleep": "none"})

	rec := admin.send(users.UpdateRolePermissions, http.MethodPut, `{"permissions":{"feeding":"write"}}`, "id", "999999")
	wantStatus(t, rec, http.StatusNotFound)

	// Every feature there is can be set, to each of the levels.
	levels := []string{"none", "read", "write"}
	all := map[string]string{}
	for i, feature := range models.Features {
		all[feature] = levels[i%len(levels)]
	}
	body, err := json.Marshal(map[string]any{"permissions": all})
	if err != nil {
		t.Fatal(err)
	}
	rec = admin.send(users.UpdateRolePermissions, http.MethodPut, string(body), "id", strconv.Itoa(role))
	wantStatus(t, rec, http.StatusOK)
	wantRolePermissions(t, db, role, all)

	rec = admin.send(users.CreateRole, http.MethodPost, `{"name":"helper","permissions":{"feeding":"read","note":"write"}}`)
	wantStatus(t, rec, http.StatusCreated)
	wantRolePermissions(t, db, idIn(t, rec), map[string]string{"feeding": "read", "note": "write"})
}

// A role may hold a feature name that was saved before names were checked.
// The settings screen sends every permission of a role back when one of them
// is changed, so such a role has to stay editable: what a request repeats is
// taken as it is, and only what it changes is checked.
func TestARoleWithAnOldFeatureNameCanStillBeEdited(t *testing.T) {
	db := setupDB(t)
	users := NewUsersHandler(db, authHandler(t, db, false))
	admin := who{userID: mkUser(t, db, "admin", true), admin: true}
	role := mkRole(t, db, "nanny")
	grantPerm(t, db, role, "feeding", "read")
	grantPerm(t, db, role, "naps", "write")

	rec := admin.send(users.UpdateRolePermissions, http.MethodPut,
		`{"permissions":{"feeding":"write","naps":"write"}}`, "id", strconv.Itoa(role))
	wantStatus(t, rec, http.StatusOK)
	wantRolePermissions(t, db, role, map[string]string{"feeding": "write", "naps": "write"})

	rec = admin.send(users.UpdateRolePermissions, http.MethodPut,
		`{"permissions":{"naps":"read"}}`, "id", strconv.Itoa(role))
	wantStatus(t, rec, http.StatusBadRequest)
	wantRolePermissions(t, db, role, map[string]string{"feeding": "write", "naps": "write"})
}
