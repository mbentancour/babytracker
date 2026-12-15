package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/models"
)

// call makes a request with an access token and a refresh cookie, either of
// which may be empty. It returns the status, the decoded JSON object and the
// refresh cookie the answer set, if it set one.
func (e *photoEnv) call(method, path, body, accessToken, refreshCookie string) (int, map[string]any, string) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+accessToken)
	}
	if refreshCookie != "" {
		req.AddCookie(&http.Cookie{Name: "refresh_token", Value: refreshCookie})
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	set := ""
	for _, c := range rec.Result().Cookies() {
		if c.Name == "refresh_token" {
			set = c.Value
		}
	}
	return rec.Code, out, set
}

// signedIn is one device's session: its access token and refresh cookie.
type signedIn struct{ access, refresh string }

// signIn signs in with a password and fails the test when that is refused.
func (e *photoEnv) signIn(username, password string) signedIn {
	e.t.Helper()
	code, out, cookie := e.call(http.MethodPost, "/api/auth/login",
		`{"username":"`+username+`","password":"`+password+`"}`, "", "")
	access, _ := out["access_token"].(string)
	if code != http.StatusOK || access == "" || cookie == "" {
		e.t.Fatalf("signing in as %s = %d %v (cookie set: %v)", username, code, out, cookie != "")
	}
	return signedIn{access, cookie}
}

// works reports whether a session can still be used: its access token, and
// its refresh cookie for getting the next one.
func (e *photoEnv) works(s signedIn) (access, refresh bool) {
	e.t.Helper()
	code, _, _ := e.call(http.MethodGet, "/api/users/me", "", s.access, "")
	if code != http.StatusOK && code != http.StatusUnauthorized {
		e.t.Fatalf("GET /api/users/me = %d", code)
	}
	access = code == http.StatusOK
	code, _, _ = e.call(http.MethodPost, "/api/auth/refresh", "", "", s.refresh)
	if code != http.StatusOK && code != http.StatusUnauthorized {
		e.t.Fatalf("POST /api/auth/refresh = %d", code)
	}
	return access, code == http.StatusOK
}

// An access token says who signed in. What that account may do is read from
// the database on each request: the admin flag in the token is not what
// counts, and a token of an account that is gone opens nothing.
func TestAccessTokenFollowsTheAccount(t *testing.T) {
	e := newPhotoEnv(t)
	var second int
	if err := e.db.Get(&second, `INSERT INTO users (username, password_hash, is_admin) VALUES ('second', 'x', true) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	token, err := crypto.GenerateAccessToken(e.cfg.JWTSecret, second, "second", true, "")
	if err != nil {
		t.Fatal(err)
	}
	webhook := `{"name":"hook","url":"https://example.com/hook","secret":"0123456789abcdef"}`
	if code, out := e.send(token, http.MethodPost, "/api/webhooks/", webhook); code != http.StatusCreated {
		t.Fatalf("an admin registering a webhook = %d %v", code, out)
	}
	receiving := func() int {
		t.Helper()
		hooks, err := models.GetActiveWebhooksForEvent(e.db, "feeding.created")
		if err != nil {
			t.Fatal(err)
		}
		return len(hooks)
	}
	if n := receiving(); n != 1 {
		t.Fatalf("%d webhooks receive events, want the admin's", n)
	}

	// No longer an admin, with a token that still says so.
	if _, err := e.db.Exec(`UPDATE users SET is_admin = false WHERE id = $1`, second); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/children/", `{"first_name":"Cy","birth_date":"2026-01-01"}`},
		{http.MethodPatch, fmt.Sprintf("/api/children/%d/", e.childA), `{"last_name":"Z"}`},
		{http.MethodDelete, fmt.Sprintf("/api/children/%d/", e.childB), ""},
		{http.MethodPost, "/api/tags/", `{"name":"tag","color":"#6C5CE7"}`},
		{http.MethodPost, "/api/tokens/", `{"name":"token"}`},
		{http.MethodPost, "/api/webhooks/", webhook},
		{http.MethodGet, "/api/users/", ""},
		{http.MethodGet, "/api/backups/destinations", ""},
		{http.MethodGet, "/api/system/version", ""},
	} {
		if code, out := e.send(token, c.method, c.path, c.body); code != http.StatusForbidden {
			t.Errorf("former admin: %s %s = %d %v, want 403", c.method, c.path, code, out)
		}
	}
	if n := e.count(`SELECT count(*) FROM children`); n != 2 {
		t.Errorf("%d children after the former admin's requests, want 2", n)
	}
	if code, out := e.send(token, http.MethodGet, "/api/children/", ""); code != http.StatusOK || out["count"] != float64(0) {
		t.Errorf("former admin: GET /api/children/ = %d %v, want an empty list", code, out)
	}
	if n := receiving(); n != 0 {
		t.Errorf("%d webhooks receive events, want none: the owner of the only one is no admin any more", n)
	}

	// And the other way round: made an admin after signing in.
	carer := e.user("carer", map[int]string{e.childA: "caregiver"})
	if code, _ := e.send(carer, http.MethodGet, "/api/users/", ""); code != http.StatusForbidden {
		t.Errorf("non-admin: GET /api/users/ = %d, want 403", code)
	}
	if _, err := e.db.Exec(`UPDATE users SET is_admin = true WHERE username = 'carer'`); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.send(carer, http.MethodGet, "/api/users/", ""); code != http.StatusOK {
		t.Errorf("new admin: GET /api/users/ = %d, want 200", code)
	}

	// A token is good for the session stamp it was issued with.
	if _, err := e.db.Exec(`UPDATE users SET session_stamp = 'next' WHERE username = 'carer'`); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.send(carer, http.MethodGet, "/api/children/", ""); code != http.StatusUnauthorized {
		t.Errorf("token from before the sessions ended: GET /api/children/ = %d, want 401", code)
	}
	var carerID int
	if err := e.db.Get(&carerID, `SELECT id FROM users WHERE username = 'carer'`); err != nil {
		t.Fatal(err)
	}
	next, err := crypto.GenerateAccessToken(e.cfg.JWTSecret, carerID, "carer", false, "next")
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := e.send(next, http.MethodGet, "/api/children/", ""); code != http.StatusOK {
		t.Errorf("token with the current stamp: GET /api/children/ = %d, want 200", code)
	}

	// The account is deleted.
	if _, err := e.db.Exec(`DELETE FROM users WHERE id = $1`, second); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/children/", ""},
		{http.MethodGet, "/api/users/me", ""},
		{http.MethodPost, "/api/children/", `{"first_name":"Cy","birth_date":"2026-01-01"}`},
		{http.MethodGet, "/api/media/photos/a.jpg", ""},
		{http.MethodGet, "/api/events", ""},
	} {
		if code, out := e.send(token, c.method, c.path, c.body); code != http.StatusUnauthorized {
			t.Errorf("deleted account: %s %s = %d %v, want 401", c.method, c.path, code, out)
		}
	}
}

// Changing a password ends every session of the account, at once and on
// every device. The device it was changed on is given a new one.
func TestPasswordChangeEndsEverySession(t *testing.T) {
	e := newPhotoEnv(t)
	const first, second, third = "Correct-Horse-9-Battery", "Another-Pass-77-Word", "Third-Time-5-Lucky"
	code, out := e.send(e.admin, http.MethodPost, "/api/users/", `{"username":"parent","password":"`+first+`"}`)
	parentID, _ := out["id"].(float64)
	if code != http.StatusCreated || parentID == 0 {
		t.Fatalf("creating the user = %d %v", code, out)
	}
	phone, tablet := e.signIn("parent", first), e.signIn("parent", first)
	for name, s := range map[string]signedIn{"phone": phone, "tablet": tablet} {
		if access, refresh := e.works(s); !access || !refresh {
			t.Fatalf("the %s's new session works: access %v, refresh %v", name, access, refresh)
		}
	}
	// works used the refresh cookies, which rotates them: sign in again.
	phone, tablet = e.signIn("parent", first), e.signIn("parent", first)

	// The password is changed on the phone.
	code, out, cookie := e.call(http.MethodPut, "/api/users/me/password",
		`{"current_password":"`+first+`","new_password":"`+second+`"}`, phone.access, phone.refresh)
	access, _ := out["access_token"].(string)
	if code != http.StatusOK || access == "" || cookie == "" {
		t.Fatalf("changing the password = %d %v (cookie set: %v), want a new session", code, out, cookie != "")
	}
	for name, s := range map[string]signedIn{"phone, as it was": phone, "tablet": tablet} {
		if access, refresh := e.works(s); access || refresh {
			t.Errorf("after the password change the session of the %s still works: access %v, refresh %v", name, access, refresh)
		}
	}
	phone = signedIn{access, cookie}
	if access, refresh := e.works(phone); !access || !refresh {
		t.Errorf("the session the password change answered with: access %v, refresh %v, want both to work", access, refresh)
	}
	if code, _, _ := e.call(http.MethodPost, "/api/auth/login", `{"username":"parent","password":"`+first+`"}`, "", ""); code != http.StatusUnauthorized {
		t.Errorf("signing in with the old password = %d, want 401", code)
	}

	// An admin resets it: the user is signed out everywhere.
	phone, tablet = e.signIn("parent", second), e.signIn("parent", second)
	path := fmt.Sprintf("/api/users/%d/password", int(parentID))
	if code, out := e.send(e.admin, http.MethodPut, path, `{"new_password":"`+third+`"}`); code != http.StatusOK || out["access_token"] != nil {
		t.Fatalf("resetting the password = %d %v, want 200 and no session", code, out)
	}
	for name, s := range map[string]signedIn{"phone": phone, "tablet": tablet} {
		if access, refresh := e.works(s); access || refresh {
			t.Errorf("after the reset the session of the %s still works: access %v, refresh %v", name, access, refresh)
		}
	}
	if code, out := e.send(e.admin, http.MethodGet, "/api/users/", ""); code != http.StatusOK {
		t.Errorf("the admin after resetting someone else's password: GET /api/users/ = %d %v", code, out)
	}
	e.signIn("parent", third)
	if code, _ := e.send(e.admin, http.MethodPut, "/api/users/999/password", `{"new_password":"`+third+`"}`); code != http.StatusNotFound {
		t.Errorf("resetting the password of nobody = %d, want 404", code)
	}

	// An admin who resets their own password that way stays signed in, with
	// a new session; an API token of theirs is not a session and goes on.
	code, out = e.send(e.admin, http.MethodPost, "/api/users/", `{"username":"boss","password":"`+first+`","is_admin":true}`)
	bossID, _ := out["id"].(float64)
	if code != http.StatusCreated || bossID == 0 {
		t.Fatalf("creating the second admin = %d %v", code, out)
	}
	boss, elsewhere := e.signIn("boss", first), e.signIn("boss", first)
	code, out = e.send(boss.access, http.MethodPost, "/api/tokens/", `{"name":"script","permissions":"read"}`)
	apiToken, _ := out["token"].(string)
	if code != http.StatusCreated || apiToken == "" {
		t.Fatalf("creating an API token = %d %v", code, out)
	}
	code, out, cookie = e.call(http.MethodPut, fmt.Sprintf("/api/users/%d/password", int(bossID)),
		`{"new_password":"`+second+`"}`, boss.access, boss.refresh)
	access, _ = out["access_token"].(string)
	if code != http.StatusOK || access == "" || cookie == "" {
		t.Fatalf("an admin resetting their own password = %d %v (cookie set: %v), want a new session", code, out, cookie != "")
	}
	for name, s := range map[string]signedIn{"session it was reset from": boss, "other session": elsewhere} {
		if access, refresh := e.works(s); access || refresh {
			t.Errorf("after the admin's own reset the %s still works: access %v, refresh %v", name, access, refresh)
		}
	}
	if access, refresh := e.works(signedIn{access, cookie}); !access || !refresh {
		t.Errorf("the session the reset answered with: access %v, refresh %v, want both to work", access, refresh)
	}
	if code, _ := e.withToken(apiToken, http.MethodGet, "/api/children/", ""); code != http.StatusOK {
		t.Errorf("the API token after its owner's password changed: GET /api/children/ = %d, want 200", code)
	}

	// Changing the password with an API token starts no session.
	code, out = e.send(signedIn{access, cookie}.access, http.MethodPost, "/api/tokens/", `{"name":"writer","permissions":"read_write"}`)
	writer, _ := out["token"].(string)
	if code != http.StatusCreated || writer == "" {
		t.Fatalf("creating an API token = %d %v", code, out)
	}
	code, out = e.withToken(writer, http.MethodPut, "/api/users/me/password",
		`{"current_password":"`+second+`","new_password":"`+third+`"}`)
	if code != http.StatusOK || out["access_token"] != nil || out["status"] != "password changed" {
		t.Errorf("changing the password with an API token = %d %v, want the plain status", code, out)
	}
	e.signIn("boss", third)
}
