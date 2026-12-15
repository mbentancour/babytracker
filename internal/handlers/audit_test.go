package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/models"
)

// logBuffer holds what was logged while a test ran. A handler may log from
// another goroutine, so it takes a lock.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLog sends the server log to a buffer for the rest of the test, in
// the JSON form the server writes it in.
func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	b := &logBuffer{}
	logger, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(b, nil)))
	t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	return b
}

// wantAudit checks that an action has been logged n times so far, and that
// the last of those lines has the given fields: name, value, name, value. A
// nil value means the line must not have the field at all.
func wantAudit(t *testing.T, logged *logBuffer, action string, n int, fields ...any) {
	t.Helper()
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logged.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if entry["msg"] == "audit" && entry["action"] == action {
			lines = append(lines, entry)
		}
	}
	if len(lines) != n {
		t.Fatalf("%q logged %d times, want %d\nlog:\n%s", action, len(lines), n, logged.String())
	}
	if n == 0 {
		return
	}
	last := lines[n-1]
	for i := 0; i+1 < len(fields); i += 2 {
		name := fields[i].(string)
		got, present := last[name]
		if fields[i+1] == nil {
			if present {
				t.Errorf("%q line has %s=%v, want no such field", action, name, got)
			}
			continue
		}
		// Numbers come back from JSON as floats: compare how they print.
		if fmt.Sprint(got) != fmt.Sprint(fields[i+1]) {
			t.Errorf("%q line has %s=%v, want %v", action, name, got, fields[i+1])
		}
	}
}

// wantNotLogged checks that none of the secrets a test handled reached the
// log, on an audit line or any other.
func wantNotLogged(t *testing.T, logged *logBuffer, secrets ...string) {
	t.Helper()
	all := logged.String()
	for _, secret := range secrets {
		if secret == "" {
			t.Fatal("empty secret: the test did not collect what it meant to look for")
		}
		if strings.Contains(all, secret) {
			t.Errorf("the log contains the secret %q", secret)
		}
	}
}

func userCount(t *testing.T, db *sqlx.DB) int {
	t.Helper()
	return countRows(t, db, `SELECT count(*) FROM users`)
}

// TestAccountChangesAreLogged follows an account from the first sign-in to
// its deletion. Each step that changes who can sign in leaves one line that
// says what happened, to which account, and who did it; a step that was
// refused or changed nothing leaves none; and no line carries a password or a
// token.
func TestAccountChangesAreLogged(t *testing.T) {
	db := setupDB(t)
	logged := captureLog(t)
	auth := authHandler(t, db, false)
	users := NewUsersHandler(db, auth)

	const (
		firstPassword = "First-Pass-1-Word"
		carerPassword = "Carer-Pass-2-Word"
		resetPassword = "Reset-Pass-3-Word"
		ownPassword   = "Chosen-Pass-4-Word"
		wrongPassword = "Wrong-Pass-9-Word"
	)
	credentials := func(username, password string) string {
		return fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)
	}

	// The first account, made by whoever sets the instance up.
	rec := who{}.send(auth.Register, http.MethodPost, credentials("first", firstPassword))
	wantStatus(t, rec, http.StatusOK)
	registered := decodeAuth(t, rec)
	var first int
	if err := db.Get(&first, `SELECT id FROM users WHERE username = 'first'`); err != nil {
		t.Fatal(err)
	}
	wantAudit(t, logged, "first account created", 1,
		"user_id", first, "username", "first", "ip", "192.0.2.1", "by_user_id", nil)

	rec = who{}.send(auth.Login, http.MethodPost, credentials("first", firstPassword))
	wantStatus(t, rec, http.StatusOK)
	session := decodeAuth(t, rec)
	refresh := cookieNamed(rec, "refresh_token")
	if refresh == nil {
		t.Fatal("no refresh cookie")
	}
	wantAudit(t, logged, "signed in", 1,
		"user_id", first, "username", "first", "ip", "192.0.2.1", "by_user_id", nil)

	rec = who{}.send(auth.Login, http.MethodPost, credentials("first", wrongPassword))
	wantStatus(t, rec, http.StatusUnauthorized)
	wantAudit(t, logged, "signed in", 1)

	admin := who{userID: first, admin: true}
	rec = admin.send(users.Create, http.MethodPost, credentials("carer", carerPassword))
	wantStatus(t, rec, http.StatusCreated)
	carer := idIn(t, rec)
	wantAudit(t, logged, "account created", 1,
		"user_id", carer, "username", "carer", "admin", false,
		"by_user_id", first, "by_api_token_id", nil, "ip", "192.0.2.1")

	rec = who{userID: carer}.send(users.Create, http.MethodPost, credentials("another", carerPassword))
	wantStatus(t, rec, http.StatusForbidden)
	wantAudit(t, logged, "account created", 1)

	// Done with an API token, the line says which.
	rec = who{userID: first, admin: true, tokenID: 7}.send(users.Create, http.MethodPost,
		`{"username":"second","password":"`+carerPassword+`","is_admin":true}`)
	wantStatus(t, rec, http.StatusCreated)
	wantAudit(t, logged, "account created", 2,
		"username", "second", "admin", true, "by_user_id", first, "by_api_token_id", 7)

	rec = admin.send(users.ResetPassword, http.MethodPost,
		`{"new_password":"`+resetPassword+`"}`, "id", strconv.Itoa(carer))
	wantStatus(t, rec, http.StatusOK)
	wantAudit(t, logged, "password reset", 1,
		"user_id", carer, "username", "carer", "by_user_id", first)

	rec = admin.send(users.ResetPassword, http.MethodPost,
		`{"new_password":"`+resetPassword+`"}`, "id", "999999")
	wantStatus(t, rec, http.StatusNotFound)
	wantAudit(t, logged, "password reset", 1)

	asCarer := who{userID: carer}
	rec = asCarer.send(users.ChangeOwnPassword, http.MethodPost,
		`{"current_password":"`+wrongPassword+`","new_password":"`+ownPassword+`"}`)
	wantStatus(t, rec, http.StatusUnauthorized)
	wantAudit(t, logged, "password changed", 0)

	rec = asCarer.send(users.ChangeOwnPassword, http.MethodPost,
		`{"current_password":"`+resetPassword+`","new_password":"`+ownPassword+`"}`)
	wantStatus(t, rec, http.StatusOK)
	renewed := decodeAuth(t, rec)
	wantAudit(t, logged, "password changed", 1,
		"user_id", carer, "username", "carer", "by_user_id", carer)

	before := userCount(t, db)
	rec = admin.send(users.Delete, http.MethodDelete, "", "id", strconv.Itoa(carer))
	wantStatus(t, rec, http.StatusNoContent)
	if got := userCount(t, db); got != before-1 {
		t.Fatalf("%d accounts after the deletion, want %d", got, before-1)
	}
	wantAudit(t, logged, "account deleted", 1,
		"user_id", carer, "username", "carer", "by_user_id", first)

	// The account is gone: asking again deletes nothing, and the log does
	// not claim otherwise.
	rec = admin.send(users.Delete, http.MethodDelete, "", "id", strconv.Itoa(carer))
	wantStatus(t, rec, http.StatusNoContent)
	wantAudit(t, logged, "account deleted", 1)

	wantNotLogged(t, logged,
		firstPassword, carerPassword, resetPassword, ownPassword, wrongPassword,
		registered.AccessToken, session.AccessToken, refresh.Value, renewed.AccessToken)
}

func TestOIDCSignInIsLogged(t *testing.T) {
	db := setupDB(t)
	logged := captureLog(t)
	idp := newFakeIdP(t)
	h := oidcHandler(t, db, idp, nil)

	rec := signIn(t, h, idp)
	wantStatus(t, rec, http.StatusFound)
	if cookieNamed(rec, "refresh_token") == nil {
		t.Fatalf("the sign-in did not start a session (Location: %s)", rec.Header().Get("Location"))
	}
	var user models.User
	if err := db.Get(&user, `SELECT * FROM users`); err != nil {
		t.Fatal(err)
	}
	wantAudit(t, logged, "signed in", 1,
		"user_id", user.ID, "username", user.Username, "via", "oidc", "ip", "192.0.2.1")

	// A sign-in the provider did not vouch for is not one.
	idp.nonceOverride = "not-the-nonce"
	signIn(t, h, idp)
	wantAudit(t, logged, "signed in", 1)
}

// TestAccessAndRoleChangesAreLogged covers what decides how much an account
// may do: the roles, and which children an account has which role for.
func TestAccessAndRoleChangesAreLogged(t *testing.T) {
	db := setupDB(t)
	logged := captureLog(t)
	users := NewUsersHandler(db, authHandler(t, db, false))
	adminID := mkUser(t, db, "admin", true)
	carer := mkUser(t, db, "carer", false)
	child := mkChild(t, db, "Ada")
	admin := who{userID: adminID, admin: true}

	rec := admin.send(users.CreateRole, http.MethodPost,
		`{"name":"nanny","permissions":{"feeding":"write","sleep":"read"}}`)
	wantStatus(t, rec, http.StatusCreated)
	role := idIn(t, rec)
	wantAudit(t, logged, "role created", 1,
		"role_id", role, "name", "nanny", "by_user_id", adminID,
		"permissions", map[string]string{"feeding": "write", "sleep": "read"})

	// The line has what changed, not everything that was sent.
	change := `{"permissions":{"feeding":"write","sleep":"write","photo":"read"}}`
	rec = admin.send(users.UpdateRolePermissions, http.MethodPut, change, "id", strconv.Itoa(role))
	wantStatus(t, rec, http.StatusOK)
	wantAudit(t, logged, "role permissions changed", 1,
		"role_id", role, "name", "nanny", "by_user_id", adminID,
		"permissions", map[string]string{"sleep": "write", "photo": "read"})
	wantRolePermissions(t, db, role, map[string]string{"feeding": "write", "sleep": "write", "photo": "read"})

	rec = admin.send(users.UpdateRolePermissions, http.MethodPut, change, "id", strconv.Itoa(role))
	wantStatus(t, rec, http.StatusOK)
	wantAudit(t, logged, "role permissions changed", 1)

	grant := fmt.Sprintf(`{"child_id":%d,"role_id":%d}`, child, role)
	rec = admin.send(users.GrantAccess, http.MethodPost, grant, "id", strconv.Itoa(carer))
	wantStatus(t, rec, http.StatusOK)
	wantAudit(t, logged, "child access granted", 1,
		"user_id", carer, "child_id", child, "role_id", role, "by_user_id", adminID)

	rec = who{userID: carer}.send(users.GrantAccess, http.MethodPost, grant, "id", strconv.Itoa(carer))
	wantStatus(t, rec, http.StatusForbidden)
	wantAudit(t, logged, "child access granted", 1)

	revoke := []string{"userId", strconv.Itoa(carer), "childId", strconv.Itoa(child)}
	rec = admin.send(users.RevokeAccess, http.MethodDelete, "", revoke...)
	wantStatus(t, rec, http.StatusNoContent)
	if n := countRows(t, db, `SELECT count(*) FROM user_children`); n != 0 {
		t.Fatalf("%d grants left after the revocation", n)
	}
	wantAudit(t, logged, "child access revoked", 1,
		"user_id", carer, "child_id", child, "by_user_id", adminID)

	rec = admin.send(users.RevokeAccess, http.MethodDelete, "", revoke...)
	wantStatus(t, rec, http.StatusNoContent)
	wantAudit(t, logged, "child access revoked", 1)

	rec = admin.send(users.DeleteRole, http.MethodDelete, "", "id", strconv.Itoa(role))
	wantStatus(t, rec, http.StatusNoContent)
	wantAudit(t, logged, "role deleted", 1,
		"role_id", role, "name", "nanny", "by_user_id", adminID)

	// A built-in role is not deleted, and the log does not say it was.
	var builtIn int
	if err := db.Get(&builtIn, `INSERT INTO roles (name, is_system) VALUES ('parent', TRUE) RETURNING id`); err != nil {
		t.Fatal(err)
	}
	rec = admin.send(users.DeleteRole, http.MethodDelete, "", "id", strconv.Itoa(builtIn))
	wantStatus(t, rec, http.StatusNoContent)
	if n := countRows(t, db, `SELECT count(*) FROM roles WHERE id = $1`, builtIn); n != 1 {
		t.Fatal("the built-in role was deleted")
	}
	wantAudit(t, logged, "role deleted", 1)
}

func TestAPITokenChangesAreLogged(t *testing.T) {
	db := setupDB(t)
	logged := captureLog(t)
	tokens := NewAPITokensHandler(db)
	owner := mkUser(t, db, "owner", false)
	other := mkUser(t, db, "other", true)

	rec := who{userID: owner}.send(tokens.Create, http.MethodPost, `{"name":"kitchen tablet","permissions":"read_write"}`)
	wantStatus(t, rec, http.StatusCreated)
	var created struct {
		ID    int    `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Token == "" {
		t.Fatalf("no token in the answer: %s", rec.Body.String())
	}
	wantAudit(t, logged, "api token created", 1,
		"token_id", created.ID, "name", "kitchen tablet", "permissions", "read_write", "by_user_id", owner)

	rec = who{userID: owner}.send(tokens.Create, http.MethodPost, `{"name":"x","permissions":"everything"}`)
	wantStatus(t, rec, http.StatusBadRequest)
	wantAudit(t, logged, "api token created", 1)

	// A token is its owner's to delete. Somebody else asking deletes nothing,
	// and nothing is logged as deleted.
	rec = who{userID: other, admin: true}.send(tokens.Delete, http.MethodDelete, "", "id", strconv.Itoa(created.ID))
	wantStatus(t, rec, http.StatusNoContent)
	if n := countRows(t, db, `SELECT count(*) FROM api_tokens`); n != 1 {
		t.Fatal("the token was deleted by somebody who does not own it")
	}
	wantAudit(t, logged, "api token deleted", 0)

	rec = who{userID: owner}.send(tokens.Delete, http.MethodDelete, "", "id", strconv.Itoa(created.ID))
	wantStatus(t, rec, http.StatusNoContent)
	if n := countRows(t, db, `SELECT count(*) FROM api_tokens`); n != 0 {
		t.Fatal("the token is still there")
	}
	wantAudit(t, logged, "api token deleted", 1,
		"token_id", created.ID, "name", "kitchen tablet", "by_user_id", owner)

	wantNotLogged(t, logged, created.Token)
}
