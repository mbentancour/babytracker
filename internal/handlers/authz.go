package handlers

import (
	"errors"
	"net/http"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

// ensureWritable authorises a mutation on a child-owned record. The handler
// should call this at the top of UPDATE/DELETE endpoints and bail out when
// it returns false — an appropriate 403/404 response has already been written.
//
// This closes the IDOR where RBAC middleware trusts a caller-supplied
// ?child=N while the record itself belongs to a different child.
//
// It also tells the live-update stream whose record is about to change (see
// middleware.ChangeScope): an update or a delete names its record, not its
// child, so this is where the child becomes known.
func ensureWritable(w http.ResponseWriter, r *http.Request, db *sqlx.DB, table string, id int) bool {
	userID := middleware.GetUserID(r.Context())
	childID, err := models.WritableRecordChild(db, userID, table, id)
	if err != nil {
		switch {
		case errors.Is(err, models.ErrRecordNotFound):
			pagination.WriteError(w, http.StatusNotFound, "not found")
		case errors.Is(err, models.ErrForbidden):
			pagination.WriteError(w, http.StatusForbidden, "forbidden")
		default:
			pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		}
		return false
	}
	middleware.NoteChangedChild(r.Context(), childID)
	return true
}

// ensureCreatable authorises a create in a child-owned table under childID.
// A Create handler should call it with the child it is about to save under,
// taken from the body it decoded, before it does anything else, and bail out
// when it returns false: a 403 has already been written.
//
// The RBAC middleware checks the child a request names as well, but it reads
// the request for itself: the query string first, and the body only when it
// is declared as JSON. What it checked is therefore not necessarily the child
// the handler decoded. Checking the decoded value here is what ties the
// permission to the row that gets written.
//
// Like ensureWritable it also tells the live-update stream which child the
// change is about (see middleware.ChangeScope).
func ensureCreatable(w http.ResponseWriter, r *http.Request, db *sqlx.DB, table string, childID int) bool {
	userID := middleware.GetUserID(r.Context())
	if err := models.EnsureChildWritable(db, userID, table, childID); err != nil {
		if errors.Is(err, models.ErrForbidden) {
			pagination.WriteError(w, http.StatusForbidden, "forbidden")
		} else {
			pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		}
		return false
	}
	middleware.NoteChangedChild(r.Context(), childID)
	return true
}

// ensurePhotoWritable is the photos-table equivalent of ensureWritable: the
// photo must be tagged (via photo_children) with at least one child the user
// can write to.
func ensurePhotoWritable(w http.ResponseWriter, r *http.Request, db *sqlx.DB, photoID int) bool {
	userID := middleware.GetUserID(r.Context())
	if err := models.EnsurePhotoWritable(db, userID, photoID); err != nil {
		switch {
		case errors.Is(err, models.ErrRecordNotFound):
			pagination.WriteError(w, http.StatusNotFound, "not found")
		case errors.Is(err, models.ErrForbidden):
			pagination.WriteError(w, http.StatusForbidden, "forbidden")
		default:
			pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		}
		return false
	}
	return true
}

// readableChildren returns the children whose rows of a child-owned table the
// caller may read, for List-style handlers: the role a user has for a child
// decides feature by feature what they see of it. Admins get every child. On
// lookup failure it writes a 500 response and returns (nil, false); the
// handler should just `return`.
func readableChildren(w http.ResponseWriter, r *http.Request, db *sqlx.DB, table string) ([]int, bool) {
	feature, ok := models.TableFeature(table)
	if !ok {
		pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		return nil, false
	}
	return childrenWithFeature(w, r, db, feature)
}

// childrenWithFeature is readableChildren by feature name, for what is not a
// child-owned table (the photo gallery).
func childrenWithFeature(w http.ResponseWriter, r *http.Request, db *sqlx.DB, feature string) ([]int, bool) {
	userID := middleware.GetUserID(r.Context())
	ids, err := models.GetReadableChildIDs(db, userID, feature)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		return nil, false
	}
	return ids, true
}
