package models

import (
	"encoding/json"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/crypto"
)

// EncryptStoredSecrets wraps the secrets that are in the database as they
// were typed: webhook secrets and backup destination credentials from before
// they were encrypted on the way in, or from a restored backup of that age.
// It reports how many rows it rewrote. Rows that are already encrypted are
// left alone, including the ones this server cannot decrypt.
func EncryptStoredSecrets(db *sqlx.DB) (int, error) {
	if !crypto.SecretsReady() {
		return 0, nil
	}
	rewritten := 0

	var webhooks []struct {
		ID     int    `db:"id"`
		Secret string `db:"secret"`
	}
	if err := db.Select(&webhooks, `SELECT id, secret FROM webhooks WHERE secret <> ''`); err != nil {
		return rewritten, err
	}
	for _, w := range webhooks {
		if crypto.IsEncrypted(w.Secret) {
			continue
		}
		// Only if the row still holds what was read: a secret changed in the
		// meantime was encrypted by the change.
		res, err := db.Exec(`UPDATE webhooks SET secret = $1 WHERE id = $2 AND secret = $3`,
			crypto.EncryptSecret(w.Secret), w.ID, w.Secret)
		if err != nil {
			return rewritten, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rewritten++
		}
	}

	destinations, err := ListBackupDestinations(db)
	if err != nil {
		return rewritten, err
	}
	for _, d := range destinations {
		var c BackupDestinationConfig
		if len(d.ConfigJSON) == 0 || json.Unmarshal(d.ConfigJSON, &c) != nil || !c.hasPlainSecret() {
			continue
		}
		encryptSecretFields(&c)
		encoded, err := json.Marshal(c)
		if err != nil {
			return rewritten, err
		}
		res, err := db.Exec(`UPDATE backup_destinations SET config = $1 WHERE id = $2 AND config = $3::jsonb`,
			encoded, d.ID, d.ConfigJSON)
		if err != nil {
			return rewritten, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			rewritten++
		}
	}
	return rewritten, nil
}

// hasPlainSecret reports whether a config as stored holds a secret that is
// not encrypted.
func (c *BackupDestinationConfig) hasPlainSecret() bool {
	secrets := []string{c.Password, c.S3AccessKeyID, c.S3SecretAccessKey}
	if c.Encryption != nil && c.Encryption.Passphrase != nil {
		secrets = append(secrets, *c.Encryption.Passphrase)
	}
	for _, s := range secrets {
		if s != "" && !crypto.IsEncrypted(s) {
			return true
		}
	}
	return false
}
