package models

import (
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/crypto"
)

type Webhook struct {
	ID     int    `db:"id" json:"id"`
	UserID int    `db:"user_id" json:"user_id"`
	Name   string `db:"name" json:"name"`
	URL    string `db:"url" json:"url"`
	// Secret signs the deliveries. Encrypted at rest; the functions here
	// take and return it in the clear. One that this server cannot decrypt
	// comes back still wrapped (crypto.IsEncrypted).
	Secret          string     `db:"secret" json:"-"`
	Events          string     `db:"events" json:"events"`
	Active          bool       `db:"active" json:"active"`
	LastTriggeredAt *time.Time `db:"last_triggered_at" json:"last_triggered_at"`
	LastStatusCode  *int       `db:"last_status_code" json:"last_status_code"`
	CreatedAt       time.Time  `db:"created_at" json:"created_at"`
	// APITokenID is the API token the webhook was registered with, nil when
	// it was created from a signed-in session or with an admin token. The
	// webhook belongs to that token: it is deleted with it, and stops
	// receiving events when it expires.
	APITokenID *int `db:"api_token_id" json:"api_token_id"`
}

type WebhookInput struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Secret string `json:"secret"`
	Events string `json:"events"`
	Active *bool  `json:"active"`
}

// ListWebhooks returns a user's webhooks. With onlyToken set, only the ones
// registered with that API token: the limit for a token that is not an admin
// one, here and in GetWebhook and DeleteWebhook.
func ListWebhooks(db *sqlx.DB, userID int, onlyToken *int) ([]Webhook, error) {
	var webhooks []Webhook
	err := db.Select(&webhooks,
		`SELECT * FROM webhooks
		 WHERE user_id = $1 AND ($2::int IS NULL OR api_token_id = $2)
		 ORDER BY created_at DESC`,
		userID, onlyToken,
	)
	if err != nil {
		return nil, err
	}
	if webhooks == nil {
		webhooks = []Webhook{}
	}
	decryptWebhookSecrets(webhooks)
	return webhooks, nil
}

func decryptWebhookSecrets(webhooks []Webhook) {
	for i := range webhooks {
		webhooks[i].Secret = crypto.DecryptSecret(webhooks[i].Secret)
	}
}

func CreateWebhook(db *sqlx.DB, w *Webhook) error {
	err := db.QueryRowx(
		`INSERT INTO webhooks (user_id, name, url, secret, events, active, api_token_id)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *`,
		w.UserID, w.Name, w.URL, crypto.EncryptSecret(w.Secret), w.Events, w.Active, w.APITokenID,
	).StructScan(w)
	w.Secret = crypto.DecryptSecret(w.Secret)
	return err
}

// GetWebhook returns one of a user's webhooks, or sql.ErrNoRows.
func GetWebhook(db *sqlx.DB, id int, userID int, onlyToken *int) (*Webhook, error) {
	var w Webhook
	err := db.Get(&w,
		`SELECT * FROM webhooks
		 WHERE id = $1 AND user_id = $2 AND ($3::int IS NULL OR api_token_id = $3)`,
		id, userID, onlyToken,
	)
	if err != nil {
		return nil, err
	}
	w.Secret = crypto.DecryptSecret(w.Secret)
	return &w, nil
}

func UpdateWebhook(db *sqlx.DB, id int, userID int, updates map[string]any) (*Webhook, error) {
	// Add user_id check to the WHERE clause for safety
	updates["user_id"] = userID
	if secret, ok := updates["secret"].(string); ok {
		updates["secret"] = crypto.EncryptSecret(secret)
	}
	query, args := buildUpdateQueryWithExtraCondition("webhooks", id, updates, "user_id")
	var w Webhook
	err := db.QueryRowx(query, args...).StructScan(&w)
	w.Secret = crypto.DecryptSecret(w.Secret)
	return &w, err
}

func DeleteWebhook(db *sqlx.DB, id int, userID int, onlyToken *int) error {
	_, err := db.Exec(
		`DELETE FROM webhooks
		 WHERE id = $1 AND user_id = $2 AND ($3::int IS NULL OR api_token_id = $3)`,
		id, userID, onlyToken,
	)
	return err
}

// GetActiveWebhooksForEvent returns the webhooks an event goes to. Events
// cover every child, so a webhook receives them only while its owner is an
// admin, and one that was registered with an API token only until the token
// expires.
func GetActiveWebhooksForEvent(db *sqlx.DB, event string) ([]Webhook, error) {
	var webhooks []Webhook
	err := db.Select(&webhooks,
		`SELECT w.* FROM webhooks w
		 JOIN users u ON u.id = w.user_id AND u.is_admin
		 LEFT JOIN api_tokens t ON t.id = w.api_token_id
		 WHERE w.active = TRUE AND (w.events = '*' OR w.events LIKE '%' || $1 || '%')
		   AND (t.id IS NULL OR t.expires_at IS NULL OR t.expires_at > NOW())`,
		event,
	)
	if err != nil {
		return nil, err
	}
	if webhooks == nil {
		webhooks = []Webhook{}
	}
	decryptWebhookSecrets(webhooks)
	return webhooks, nil
}

func UpdateWebhookStatus(db *sqlx.DB, id int, statusCode int) error {
	_, err := db.Exec(
		`UPDATE webhooks SET last_triggered_at = NOW(), last_status_code = $1 WHERE id = $2`,
		statusCode, id,
	)
	return err
}
