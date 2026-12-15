package models

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
)

// childOwnedTables maps each child-scoped table to the RBAC feature that
// gates access to it. Used by EnsureRecordWritable to look up the record's
// real owner and check permission — closing the IDOR window where a caller
// could supply any ?child=N they had access to while targeting an arbitrary
// record id.
var childOwnedTables = map[string]string{
	"feedings":           "feeding",
	"sleep":              "sleep",
	"changes":            "diaper",
	"tummy_times":        "tummy",
	"temperature":        "temp",
	"weight":             "weight",
	"height":             "height",
	"head_circumference": "headcirc",
	"pumping":            "pumping",
	"bmi":                "bmi",
	"medications":        "medication",
	"milestones":         "milestone",
	"notes":              "note",
	"timers":             "feeding",
	// Uneaten milk shares the pumping permission rather than getting its own
	// feature. It's the same activity from the household's point of view, and
	// a separate feature would need role_permissions rows backfilled into
	// every existing install to avoid silently denying everyone.
	"milk_waste": "pumping",
}

// TableFeature returns the RBAC feature that gates a child-owned table.
func TableFeature(table string) (string, bool) {
	feature, ok := childOwnedTables[table]
	return feature, ok
}

// Sentinel errors returned by EnsureRecordWritable so handlers can map them
// to appropriate HTTP status codes without parsing strings.
var (
	ErrRecordNotFound = errors.New("record not found")
	ErrForbidden      = errors.New("forbidden")
)

// TagEntityTypeToTable maps the user-facing entity_type strings stored in
// entry_tags (see frontend/src/hooks/useBabyData.js tagTypes) to the
// underlying table whose child_id column we join against for tenancy
// scoping. Unknown entity_types must return empty results — never fall back
// to "no filter" (that was the original list-disclosure bug).
var TagEntityTypeToTable = map[string]string{
	"feeding":            "feedings",
	"sleep":              "sleep",
	"diaper":             "changes",
	"tummy_time":         "tummy_times",
	"pumping":            "pumping",
	"temperature":        "temperature",
	"medication":         "medications",
	"note":               "notes",
	"milestone":          "milestones",
	"weight":             "weight",
	"height":             "height",
	"head_circumference": "head_circumference",
	"bmi":                "bmi",
}

// GetRecordChildID returns the child_id a row belongs to. Table name must be
// in the child-owned allow-list — the fmt.Sprintf is safe because of that
// check.
func GetRecordChildID(db *sqlx.DB, table string, id int) (int, error) {
	if _, ok := childOwnedTables[table]; !ok {
		return 0, fmt.Errorf("table %q is not child-owned", table)
	}
	var childID int
	err := db.Get(&childID, fmt.Sprintf("SELECT child_id FROM %s WHERE id = $1", table), id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrRecordNotFound
	}
	return childID, err
}

// EnsureRecordWritable authorises a mutation (UPDATE/DELETE) on a child-scoped
// record. It looks up the record's real child_id and requires that the user
// has "write" access to that child for the table's feature.
//
// Returns ErrRecordNotFound if the row doesn't exist, ErrForbidden if it does
// but the user can't write it, or a wrapped error for infrastructure failures.
func EnsureRecordWritable(db *sqlx.DB, userID int, table string, id int) error {
	_, err := WritableRecordChild(db, userID, table, id)
	return err
}

// WritableRecordChild is EnsureRecordWritable for a caller that also wants to
// know whose record it is: on success it returns the child the row belongs
// to. The errors are the same.
func WritableRecordChild(db *sqlx.DB, userID int, table string, id int) (int, error) {
	feature, ok := childOwnedTables[table]
	if !ok {
		return 0, fmt.Errorf("table %q is not child-owned", table)
	}
	childID, err := GetRecordChildID(db, table, id)
	if err != nil {
		return 0, err
	}
	if CheckAccess(db, userID, childID, feature) != "write" {
		return 0, ErrForbidden
	}
	return childID, nil
}

// EnsureChildWritable authorises creating a row in a child-scoped table under
// childID: the user needs "write" access to that child for the table's
// feature. It is the create-side counterpart of EnsureRecordWritable, which
// has an existing row to look the child up from.
//
// Returns ErrForbidden when the user may not, or an error for a table that is
// not child-owned.
func EnsureChildWritable(db *sqlx.DB, userID int, table string, childID int) error {
	feature, ok := childOwnedTables[table]
	if !ok {
		return fmt.Errorf("table %q is not child-owned", table)
	}
	if CheckAccess(db, userID, childID, feature) != "write" {
		return ErrForbidden
	}
	return nil
}

// EnsurePhotoWritable authorises a mutation on a row in the photos table,
// whose child relationship is many-to-many via photo_children. Rules:
//   - Admins pass unconditionally (once the photo is confirmed to exist).
//   - Non-admins must have "photo" write access to at least one child the
//     photo is tagged with.
//   - Untagged photos (zero rows in photo_children) are only writable by
//     admins — non-admins get 403. This prevents tag-stripping attacks
//     from orphaning photos into the non-admin-inaccessible set.
func EnsurePhotoWritable(db *sqlx.DB, userID int, photoID int) error {
	var filename string
	err := db.Get(&filename, `SELECT filename FROM photos WHERE id = $1`, photoID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRecordNotFound
	}
	if err != nil {
		return err
	}

	var isAdmin bool
	db.Get(&isAdmin, `SELECT is_admin FROM users WHERE id = $1`, userID)
	if isAdmin {
		return nil
	}

	var childIDs []int
	if err := db.Select(&childIDs,
		`SELECT child_id FROM photo_children WHERE photo_filename = $1`, filename); err != nil {
		return err
	}
	for _, cid := range childIDs {
		if CheckAccess(db, userID, cid, "photo") == "write" {
			return nil
		}
	}
	return ErrForbidden
}
