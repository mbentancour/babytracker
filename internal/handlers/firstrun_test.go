package handlers

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"

	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/firstrun"
)

const firstRunPassword = "Correct-Horse-9-Battery"

func register(h *AuthHandler, username string) *httptest.ResponseRecorder {
	return postJSON(h.Register, "/api/auth/register",
		`{"username":"`+username+`","password":"`+firstRunPassword+`"}`, nil)
}

func setupRequired(t *testing.T, h *AuthHandler) bool {
	t.Helper()
	rec := httptest.NewRecorder()
	h.Status(rec, httptest.NewRequest(http.MethodGet, "/api/auth/status", nil))
	var body struct {
		SetupRequired bool `json:"setup_required"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode status: %v (body: %s)", err, rec.Body.String())
	}
	return body.SetupRequired
}

func TestRegisterCreatesTheFirstAdminOnce(t *testing.T) {
	db := setupDB(t)
	h := authHandler(t, db, false)

	if !setupRequired(t, h) {
		t.Fatal("a fresh instance should report setup_required")
	}
	if rec := register(h, "first"); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("first registration: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	var admin bool
	if err := db.Get(&admin, `SELECT is_admin FROM users WHERE username = 'first'`); err != nil || !admin {
		t.Fatalf("the first account should be an admin: %v, %v", admin, err)
	}
	if _, err := os.Stat(firstrun.MarkerPath(h.cfg.DataDir)); err != nil {
		t.Errorf("first-run marker was not written: %v", err)
	}

	if rec := register(h, "second"); rec.Code != http.StatusForbidden {
		t.Errorf("second registration: got %d, want 403", rec.Code)
	}
	if setupRequired(t, h) {
		t.Error("setup_required should be false once an account exists")
	}
}

// An instance that has been set up must not fall back to open registration
// because its users table is empty.
func TestRegisterStaysClosedWhenUsersDisappear(t *testing.T) {
	db := setupDB(t)
	h := authHandler(t, db, false)

	if rec := register(h, "first"); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("first registration: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	resetDB(t, db)

	if rec := register(h, "intruder"); rec.Code != http.StatusForbidden {
		t.Errorf("registration on an emptied database: got %d, want 403", rec.Code)
	}
	if setupRequired(t, h) {
		t.Error("setup_required should stay false on an emptied database")
	}
	var users int
	if err := db.Get(&users, `SELECT count(*) FROM users`); err != nil || users != 0 {
		t.Errorf("users after refused registration: %d, %v", users, err)
	}
}

// An instance whose accounts predate the marker is recognised as set up the
// first time anything asks.
func TestExistingInstanceIsMarkedAsSetUp(t *testing.T) {
	db := setupDB(t)
	mkUser(t, db, "existing", true)
	h := authHandler(t, db, false)

	if setupRequired(t, h) {
		t.Fatal("setup_required should be false when accounts exist")
	}
	resetDB(t, db)
	if rec := register(h, "intruder"); rec.Code != http.StatusForbidden {
		t.Errorf("registration after the accounts were removed: got %d, want 403", rec.Code)
	}
}

func backupUpload(t *testing.T, filename string, content []byte, fields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("backup", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, mw.FormDataContentType()
}

func setupRestore(t *testing.T, db *sqlx.DB, cfg *config.Config, filename string, content []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := backupUpload(t, filename, content, fields)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/setup-restore", body)
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	NewBackupHandler(cfg, db).SetupRestore(rec, req)
	return rec
}

func TestSetupRestoreIsClosedOnceSetUp(t *testing.T) {
	db := setupDB(t)
	cfg := &config.Config{DataDir: t.TempDir(), DatabaseURL: os.Getenv("TEST_DATABASE_URL")}

	// With an account.
	mkUser(t, db, "existing", true)
	if rec := setupRestore(t, db, cfg, "backup.tar.gz", []byte("x"), nil); rec.Code != http.StatusForbidden {
		t.Errorf("setup restore with an account present: got %d, want 403", rec.Code)
	}
	// And after the accounts are gone.
	resetDB(t, db)
	if rec := setupRestore(t, db, cfg, "backup.tar.gz", []byte("x"), nil); rec.Code != http.StatusForbidden {
		t.Errorf("setup restore on an emptied database: got %d, want 403", rec.Code)
	}
}

func TestSetupRestoreRejectsFilesThatAreNotBackups(t *testing.T) {
	db := setupDB(t)
	cfg := &config.Config{DataDir: t.TempDir(), DatabaseURL: os.Getenv("TEST_DATABASE_URL")}

	cases := []struct {
		name     string
		filename string
		content  []byte
		fields   map[string]string
		want     string
	}{
		{"plain file", "backup.tar.gz", []byte("definitely not a tarball"), nil, "not a valid backup archive"},
		{"encrypted without passphrase", "backup.tar.gz.enc", []byte("x"), nil, "passphrase required"},
		{"not an encrypted backup", "backup.tar.gz.enc", bytes.Repeat([]byte("x"), 64), map[string]string{"passphrase": "pw"}, "not a valid backup archive"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := setupRestore(t, db, cfg, tc.filename, tc.content, tc.fields)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("got %d, want 400 (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("body %q does not mention %q", rec.Body.String(), tc.want)
			}
		})
	}

	// Still a fresh instance: the schema is in place and setup is still open.
	var tables int
	if err := db.Get(&tables, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public'`); err != nil || tables < 10 {
		t.Errorf("the schema was changed by a refused restore: %d tables, %v", tables, err)
	}
	if _, err := os.Stat(firstrun.MarkerPath(cfg.DataDir)); !os.IsNotExist(err) {
		t.Errorf("a refused restore marked the instance as set up (stat error = %v)", err)
	}
}
