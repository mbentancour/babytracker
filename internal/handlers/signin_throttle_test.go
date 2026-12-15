package handlers

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/middleware"
	"golang.org/x/crypto/argon2"
)

// mkUserWithQuickPassword stores a password hash that takes next to no work
// to check, for tests that make attempts by the dozen.
func mkUserWithQuickPassword(t *testing.T, db *sqlx.DB, username, password string) int {
	t.Helper()
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(password), salt, 1, 32, 4, 32)
	hash := fmt.Sprintf("$argon2id$v=%d$m=32,t=1,p=4$%s$%s", argon2.Version,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
	var id int
	if err := db.Get(&id,
		`INSERT INTO users (username, password_hash, is_admin) VALUES ($1, $2, false) RETURNING id`,
		username, hash); err != nil {
		t.Fatalf("mkUserWithQuickPassword: %v", err)
	}
	return id
}

// signInFrom attempts a sign-in from the given peer and answers with the
// status.
func signInFrom(h http.Handler, peer, forwardedFor, username, password string) int {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, password)))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = peer
	if forwardedFor != "" {
		req.Header.Set("X-Forwarded-For", forwardedFor)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

func fail(t *testing.T, h http.Handler, times int, peer, forwardedFor, username string) {
	t.Helper()
	for i := 0; i < times; i++ {
		if got := signInFrom(h, peer, forwardedFor, username, "wrong"); got != http.StatusUnauthorized {
			t.Fatalf("wrong password %d from %s %s: got %d, want 401", i+1, peer, forwardedFor, got)
		}
	}
}

// Whoever keeps getting an account's password wrong runs out of attempts.
// The account's owner, signing in from somewhere else, is not the one who
// should then be kept out.
func TestFailedSignInsCountAgainstTheClientThatMadeThem(t *testing.T) {
	db := setupDB(t)
	h := http.HandlerFunc(authHandler(t, db, false).Login)
	mkUserWithQuickPassword(t, db, "parent", testPassword)

	fail(t, h, 10, "203.0.113.7:4000", "", "parent")
	if got := signInFrom(h, "203.0.113.7:4001", "", "parent", testPassword); got != http.StatusTooManyRequests {
		t.Fatalf("the guessing client after ten failures: got %d, want 429", got)
	}
	if got := signInFrom(h, "198.51.100.9:4000", "", "parent", testPassword); got != http.StatusOK {
		t.Fatalf("the owner from another address: got %d, want 200", got)
	}
}

// An IPv6 client can make every attempt from a new address of its network.
func TestFailedSignInsCountAgainstTheWholeIPv6Network(t *testing.T) {
	db := setupDB(t)
	h := http.HandlerFunc(authHandler(t, db, false).Login)
	mkUserWithQuickPassword(t, db, "parent", testPassword)

	for i := 0; i < 10; i++ {
		fail(t, h, 1, fmt.Sprintf("[2001:db8:1:2::%x]:4000", i+1), "", "parent")
	}
	if got := signInFrom(h, "[2001:db8:1:2::ffff]:4000", "", "parent", "wrong"); got != http.StatusTooManyRequests {
		t.Fatalf("an eleventh address of the same /64: got %d, want 429", got)
	}
	if got := signInFrom(h, "[2001:db8:1:3::1]:4000", "", "parent", testPassword); got != http.StatusOK {
		t.Fatalf("another network: got %d, want 200", got)
	}
}

// Signing in is not what the limit is against. Good attempts neither use the
// budget up nor wipe the failures off it.
func TestOnlyFailedSignInsCount(t *testing.T) {
	db := setupDB(t)
	h := http.HandlerFunc(authHandler(t, db, false).Login)
	mkUserWithQuickPassword(t, db, "parent", testPassword)
	const peer = "203.0.113.7:4000"

	for i := 0; i < 12; i++ {
		if got := signInFrom(h, peer, "", "parent", testPassword); got != http.StatusOK {
			t.Fatalf("sign-in %d with the right password: got %d, want 200", i+1, got)
		}
	}

	fail(t, h, 9, peer, "", "parent")
	for i := 0; i < 3; i++ {
		if got := signInFrom(h, peer, "", "parent", testPassword); got != http.StatusOK {
			t.Fatalf("right password after nine failures: got %d, want 200", got)
		}
	}
	fail(t, h, 1, peer, "", "parent")
	if got := signInFrom(h, peer, "", "parent", testPassword); got != http.StatusTooManyRequests {
		t.Fatalf("after the tenth failure: got %d, want 429", got)
	}
}

// Guessing spread over many addresses still meets a limit, at the account.
// Refusals past a client's own limit do not count towards it, so no single
// address can bring the account to that point.
func TestSignInFailuresFromManyAddressesStopAtTheAccount(t *testing.T) {
	db := setupDB(t)
	h := http.HandlerFunc(authHandler(t, db, false).Login)
	mkUserWithQuickPassword(t, db, "parent", testPassword)
	mkUserWithQuickPassword(t, db, "partner", testPassword)

	// One address, however hard it tries, stops at its own ten.
	fail(t, h, 10, "203.0.113.1:4000", "", "parent")
	for i := 0; i < 100; i++ {
		if got := signInFrom(h, "203.0.113.1:4000", "", "parent", "wrong"); got != http.StatusTooManyRequests {
			t.Fatalf("attempt %d past the client's limit: got %d, want 429", i+1, got)
		}
	}
	if got := signInFrom(h, "198.51.100.9:4000", "", "parent", testPassword); got != http.StatusOK {
		t.Fatalf("the owner, with one address hammering the account: got %d, want 200", got)
	}

	// Five of them between them reach the account's fifty.
	for client := 2; client <= 5; client++ {
		fail(t, h, 10, fmt.Sprintf("203.0.113.%d:4000", client), "", "parent")
	}
	if got := signInFrom(h, "198.51.100.9:4000", "", "parent", testPassword); got != http.StatusTooManyRequests {
		t.Fatalf("a new address after fifty failures: got %d, want 429", got)
	}
	if got := signInFrom(h, "198.51.100.9:4000", "", "partner", testPassword); got != http.StatusOK {
		t.Fatalf("another account: got %d, want 200", got)
	}
}

// Behind a reverse proxy every connection is the proxy's. Until the operator
// lists it, its clients cannot be told apart and share the account's ten
// attempts; once listed, each client the proxy reports has its own, and
// nothing a client adds to the header changes who it is.
func TestSignInBehindAProxy(t *testing.T) {
	const proxy = "172.18.0.3:4000"

	t.Run("not listed", func(t *testing.T) {
		db := setupDB(t)
		proxies, _ := middleware.ParseTrustedProxies("")
		h := proxies.Middleware(http.HandlerFunc(authHandler(t, db, false).Login))
		mkUserWithQuickPassword(t, db, "parent", testPassword)

		fail(t, h, 10, proxy, "198.51.100.9", "parent")
		if got := signInFrom(h, proxy, "198.51.100.10", "parent", testPassword); got != http.StatusTooManyRequests {
			t.Fatalf("another client of the proxy: got %d, want 429", got)
		}
	})

	t.Run("listed", func(t *testing.T) {
		db := setupDB(t)
		proxies, err := middleware.ParseTrustedProxies("172.18.0.3")
		if err != nil {
			t.Fatal(err)
		}
		h := proxies.Middleware(http.HandlerFunc(authHandler(t, db, false).Login))
		mkUserWithQuickPassword(t, db, "parent", testPassword)

		fail(t, h, 10, proxy, "198.51.100.9", "parent")
		if got := signInFrom(h, proxy, "198.51.100.9", "parent", testPassword); got != http.StatusTooManyRequests {
			t.Fatalf("the guessing client: got %d, want 429", got)
		}
		if got := signInFrom(h, proxy, "203.0.113.200, 198.51.100.9", "parent", testPassword); got != http.StatusTooManyRequests {
			t.Fatalf("the guessing client under an invented address: got %d, want 429", got)
		}
		if got := signInFrom(h, proxy, "198.51.100.10", "parent", testPassword); got != http.StatusOK {
			t.Fatalf("another client of the proxy: got %d, want 200", got)
		}
	})
}

// A session, or a stolen access token, is not a way around the limit: the
// current password asked for on a password change is a guess on the same
// budget as signing in.
func TestCurrentPasswordGuessesAreThrottled(t *testing.T) {
	db := setupDB(t)
	auth := authHandler(t, db, false)
	users := NewUsersHandler(db, auth)
	id := mkUserWithQuickPassword(t, db, "parent", testPassword)
	const peer = "203.0.113.7:4000"

	change := func(current string) int {
		req := httptest.NewRequest(http.MethodPut, "/api/users/me/password", strings.NewReader(
			fmt.Sprintf(`{"current_password":%q,"new_password":"Another-Pass-77-Word"}`, current)))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = peer
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, id))
		rec := httptest.NewRecorder()
		users.ChangeOwnPassword(rec, req)
		return rec.Code
	}

	for i := 0; i < 10; i++ {
		if got := change("wrong"); got != http.StatusUnauthorized {
			t.Fatalf("wrong current password %d: got %d, want 401", i+1, got)
		}
	}
	if got := change(testPassword); got != http.StatusTooManyRequests {
		t.Fatalf("after ten wrong current passwords: got %d, want 429", got)
	}
	var hash string
	if err := db.Get(&hash, `SELECT password_hash FROM users WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if ok, err := crypto.VerifyPassword(context.Background(), testPassword, hash); err != nil || !ok {
		t.Fatalf("the password changed although the attempt was refused (ok=%v err=%v)", ok, err)
	}

	h := http.HandlerFunc(auth.Login)
	if got := signInFrom(h, peer, "", "parent", testPassword); got != http.StatusTooManyRequests {
		t.Fatalf("sign-in from the same client: got %d, want 429", got)
	}
	if got := signInFrom(h, "198.51.100.9:4000", "", "parent", testPassword); got != http.StatusOK {
		t.Fatalf("sign-in from elsewhere: got %d, want 200", got)
	}
}

// Changing a password with the right current one is not a failed attempt.
func TestPasswordChangesAreNotCountedAsGuesses(t *testing.T) {
	db := setupDB(t)
	auth := authHandler(t, db, false)
	users := NewUsersHandler(db, auth)
	id := mkUserWithQuickPassword(t, db, "parent", testPassword)

	current := testPassword
	for i := 0; i < 12; i++ {
		next := fmt.Sprintf("Another-Pass-%d-Word", i)
		req := httptest.NewRequest(http.MethodPut, "/api/users/me/password", strings.NewReader(
			fmt.Sprintf(`{"current_password":%q,"new_password":%q}`, current, next)))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, id))
		rec := httptest.NewRecorder()
		users.ChangeOwnPassword(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("password change %d: got %d, want 200 (body: %s)", i+1, rec.Code, rec.Body.String())
		}
		current = next
	}
}

// Too many hashes in progress is nobody's wrong password: the answer says to
// come back, and is not a failed attempt.
func TestPasswordBusyAnswer(t *testing.T) {
	rec := httptest.NewRecorder()
	if !passwordBusy(rec, fmt.Errorf("checking: %w", crypto.ErrBusy)) {
		t.Fatal("ErrBusy not recognised")
	}
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Errorf("got %d with Retry-After %q, want 503 with one", rec.Code, rec.Header().Get("Retry-After"))
	}

	rec = httptest.NewRecorder()
	if passwordBusy(rec, nil) || passwordBusy(rec, context.Canceled) {
		t.Error("an answer written for an error that is not ErrBusy")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("wrote %q for an error that is not ErrBusy", rec.Body.String())
	}
}
