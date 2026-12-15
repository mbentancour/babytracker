// Package firstrun decides whether an instance is still waiting for its first
// account.
//
// While it is, registration and the setup-time restore are open to anyone who
// can reach the server. "No users in the database" alone is not a safe signal
// for that state: a database that was emptied or replaced would put a running
// instance, with its photos and settings still on disk, back into open
// registration. A marker file in the data directory therefore records that
// setup has happened. Once it exists, an empty users table no longer opens
// anything; an operator who really wants to start over deletes the file.
package firstrun

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/mbentancour/babytracker/internal/models"
)

const markerName = ".initialized"

// MarkerPath is the file that records that first-time setup has been done.
func MarkerPath(dataDir string) string {
	return filepath.Join(dataDir, markerName)
}

// Pending reports whether the instance is waiting for its first account: it
// has no users and has never been set up.
func Pending(db *sqlx.DB, dataDir string) (bool, error) {
	count, err := models.CountUsers(db)
	if err != nil {
		return false, err
	}
	if count > 0 {
		MarkDone(dataDir)
		return false, nil
	}
	return !done(dataDir), nil
}

// done reports whether the marker exists. A marker that cannot be checked
// counts as present, so a permission problem never reopens registration.
func done(dataDir string) bool {
	_, err := os.Stat(MarkerPath(dataDir))
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

var warnOnce sync.Once

// MarkDone records that first-time setup has happened. It is cheap to call
// repeatedly. A data directory that cannot be written is logged once and
// otherwise ignored.
func MarkDone(dataDir string) {
	if done(dataDir) {
		return
	}
	err := os.WriteFile(MarkerPath(dataDir), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0600)
	if err != nil {
		warnOnce.Do(func() {
			slog.Warn("could not record that first-time setup is complete", "path", MarkerPath(dataDir), "error", err)
		})
	}
}

// Sync is called once at startup. It records setup as done for an instance
// that already has users, and explains the locked state of one that has been
// set up but has an empty database.
func Sync(db *sqlx.DB, dataDir string) {
	count, err := models.CountUsers(db)
	if err != nil {
		slog.Warn("could not count users at startup", "error", err)
		return
	}
	if count > 0 {
		MarkDone(dataDir)
		return
	}
	if done(dataDir) {
		slog.Warn("the database has no user accounts, but this instance has been set up before; "+
			"registration stays closed. Restore the database, or delete the marker file and restart "+
			"to run first-time setup again", "marker", MarkerPath(dataDir))
	}
}
