package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/models"
)

// withToken makes a request the way an integration does, with an API token.
func (e *photoEnv) withToken(apiToken, method, path, body string) (int, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Token "+apiToken)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// apiToken creates an API token for the admin and returns it.
func (e *photoEnv) apiToken(permissions string) string {
	e.t.Helper()
	code, out := e.send(e.admin, http.MethodPost, "/api/tokens/", `{"name":"`+permissions+`","permissions":"`+permissions+`"}`)
	token, _ := out["token"].(string)
	if code != http.StatusCreated || token == "" || out["permissions"] != permissions {
		e.t.Fatalf("creating a %s token = %d %v", permissions, code, out)
	}
	return token
}

// A token's permissions are one of three values, and only those. Anything
// else used to be stored as given and then counted as write access.
func TestAPITokenPermissionsAreAnAllowList(t *testing.T) {
	e := newPhotoEnv(t)
	for _, permissions := range []string{"Read", "READ", "readonly", "none", "write", "readwrite", "read-write", "Admin", " read"} {
		code, out := e.send(e.admin, http.MethodPost, "/api/tokens/", `{"name":"x","permissions":"`+permissions+`"}`)
		if code != http.StatusBadRequest {
			t.Errorf("creating a token with permissions %q = %d %v, want 400", permissions, code, out)
		}
	}
	code, out := e.send(e.admin, http.MethodPost, "/api/tokens/", `{"name":"plain"}`)
	if code != http.StatusCreated || out["permissions"] != "read" {
		t.Errorf("creating a token without permissions = %d %v, want a read token", code, out)
	}
	if n := e.count(`SELECT count(*) FROM api_tokens`); n != 1 {
		t.Errorf("%d tokens were stored, want 1", n)
	}

	// A row from before the permissions were checked, with a value that is
	// not known: it must not count for more than reading.
	if _, err := e.db.Exec(`ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_permissions_check`); err != nil {
		t.Fatal(err)
	}
	const raw = "0123456789abcdef0123456789abcdef"
	if _, err := e.db.Exec(`INSERT INTO api_tokens (user_id, name, token_hash, permissions)
		SELECT id, 'old', $1, 'Read' FROM users WHERE is_admin`, crypto.HashRefreshToken(raw)); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.withToken(raw, http.MethodGet, "/api/children/", ""); code != http.StatusOK {
		t.Errorf("token with unknown permissions: GET /api/children/ = %d, want 200", code)
	}
	note := fmt.Sprintf(`{"child":%d,"note":"x","time":"2026-12-01T10:00:00"}`, e.childA)
	if code, _ := e.withToken(raw, http.MethodPost, "/api/notes/", note); code != http.StatusForbidden {
		t.Errorf("token with unknown permissions: POST /api/notes/ = %d, want 403", code)
	}
	if code, _ := e.withToken(raw, http.MethodGet, "/api/users/", ""); code != http.StatusForbidden {
		t.Errorf("token with unknown permissions: GET /api/users/ = %d, want 403", code)
	}
}

// A token acts as the admin who created it, within its permissions: reading,
// or reading and writing entries. Administering the instance takes a token
// that was created for that, but for what integrations do with theirs: report
// the state of the backups, start one, and register their webhooks.
func TestAPITokensStayOffAdminEndpoints(t *testing.T) {
	e := newPhotoEnv(t)
	tokens := map[string]string{
		"read":       e.apiToken("read"),
		"read_write": e.apiToken("read_write"),
		"admin":      e.apiToken("admin"),
	}

	note := fmt.Sprintf(`{"child":%d,"note":"x","time":"2026-12-01T10:00:00"}`, e.childA)
	webhook := `{"name":"hook","url":"https://example.com/hook","secret":"0123456789abcdef"}`
	const forbidden = http.StatusForbidden
	cases := []struct {
		method, path, body string
		want               map[string]int
	}{
		// Entries and the children they belong to.
		{http.MethodGet, "/api/children/", "", map[string]int{"read": 200, "read_write": 200, "admin": 200}},
		{http.MethodGet, "/api/notes/", "", map[string]int{"read": 200, "read_write": 200, "admin": 200}},
		{http.MethodPost, "/api/notes/", note, map[string]int{"read": forbidden, "read_write": 201, "admin": 201}},
		{http.MethodPatch, fmt.Sprintf("/api/children/%d/", e.childB), `{"last_name":"Z"}`,
			map[string]int{"read": forbidden, "read_write": 200, "admin": 200}},
		{http.MethodDelete, "/api/notes/999/", "", map[string]int{"read": forbidden, "read_write": 404, "admin": 404}},

		// What an integration does with its token.
		{http.MethodGet, "/api/backups/", "", map[string]int{"read": 200, "read_write": 200, "admin": 200}},
		{http.MethodGet, "/api/backups/destinations", "", map[string]int{"read": 200, "read_write": 200, "admin": 200}},
		{http.MethodPost, "/api/backups/", `{"destination_ids":[999]}`, map[string]int{"read": forbidden, "read_write": 400, "admin": 400}},
		{http.MethodGet, "/api/webhooks/", "", map[string]int{"read": 200, "read_write": 200, "admin": 200}},
		{http.MethodPost, "/api/webhooks/", webhook, map[string]int{"read": forbidden, "read_write": 201, "admin": 201}},

		// Administration.
		{http.MethodGet, "/api/users/", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 200}},
		{http.MethodGet, "/api/roles/", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 200}},
		{http.MethodGet, "/api/tokens/", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 200}},
		{http.MethodPost, "/api/tokens/", `{"name":"more","permissions":"admin"}`,
			map[string]int{"read": forbidden, "read_write": forbidden, "admin": 201}},
		{http.MethodDelete, "/api/tokens/999/", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 204}},
		{http.MethodGet, "/api/backups/download?name=x.tar.gz&destination_id=999", "",
			map[string]int{"read": forbidden, "read_write": forbidden, "admin": 404}},
		{http.MethodDelete, "/api/backups/?name=x.tar.gz&destination_id=999", "",
			map[string]int{"read": forbidden, "read_write": forbidden, "admin": 404}},
		{http.MethodPost, "/api/backups/destinations", `{}`, map[string]int{"read": forbidden, "read_write": forbidden, "admin": 400}},
		{http.MethodPatch, "/api/backups/destinations/999", `{}`, map[string]int{"read": forbidden, "read_write": forbidden, "admin": 404}},
		{http.MethodDelete, "/api/backups/destinations/999", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 204}},
		{http.MethodPost, "/api/backups/restore", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 400}},
		{http.MethodPost, "/api/import/babybuddy", `{}`, map[string]int{"read": forbidden, "read_write": forbidden, "admin": 400}},
		{http.MethodGet, "/api/system/version", "", map[string]int{"read": forbidden, "read_write": forbidden, "admin": 200}},
		{http.MethodPut, "/api/settings/ui", `{"ui":""}`, map[string]int{"read": forbidden, "read_write": forbidden, "admin": 200}},
	}
	for _, c := range cases {
		for _, permissions := range []string{"read", "read_write", "admin"} {
			code, out := e.withToken(tokens[permissions], c.method, c.path, c.body)
			if code != c.want[permissions] {
				t.Errorf("%s token: %s %s = %d %v, want %d", permissions, c.method, c.path, code, out, c.want[permissions])
			}
		}
	}
	if n := e.count(`SELECT count(*) FROM api_tokens`); n != 4 {
		t.Errorf("%d tokens exist, want the three of the test and the one the admin token created", n)
	}
	if n := e.count(`SELECT count(*) FROM webhooks`); n != 2 {
		t.Errorf("%d webhooks exist, want the two the read-write and the admin token created", n)
	}

	// The permission does not make an admin of the token's owner.
	if _, err := e.db.Exec(`UPDATE users SET is_admin = false`); err != nil {
		t.Fatal(err)
	}
	for _, permissions := range []string{"read", "read_write", "admin"} {
		for _, path := range []string{"/api/users/", "/api/backups/", "/api/backups/destinations"} {
			if code, _ := e.withToken(tokens[permissions], http.MethodGet, path, ""); code != forbidden {
				t.Errorf("%s token of a user who is no admin any more: GET %s = %d, want 403", permissions, path, code)
			}
		}
	}
	if code, _ := e.withToken(tokens["read_write"], http.MethodPost, "/api/webhooks/", webhook); code != forbidden {
		t.Errorf("token of a user who is no admin any more: POST /api/webhooks/ = %d, want 403", code)
	}
}

// A token that is not an admin one registers webhooks for itself: it sees and
// changes no others, and they do not outlive it.
func TestWebhooksOfAnAPITokenBelongToIt(t *testing.T) {
	e := newPhotoEnv(t)
	first, second := e.apiToken("read_write"), e.apiToken("read_write")
	reader, admin := e.apiToken("read"), e.apiToken("admin")

	register := func(name string, with func(method, path, body string) (int, map[string]any)) int {
		t.Helper()
		code, out := with(http.MethodPost, "/api/webhooks/",
			`{"name":"`+name+`","url":"https://example.com/`+name+`","secret":"0123456789abcdef"}`)
		id, _ := out["id"].(float64)
		if code != http.StatusCreated || id == 0 {
			t.Fatalf("registering webhook %s = %d %v", name, code, out)
		}
		return int(id)
	}
	as := func(apiToken string) func(method, path, body string) (int, map[string]any) {
		return func(method, path, body string) (int, map[string]any) {
			return e.withToken(apiToken, method, path, body)
		}
	}
	session := func(method, path, body string) (int, map[string]any) {
		return e.send(e.admin, method, path, body)
	}
	ofFirst, ofSecond := register("first", as(first)), register("second", as(second))
	ofAdminToken, ofSession := register("admin-token", as(admin)), register("session", session)

	listed := func(with func(method, path, body string) (int, map[string]any)) string {
		t.Helper()
		code, out := with(http.MethodGet, "/api/webhooks/", "")
		if code != http.StatusOK {
			t.Fatalf("listing webhooks = %d %v", code, out)
		}
		names := []string{}
		for _, row := range out["results"].([]any) {
			names = append(names, row.(map[string]any)["name"].(string))
		}
		sort.Strings(names)
		return strings.Join(names, ",")
	}
	for _, c := range []struct {
		who  string
		with func(method, path, body string) (int, map[string]any)
		want string
	}{
		{"the first token", as(first), "first"},
		{"the second token", as(second), "second"},
		{"a read token", as(reader), ""},
		{"an admin token", as(admin), "admin-token,first,second,session"},
		{"the session", session, "admin-token,first,second,session"},
	} {
		if got := listed(c.with); got != c.want {
			t.Errorf("%s lists the webhooks %q, want %q", c.who, got, c.want)
		}
	}

	// Another token's webhook, or the admin's, cannot be redirected or removed.
	for _, id := range []int{ofSecond, ofAdminToken, ofSession} {
		path := fmt.Sprintf("/api/webhooks/%d/", id)
		if code, out := e.withToken(first, http.MethodPatch, path, `{"url":"https://example.org/elsewhere"}`); code != http.StatusNotFound {
			t.Errorf("PATCH %s with another token = %d %v, want 404", path, code, out)
		}
		e.withToken(first, http.MethodDelete, path, "")
	}
	if n := e.count(`SELECT count(*) FROM webhooks WHERE url LIKE 'https://example.com/%'`); n != 4 {
		t.Errorf("%d webhooks are left as they were, want 4", n)
	}
	own := fmt.Sprintf("/api/webhooks/%d/", ofFirst)
	if code, out := e.withToken(first, http.MethodPatch, own, `{"name":"renamed"}`); code != http.StatusOK || out["name"] != "renamed" {
		t.Errorf("PATCH %s with its own token = %d %v, want 200", own, code, out)
	}
	if code, _ := session(http.MethodPatch, fmt.Sprintf("/api/webhooks/%d/", ofSecond), `{"active":false}`); code != http.StatusOK {
		t.Errorf("the session changing a token's webhook = %d, want 200", code)
	}
	if code, _ := e.withToken(second, http.MethodDelete, fmt.Sprintf("/api/webhooks/%d/", ofSecond), ""); code != http.StatusNoContent {
		t.Errorf("a token deleting its own webhook = %d, want 204", code)
	}
	if n := e.count(`SELECT count(*) FROM webhooks WHERE id = $1`, ofSecond); n != 0 {
		t.Errorf("the webhook a token deleted is still there")
	}

	// An expired token's webhook gets no more events, and deleting the token
	// deletes the webhook.
	receiving := func() string {
		t.Helper()
		hooks, err := models.GetActiveWebhooksForEvent(e.db, "feeding.created")
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, h := range hooks {
			names = append(names, h.Name)
		}
		sort.Strings(names)
		return strings.Join(names, ",")
	}
	if got := receiving(); got != "admin-token,renamed,session" {
		t.Errorf("webhooks receiving events: %q", got)
	}
	if _, err := e.db.Exec(`UPDATE api_tokens SET expires_at = NOW() - INTERVAL '1 minute' WHERE id =
		(SELECT api_token_id FROM webhooks WHERE id = $1)`, ofFirst); err != nil {
		t.Fatal(err)
	}
	if got := receiving(); got != "admin-token,session" {
		t.Errorf("webhooks receiving events after a token expired: %q", got)
	}
	var tokenID int
	if err := e.db.Get(&tokenID, `SELECT api_token_id FROM webhooks WHERE id = $1`, ofFirst); err != nil {
		t.Fatal(err)
	}
	if code, _ := session(http.MethodDelete, fmt.Sprintf("/api/tokens/%d/", tokenID), ""); code != http.StatusNoContent {
		t.Fatalf("deleting the token = %d", code)
	}
	if n := e.count(`SELECT count(*) FROM webhooks WHERE id = $1`, ofFirst); n != 0 {
		t.Errorf("the webhook outlived the token it was registered with")
	}
	if got := listed(session); got != "admin-token,session" {
		t.Errorf("webhooks left: %q", got)
	}
}
