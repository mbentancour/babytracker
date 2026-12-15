package models

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/crypto"
)

type User struct {
	ID           int    `db:"id" json:"id"`
	Username     string `db:"username" json:"username"`
	PasswordHash string `db:"password_hash" json:"-"`
	IsAdmin      bool   `db:"is_admin" json:"is_admin"`
	// UI is the id of the UI this user gets by default; "" is the default UI.
	UI string `db:"ui" json:"ui"`
	// SessionStamp is carried by the access tokens issued to the user, and an
	// access token is refused once it differs. Giving the user a new one
	// therefore ends every session they have.
	SessionStamp string    `db:"session_stamp" json:"-"`
	CreatedAt    time.Time `db:"created_at" json:"created_at"`
	UpdatedAt    time.Time `db:"updated_at" json:"updated_at"`
}

// A new account starts with a session stamp of its own, so that a token of
// an earlier account that had the same id (ids start over after a restore)
// is not taken for one of this account.
func CreateUser(db *sqlx.DB, username, passwordHash string, isAdmin bool) (*User, error) {
	stamp, err := crypto.NewSessionStamp()
	if err != nil {
		return nil, err
	}
	var user User
	err = db.QueryRowx(
		`INSERT INTO users (username, password_hash, is_admin, session_stamp) VALUES ($1, $2, $3, $4) RETURNING *`,
		username, passwordHash, isAdmin, stamp,
	).StructScan(&user)
	return &user, err
}

// SetUserPassword stores a new password hash and ends every session of the
// user: the refresh tokens are deleted, and the access tokens issued so far
// stop being good. It returns the user as it is afterwards, or sql.ErrNoRows.
func SetUserPassword(db *sqlx.DB, id int, passwordHash string) (*User, error) {
	stamp, err := crypto.NewSessionStamp()
	if err != nil {
		return nil, err
	}
	tx, err := db.Beginx()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var user User
	if err := tx.QueryRowx(
		`UPDATE users SET password_hash = $1, session_stamp = $2, updated_at = NOW() WHERE id = $3 RETURNING *`,
		passwordHash, stamp, id,
	).StructScan(&user); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM refresh_tokens WHERE user_id = $1`, id); err != nil {
		return nil, err
	}
	return &user, tx.Commit()
}

// EndAllSessions signs every user out, as SetUserPassword does for one.
func EndAllSessions(db *sqlx.DB) error {
	stamp, err := crypto.NewSessionStamp()
	if err != nil {
		return err
	}
	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE users SET session_stamp = $1`, stamp); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM refresh_tokens`); err != nil {
		return err
	}
	return tx.Commit()
}

// ErrUsersExist is returned by CreateFirstUser when an account already exists.
var ErrUsersExist = errors.New("an account already exists")

// CreateFirstUser creates the first account of an instance, which is always
// an admin. The users table is locked for the check and the insert, so two
// registrations racing on a fresh instance cannot both become its first admin.
func CreateFirstUser(db *sqlx.DB, username, passwordHash string) (*User, error) {
	tx, err := db.Beginx()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return nil, err
	}
	var count int
	if err := tx.Get(&count, `SELECT COUNT(*) FROM users`); err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, ErrUsersExist
	}
	stamp, err := crypto.NewSessionStamp()
	if err != nil {
		return nil, err
	}
	var user User
	if err := tx.QueryRowx(
		`INSERT INTO users (username, password_hash, is_admin, session_stamp) VALUES ($1, $2, TRUE, $3) RETURNING *`,
		username, passwordHash, stamp,
	).StructScan(&user); err != nil {
		return nil, err
	}
	return &user, tx.Commit()
}

// DeleteUser removes an account and returns it, or nil when there is no
// account with that id.
func DeleteUser(db *sqlx.DB, id int) (*User, error) {
	// Don't allow deleting the last admin
	var adminCount int
	db.Get(&adminCount, `SELECT COUNT(*) FROM users WHERE is_admin = TRUE`)
	var isAdmin bool
	db.Get(&isAdmin, `SELECT is_admin FROM users WHERE id = $1`, id)
	if isAdmin && adminCount <= 1 {
		return nil, fmt.Errorf("cannot delete the last admin")
	}
	var user User
	return removed(&user, db.Get(&user, `DELETE FROM users WHERE id = $1 RETURNING *`, id))
}

func GetUserByUsername(db *sqlx.DB, username string) (*User, error) {
	var user User
	err := db.Get(&user, `SELECT * FROM users WHERE username = $1`, username)
	return &user, err
}

func GetUserByID(db *sqlx.DB, id int) (*User, error) {
	var user User
	err := db.Get(&user, `SELECT * FROM users WHERE id = $1`, id)
	return &user, err
}

func CountUsers(db *sqlx.DB) (int, error) {
	var count int
	err := db.Get(&count, `SELECT COUNT(*) FROM users`)
	return count, err
}

// SetUserUI stores which UI a user gets by default. It reports false when no
// such user exists.
func SetUserUI(db *sqlx.DB, id int, ui string) (bool, error) {
	res, err := db.Exec(`UPDATE users SET ui = $1, updated_at = NOW() WHERE id = $2`, ui, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// defaultUIKey is the settings row that holds the UI for every account that
// has not chosen one of its own.
const defaultUIKey = "default_ui"

// GetDefaultUI returns the installation-wide default UI, or "" when none has
// been set (the frontend then uses its built-in default).
func GetDefaultUI(db *sqlx.DB) (string, error) {
	var ui string
	err := db.Get(&ui, `SELECT value FROM settings WHERE key = $1`, defaultUIKey)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return ui, err
}

// SetDefaultUI stores the installation-wide default UI. "" clears it.
func SetDefaultUI(db *sqlx.DB, ui string) error {
	_, err := db.Exec(
		`INSERT INTO settings (key, value) VALUES ($1, $2)
		 ON CONFLICT (key) DO UPDATE SET value = $2`, defaultUIKey, ui)
	return err
}
