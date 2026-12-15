package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/backup"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/outbound"
)

const (
	testPassphrase    = "a passphrase for the off-site backups"
	testWebhookSecret = "super-secret-0123456789abcdef"
)

// useSecretsKey installs the key stored secrets are encrypted with, as a
// running server has one.
func useSecretsKey(t *testing.T, key string) {
	t.Helper()
	if err := crypto.InitSecrets(key); err != nil {
		t.Fatal(err)
	}
}

// asAdmin sends a JSON request to a handler as a signed-in admin.
func asAdmin(h http.HandlerFunc, method, path, body string, userID int, params map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, userID)
	ctx = context.WithValue(ctx, middleware.IsAdminKey, true)
	if len(params) > 0 {
		rctx := chi.NewRouteContext()
		for k, v := range params {
			rctx.URLParams.Add(k, v)
		}
		ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	}
	rec := httptest.NewRecorder()
	h(rec, req.WithContext(ctx))
	return rec
}

func storedText(t *testing.T, db *sqlx.DB, query string, args ...any) string {
	t.Helper()
	var s string
	if err := db.Get(&s, query, args...); err != nil {
		t.Fatal(err)
	}
	return s
}

func backupHandler(t *testing.T, db *sqlx.DB) (*BackupHandler, *config.Config) {
	t.Helper()
	cfg := &config.Config{DataDir: t.TempDir()}
	cfg.BackupLocalRoots = []string{cfg.BackupsDir()}
	return NewBackupHandler(cfg, db), cfg
}

// The passphrase a destination keeps for scheduled backups is what protects
// the encrypted copies elsewhere. Every database dump holds the destinations,
// the unencrypted local backups included, so it is stored encrypted like the
// destination's other credentials, and still there to use.
func TestSavedBackupPassphraseIsEncryptedAtRest(t *testing.T) {
	db := setupDB(t)
	useSecretsKey(t, "the key of this installation")
	h, cfg := backupHandler(t, db)

	rec := asAdmin(h.CreateDestination, http.MethodPost, "/api/backups/destinations", fmt.Sprintf(
		`{"name":"offsite","type":"local","config":{"path":%q},"enable_encryption":true,"passphrase":%q,"save_passphrase":true}`,
		cfg.BackupsDir(), testPassphrase), 1, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create destination: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     int `json:"id"`
		Config struct {
			Encryption struct {
				PassphraseSaved bool `json:"passphrase_saved"`
			} `json:"encryption"`
		} `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.Config.Encryption.PassphraseSaved {
		t.Error("the destination does not report its passphrase as saved")
	}

	stored := storedText(t, db, `SELECT config::text FROM backup_destinations WHERE id = $1`, created.ID)
	if strings.Contains(stored, testPassphrase) {
		t.Fatalf("the passphrase is in the database as typed: %s", stored)
	}
	if !strings.Contains(stored, `"passphrase": "enc:v1:`) {
		t.Fatalf("no encrypted passphrase in the stored config: %s", stored)
	}

	// A backup that names no passphrase is encrypted with the saved one.
	handles, errs := backup.ResolveByIDs(db, cfg.BackupsDir(), cfg.BackupLocalRoots, []int{created.ID}, map[int]string{})
	if len(errs) > 0 || len(handles) != 1 || handles[0].Passphrase != testPassphrase {
		t.Fatalf("resolving the destination: handles=%+v errs=%v", handles, errs)
	}

	// Saving the destination again leaves the passphrase as it is.
	rec = asAdmin(h.UpdateDestination, http.MethodPatch, "/api/backups/destinations/1", `{"name":"elsewhere"}`, 1,
		map[string]string{"id": fmt.Sprint(created.ID)})
	if rec.Code != http.StatusOK {
		t.Fatalf("update destination: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	d, err := models.GetBackupDestination(db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Config()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Encryption.SavedPassphrase(); got != testPassphrase {
		t.Errorf("saved passphrase after an update = %q", got)
	}
	if stored := storedText(t, db, `SELECT config::text FROM backup_destinations WHERE id = $1`, created.ID); strings.Contains(stored, testPassphrase) {
		t.Errorf("the passphrase is in the database as typed after an update: %s", stored)
	}
}

// The same for the secret a webhook's deliveries are signed with.
func TestWebhookSecretIsEncryptedAtRest(t *testing.T) {
	db := setupDB(t)
	useSecretsKey(t, "the key of this installation")
	admin := mkUser(t, db, "admin", true)
	h := NewWebhooksHandler(db, outbound.Policy{Private: true})

	rec := asAdmin(h.Create, http.MethodPost, "/api/webhooks/", fmt.Sprintf(
		`{"name":"home","url":"https://ha.example/api/webhook/abc","secret":%q,"events":"*"}`, testWebhookSecret), admin, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create webhook: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	signingSecret := func() string {
		t.Helper()
		subs, err := models.GetActiveWebhooksForEvent(db, "feeding.created")
		if err != nil || len(subs) != 1 {
			t.Fatalf("webhooks for the event: %+v, %v", subs, err)
		}
		return subs[0].Secret
	}
	stored := func() string {
		return storedText(t, db, `SELECT secret FROM webhooks WHERE id = $1`, created.ID)
	}

	if got := stored(); got == testWebhookSecret || !strings.HasPrefix(got, "enc:v1:") {
		t.Fatalf("stored secret = %q, want it encrypted", got)
	}
	if got := signingSecret(); got != testWebhookSecret {
		t.Fatalf("deliveries would be signed with %q", got)
	}

	const replacement = "another-secret-0123456789abcdef"
	rec = asAdmin(h.Update, http.MethodPatch, "/api/webhooks/1/", fmt.Sprintf(`{"secret":%q}`, replacement), admin,
		map[string]string{"id": fmt.Sprint(created.ID)})
	if rec.Code != http.StatusOK {
		t.Fatalf("update webhook: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if got := stored(); got == replacement || !strings.HasPrefix(got, "enc:v1:") {
		t.Fatalf("stored secret after an update = %q, want it encrypted", got)
	}
	if got := signingSecret(); got != replacement {
		t.Fatalf("after an update, deliveries would be signed with %q", got)
	}

	// A change to something else leaves the secret alone.
	rec = asAdmin(h.Update, http.MethodPatch, "/api/webhooks/1/", `{"name":"renamed"}`, admin,
		map[string]string{"id": fmt.Sprint(created.ID)})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename webhook: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if got := signingSecret(); got != replacement {
		t.Fatalf("after a rename, deliveries would be signed with %q", got)
	}

	// A secret has to be a string of the required length to be one at all.
	for _, body := range []string{`{"secret":"short"}`, `{"secret":12345678901234567890}`, `{"secret":null}`, `{"secret":["a"]}`} {
		rec = asAdmin(h.Update, http.MethodPatch, "/api/webhooks/1/", body, admin,
			map[string]string{"id": fmt.Sprint(created.ID)})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("update with %s: got %d, want 400", body, rec.Code)
		}
	}
	if got := signingSecret(); got != replacement {
		t.Fatalf("a refused update changed the secret to %q", got)
	}
}

// Secrets that were stored before they were encrypted on the way in, or that
// a backup of that age brings back, are encrypted where they lie: once, and
// without touching what already is.
func TestStoredSecretsFromBeforeAreEncrypted(t *testing.T) {
	db := setupDB(t)
	useSecretsKey(t, "the key of this installation")
	admin := mkUser(t, db, "admin", true)

	var webhookID, encryptedWebhookID, destID, olderDestID, plainDestID int
	if err := db.Get(&webhookID, `INSERT INTO webhooks (user_id, name, url, secret, events) VALUES ($1, 'old', 'https://ha.example/a', $2, '*') RETURNING id`,
		admin, testWebhookSecret); err != nil {
		t.Fatal(err)
	}
	already := crypto.EncryptSecret("already-encrypted-0123456789")
	if err := db.Get(&encryptedWebhookID, `INSERT INTO webhooks (user_id, name, url, secret, events) VALUES ($1, 'new', 'https://ha.example/b', $2, '*') RETURNING id`,
		admin, already); err != nil {
		t.Fatal(err)
	}
	// What an installation holds from before: the destination's password
	// encrypted, the saved passphrase next to it as typed.
	encryptedPassword := crypto.EncryptSecret("the-webdav-password")
	legacy := fmt.Sprintf(`{"url":"https://dav.example/","username":"u","password":%q,"encryption":{"salt_b64":"c2FsdA","verifier_b64":"dmVyaWZpZXI","passphrase":%q}}`,
		encryptedPassword, testPassphrase)
	if err := db.Get(&destID, `INSERT INTO backup_destinations (name, type, config) VALUES ('dav', 'webdav', $1::jsonb) RETURNING id`, legacy); err != nil {
		t.Fatal(err)
	}
	// And a destination from before any of its credentials were encrypted.
	if err := db.Get(&olderDestID, `INSERT INTO backup_destinations (name, type, config) VALUES ('bucket', 's3', $1::jsonb) RETURNING id`,
		`{"s3_bucket":"b","s3_access_key_id":"AKIAEXAMPLEKEYID","s3_secret_access_key":"the-s3-secret-key"}`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&plainDestID, `INSERT INTO backup_destinations (name, type, config) VALUES ('usb', 'local', '{"path":"/mnt/usb"}'::jsonb) RETURNING id`); err != nil {
		t.Fatal(err)
	}

	n, err := models.EncryptStoredSecrets(db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("rewrote %d rows, want the 3 that held secrets as typed", n)
	}

	if got := storedText(t, db, `SELECT secret FROM webhooks WHERE id = $1`, webhookID); !strings.HasPrefix(got, "enc:v1:") || crypto.DecryptSecret(got) != testWebhookSecret {
		t.Errorf("the webhook's secret is stored as %q", got)
	}
	if got := storedText(t, db, `SELECT secret FROM webhooks WHERE id = $1`, encryptedWebhookID); got != already {
		t.Errorf("a secret that was encrypted already was rewritten: %q", got)
	}
	stored := storedText(t, db, `SELECT config::text FROM backup_destinations WHERE id = $1`, destID)
	if strings.Contains(stored, testPassphrase) {
		t.Errorf("the destination still holds its passphrase as typed: %s", stored)
	}
	if !strings.Contains(stored, encryptedPassword) {
		t.Errorf("the destination's password was encrypted a second time: %s", stored)
	}
	d, err := models.GetBackupDestination(db, destID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Config()
	if err != nil {
		t.Fatal(err)
	}
	if c.Password != "the-webdav-password" || c.Encryption.SavedPassphrase() != testPassphrase ||
		c.URL != "https://dav.example/" || c.Username != "u" || c.Encryption.SaltB64 != "c2FsdA" || c.Encryption.VerifierB64 != "dmVyaWZpZXI" {
		t.Errorf("the destination reads back as %+v (encryption %+v)", c, c.Encryption)
	}
	stored = storedText(t, db, `SELECT config::text FROM backup_destinations WHERE id = $1`, olderDestID)
	if strings.Contains(stored, "AKIAEXAMPLEKEYID") || strings.Contains(stored, "the-s3-secret-key") {
		t.Errorf("the older destination still holds its keys as typed: %s", stored)
	}
	if d, err = models.GetBackupDestination(db, olderDestID); err != nil {
		t.Fatal(err)
	}
	if c, err = d.Config(); err != nil || c.S3AccessKeyID != "AKIAEXAMPLEKEYID" || c.S3SecretAccessKey != "the-s3-secret-key" || c.S3Bucket != "b" {
		t.Errorf("the older destination reads back as %+v (err=%v)", c, err)
	}
	if got := storedText(t, db, `SELECT config::text FROM backup_destinations WHERE id = $1`, plainDestID); got != `{"path": "/mnt/usb"}` {
		t.Errorf("a destination without secrets was rewritten: %s", got)
	}

	if n, err := models.EncryptStoredSecrets(db); err != nil || n != 0 {
		t.Errorf("a second pass rewrote %d rows (err=%v), want none", n, err)
	}
}

// Stored secrets are encrypted with a key that stays on the server and is
// not part of a backup. Restored onto another installation they cannot be
// read: a saved passphrase counts as not saved, and nothing that is saved
// afterwards destroys what is there.
func TestSecretsOfAnotherInstallationCountAsMissing(t *testing.T) {
	db := setupDB(t)
	useSecretsKey(t, "the key of the installation the backup came from")
	h, cfg := backupHandler(t, db)

	rec := asAdmin(h.CreateDestination, http.MethodPost, "/api/backups/destinations", fmt.Sprintf(
		`{"name":"offsite","type":"local","config":{"path":%q},"enable_encryption":true,"passphrase":%q,"save_passphrase":true}`,
		cfg.BackupsDir(), testPassphrase), 1, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create destination: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	var created struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	before := storedText(t, db, `SELECT config->'encryption'->>'passphrase' FROM backup_destinations WHERE id = $1`, created.ID)

	useSecretsKey(t, "the key of this installation")
	t.Cleanup(func() { useSecretsKey(t, "the key of this installation") })

	d, err := models.GetBackupDestination(db, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	c, err := d.Config()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Encryption.SavedPassphrase(); got != "" {
		t.Errorf("saved passphrase = %q, want none", got)
	}
	pub, err := d.PublicConfig()
	if err != nil {
		t.Fatal(err)
	}
	if saved := pub["encryption"].(map[string]any)["passphrase_saved"]; saved != false {
		t.Errorf("passphrase_saved = %v, want false", saved)
	}

	// Without a usable passphrase the destination takes no backup, rather
	// than one encrypted with something nobody knows.
	if handles, errs := backup.ResolveByIDs(db, cfg.BackupsDir(), cfg.BackupLocalRoots, []int{created.ID}, map[int]string{}); len(handles) != 0 || len(errs) != 1 {
		t.Errorf("resolved without a passphrase: handles=%+v errs=%v", handles, errs)
	}
	// With the passphrase given, it works as before.
	if handles, errs := backup.ResolveByIDs(db, cfg.BackupsDir(), cfg.BackupLocalRoots, []int{created.ID},
		map[int]string{created.ID: testPassphrase}); len(handles) != 1 || len(errs) != 0 || handles[0].Passphrase != testPassphrase {
		t.Errorf("resolved with the passphrase: handles=%+v errs=%v", handles, errs)
	}

	if n, err := models.EncryptStoredSecrets(db); err != nil || n != 0 {
		t.Errorf("the pass over stored secrets rewrote %d rows (err=%v), want none", n, err)
	}
	rec = asAdmin(h.UpdateDestination, http.MethodPatch, "/api/backups/destinations/1", `{"name":"renamed"}`, 1,
		map[string]string{"id": fmt.Sprint(created.ID)})
	if rec.Code != http.StatusOK {
		t.Fatalf("update destination: got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if after := storedText(t, db, `SELECT config->'encryption'->>'passphrase' FROM backup_destinations WHERE id = $1`, created.ID); after != before {
		t.Errorf("the stored passphrase changed from %q to %q", before, after)
	}
}
