package handlers

import (
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/models"
)

// sessionCheckInterval is how often an open stream looks whether the sign-in
// it was opened with still stands. A variable so that tests need not wait.
var sessionCheckInterval = 30 * time.Second

// sessionWatch lets a long-lived stream notice that the sign-in it was opened
// with has ended. An ordinary request is checked when it arrives; a stream
// stays open for hours.
type sessionWatch struct {
	db     *sqlx.DB
	userID int
	stamp  string
}

// watchSession notes the user's session stamp as a stream opens. The error is
// sql.ErrNoRows when the account does not exist.
func watchSession(db *sqlx.DB, userID int) (*sessionWatch, error) {
	user, err := models.GetUserByID(db, userID)
	if err != nil {
		return nil, err
	}
	return &sessionWatch{db: db, userID: userID, stamp: user.SessionStamp}, nil
}

// ended reports whether the user's sessions have ended since the stream
// opened: the account was deleted, or its sessions were ended (a password
// change, a restore). A database error is not taken for either.
func (s *sessionWatch) ended() bool {
	user, err := models.GetUserByID(s.db, s.userID)
	if errors.Is(err, sql.ErrNoRows) {
		return true
	}
	return err == nil && user.SessionStamp != s.stamp
}
