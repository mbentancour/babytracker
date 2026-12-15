package handlers

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
)

// mkSession gives a user a refresh token and returns it as the cookie a
// browser would hold.
func mkSession(t *testing.T, db *sqlx.DB, userID int) *http.Cookie {
	t.Helper()
	token, err := crypto.GenerateRefreshToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := models.CreateRefreshToken(db, userID, crypto.HashRefreshToken(token), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "refresh_token", Value: token}
}

// A restore replaces the accounts: nobody stays signed in over it.
func TestRestoreEndsEverySession(t *testing.T) {
	db := setupDB(t)
	cfg := &config.Config{DataDir: t.TempDir(), JWTSecret: serveTestSecret}
	users := map[string]int{"admin": mkUser(t, db, "admin", true), "carer": mkUser(t, db, "carer", false)}
	if _, err := db.Exec(`UPDATE users SET session_stamp = 'before' WHERE username = 'carer'`); err != nil {
		t.Fatal(err)
	}
	claims := map[string]*crypto.Claims{
		"admin": {UserID: users["admin"]},
		"carer": {UserID: users["carer"], Stamp: "before"},
	}
	for name, id := range users {
		mkSession(t, db, id)
		if _, err := middleware.SessionUser(db, claims[name]); err != nil {
			t.Fatalf("%s's access token before the restore: %v", name, err)
		}
	}

	rec := httptest.NewRecorder()
	if !NewBackupHandler(cfg, db).finishRestore(rec) {
		t.Fatalf("finishing a restore failed: %d %s", rec.Code, rec.Body.String())
	}

	for name := range users {
		if _, err := middleware.SessionUser(db, claims[name]); !errors.Is(err, middleware.ErrSessionEnded) {
			t.Errorf("%s's access token after the restore: error %v, want %v", name, err, middleware.ErrSessionEnded)
		}
	}
	var left int
	if err := db.Get(&left, `SELECT count(*) FROM refresh_tokens`); err != nil || left != 0 {
		t.Errorf("%d refresh tokens are left after the restore (%v), want none", left, err)
	}
}

// An open stream ends when the account's sessions do, instead of going on
// for as long as the connection holds.
func TestStreamsEndWithTheSession(t *testing.T) {
	db := setupDB(t)
	previous := sessionCheckInterval
	sessionCheckInterval = 50 * time.Millisecond
	t.Cleanup(func() { sessionCheckInterval = previous })

	cfg := &config.Config{DataDir: t.TempDir(), JWTSecret: serveTestSecret}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/events", NewLiveHandler(db, cfg).Events)
	mux.HandleFunc("/api/display/events", NewDisplayHandler(db).Events)
	srv := httptest.NewServer(mux)
	ctx, cancel := context.WithCancel(context.Background())
	// The streams that are still open have to go before Close, which waits.
	t.Cleanup(srv.Close)
	t.Cleanup(cancel)

	// open starts a stream and returns a channel that is closed when the
	// server ends it.
	open := func(path string, sign func(*http.Request)) <-chan struct{} {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		sign(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			t.Fatalf("GET %s = %d", path, res.StatusCode)
		}
		lines := bufio.NewReader(res.Body)
		if first, err := lines.ReadString('\n'); err != nil || !strings.Contains(first, "connected") {
			t.Fatalf("GET %s: first line %q, %v", path, first, err)
		}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			defer res.Body.Close()
			for {
				if _, err := lines.ReadString('\n'); err != nil {
					return
				}
			}
		}()
		return ended
	}
	withCookie := func(userID int) func(*http.Request) {
		cookie := mkSession(t, db, userID)
		return func(r *http.Request) { r.AddCookie(cookie) }
	}
	withToken := func(userID int) func(*http.Request) {
		token, err := crypto.GenerateAccessToken(cfg.JWTSecret, userID, "u", false, "")
		if err != nil {
			t.Fatal(err)
		}
		return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
	}

	changed, deleted, untouched := mkUser(t, db, "changed", false), mkUser(t, db, "deleted", false), mkUser(t, db, "untouched", false)
	streams := map[string]<-chan struct{}{
		"changed: live, by cookie":    open("/api/events", withCookie(changed)),
		"changed: live, by token":     open("/api/events", withToken(changed)),
		"changed: display":            open("/api/display/events?device=a", withCookie(changed)),
		"deleted: live, by token":     open("/api/events", withToken(deleted)),
		"deleted: display":            open("/api/display/events?device=a", withCookie(deleted)),
		"untouched: live, by cookie":  open("/api/events", withCookie(untouched)),
		"untouched: live, by token":   open("/api/events", withToken(untouched)),
		"untouched: display, by name": open("/api/display/events?device=a", withCookie(untouched)),
	}
	// Nothing has happened yet: every stream stays open over several checks.
	time.Sleep(4 * sessionCheckInterval)
	for name, ended := range streams {
		select {
		case <-ended:
			t.Fatalf("%s: the stream ended by itself", name)
		default:
		}
	}

	if _, err := models.SetUserPassword(db, changed, "y"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	for name, ended := range streams {
		if strings.HasPrefix(name, "untouched") {
			continue
		}
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the stream is still open", name)
		}
	}
	for name, ended := range streams {
		if !strings.HasPrefix(name, "untouched") {
			continue
		}
		select {
		case <-ended:
			t.Errorf("%s: the stream of someone else ended too", name)
		case <-time.After(4 * sessionCheckInterval):
		}
	}

	// And none can be opened with what was good before.
	for name, userID := range map[string]int{"a deleted account": deleted, "an account whose password changed": changed} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/events", nil)
		withToken(userID)(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("opening a stream with an earlier token of %s = %d, want 401", name, res.StatusCode)
		}
	}
}

// Every way of creating an account gives it a session stamp of its own, so
// that an access token issued to an earlier account with the same id (ids
// start over after a restore) is not good for it.
func TestNewAccountsGetTheirOwnSessionStamp(t *testing.T) {
	db := setupDB(t)
	first, err := models.CreateFirstUser(db, "first", "x")
	if err != nil {
		t.Fatal(err)
	}
	second, err := models.CreateUser(db, "second", "x", false)
	if err != nil {
		t.Fatal(err)
	}
	third, err := models.CreateUserWithIdentity(db, "third", "x", false, "https://issuer.example", "subject")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, user := range []*models.User{first, second, third} {
		if user.SessionStamp == "" {
			t.Errorf("%s was created without a session stamp", user.Username)
		}
		if other, ok := seen[user.SessionStamp]; ok {
			t.Errorf("%s and %s share a session stamp", user.Username, other)
		}
		seen[user.SessionStamp] = user.Username

		// A token without that stamp, as one from before the account existed.
		if _, err := middleware.SessionUser(db, &crypto.Claims{UserID: user.ID}); !errors.Is(err, middleware.ErrSessionEnded) {
			t.Errorf("%s: a token without the account's stamp: error %v, want %v", user.Username, err, middleware.ErrSessionEnded)
		}
		if _, err := middleware.SessionUser(db, &crypto.Claims{UserID: user.ID, Stamp: user.SessionStamp}); err != nil {
			t.Errorf("%s: a token with the account's stamp: %v", user.Username, err)
		}
	}
}
