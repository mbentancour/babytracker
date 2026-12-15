package models

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
)

// photoTables lists the child-owned tables whose rows can carry a photo.
var photoTables = []string{
	"bmi", "changes", "feedings", "head_circumference", "height", "medications",
	"milestones", "notes", "pumping", "sleep", "temperature", "tummy_times", "weight",
}

// PhotoTables returns the child-owned tables whose rows can carry a photo.
func PhotoTables() []string {
	return append([]string(nil), photoTables...)
}

// HasPhotoColumn reports whether rows of the table can carry a photo.
func HasPhotoColumn(table string) bool {
	for _, t := range photoTables {
		if t == table {
			return true
		}
	}
	return false
}

// ProfilePicture is the PhotoOwner.Feature of a child's profile picture.
const ProfilePicture = "profile"

// PhotoOwner is one reason a photo file belongs to a child: an entry it is
// attached to, the child's profile picture, or a gallery tag.
type PhotoOwner struct {
	ChildID int `db:"child_id"`
	// Feature is the RBAC feature of the entry the photo is attached to,
	// "photo" for a gallery tag, or ProfilePicture.
	Feature string `db:"feature"`
}

// PhotoFile is what the database knows about one file in the photos directory.
type PhotoFile struct {
	Name   string
	Owners []PhotoOwner
	// InGallery is set when the file has a gallery row (the photos table).
	InGallery bool
}

// storedPhotoName matches the names the application gives the files it stores:
// "<kind>-<id>" followed by an optional timestamp or random part and the
// extension of an accepted image type.
var storedPhotoName = regexp.MustCompile(
	`^(?:feedings|sleep|changes|tummy-times|temperature|weight|height|head-circumference|` +
		`pumping|medications|milestones|notes|bmi|milestone|child|photo)` +
		`-[0-9]+(?:-[0-9a-f]+)?\.(?:jpg|png|webp|gif)$`)

// StoredPhotoName reports whether name is one the application gives the files
// it stores, as opposed to a file that was put into the photos directory by
// hand.
func StoredPhotoName(name string) bool {
	return storedPhotoName.MatchString(name)
}

// Shared reports whether the file is for everyone: it belongs to no child and
// is either a gallery photo whose tags were all removed or a file that was
// put into the photos directory by hand. Shared files are listed in every
// gallery until someone tags them.
//
// A file the application stored for an entry or a child and that has since
// lost its owner is not shared. Nothing says who it was for any more, so only
// admins get to see it.
func (f *PhotoFile) Shared() bool {
	return len(f.Owners) == 0 && (f.InGallery || !StoredPhotoName(f.Name))
}

// galleryRow marks, in photoOwnersQuery's result, that the file has a row in
// the photos table. It is not an owner.
const galleryRow = "gallery"

// photoOwnersQuery selects every (child, feature) a file name ($1) belongs
// to, plus a galleryRow marker when the file has a gallery row.
var photoOwnersQuery = func() string {
	parts := make([]string, 0, len(photoTables)+3)
	for _, table := range photoTables {
		parts = append(parts, fmt.Sprintf(
			"SELECT child_id, '%s' AS feature FROM %s WHERE photo = $1", childOwnedTables[table], table))
	}
	parts = append(parts,
		"SELECT id AS child_id, '"+ProfilePicture+"' AS feature FROM children WHERE picture = $1",
		"SELECT child_id, 'photo' AS feature FROM photo_children WHERE photo_filename = $1",
		"SELECT 0 AS child_id, '"+galleryRow+"' AS feature FROM photos WHERE filename = $1")
	return strings.Join(parts, "\nUNION ALL ")
}()

// LookupPhoto returns what the database knows about a file name: the children
// it belongs to and why, and whether it has a gallery row.
func LookupPhoto(db sqlx.Queryer, filename string) (*PhotoFile, error) {
	var rows []PhotoOwner
	if err := sqlx.Select(db, &rows, photoOwnersQuery, filename); err != nil {
		return nil, err
	}
	f := &PhotoFile{Name: filename}
	for _, row := range rows {
		if row.Feature == galleryRow {
			f.InGallery = true
			continue
		}
		f.Owners = append(f.Owners, row)
	}
	return f, nil
}

// PhotoReferenced reports whether anything in the database still points at
// the file: an entry, a profile picture, a gallery tag or a gallery row. A
// file is only ever deleted once this is false.
func PhotoReferenced(db sqlx.Queryer, filename string) (bool, error) {
	f, err := LookupPhoto(db, filename)
	if err != nil {
		return false, err
	}
	return f.InGallery || len(f.Owners) > 0, nil
}

// ChildPhotoFiles returns the file names of every photo that belongs to the
// child: the photos of its entries, its profile picture and the files tagged
// with it.
func ChildPhotoFiles(db sqlx.Queryer, childID int) ([]string, error) {
	parts := make([]string, 0, len(photoTables)+2)
	for _, table := range photoTables {
		parts = append(parts, fmt.Sprintf("SELECT photo FROM %s WHERE child_id = $1 AND photo <> ''", table))
	}
	parts = append(parts,
		"SELECT picture FROM children WHERE id = $1 AND picture <> ''",
		"SELECT photo_filename FROM photo_children WHERE child_id = $1")
	var names []string
	err := sqlx.Select(db, &names, strings.Join(parts, "\nUNION "), childID)
	return names, err
}

// TrackedPhotoFiles returns every file name the database refers to, as a set.
func TrackedPhotoFiles(db sqlx.Queryer) (map[string]bool, error) {
	parts := make([]string, 0, len(photoTables)+3)
	for _, table := range photoTables {
		parts = append(parts, fmt.Sprintf("SELECT photo FROM %s WHERE photo <> ''", table))
	}
	parts = append(parts,
		"SELECT picture FROM children WHERE picture <> ''",
		"SELECT filename FROM photos")
	var names []string
	if err := sqlx.Select(db, &names, strings.Join(parts, "\nUNION ")); err != nil {
		return nil, err
	}
	tracked := make(map[string]bool, len(names))
	for _, name := range names {
		tracked[name] = true
	}
	return tracked, nil
}

// DeleteChild deletes a child with everything that belongs to it, and returns
// the photo files that belonged to it: the caller removes those that nothing
// refers to any more.
//
// Gallery photos that were tagged with this child alone are deleted with it.
// Their rows would otherwise stay behind untagged, which shares a photo with
// everyone.
func DeleteChild(db *sqlx.DB, id int) ([]string, error) {
	tx, err := db.Beginx()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	files, err := ChildPhotoFiles(tx, id)
	if err != nil {
		return nil, err
	}
	var tagged []string
	if err := tx.Select(&tagged, `SELECT photo_filename FROM photo_children WHERE child_id = $1`, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM children WHERE id = $1`, id); err != nil {
		return nil, err
	}
	if len(tagged) > 0 {
		query, args, err := sqlx.In(`
			DELETE FROM photos
			WHERE filename IN (?)
			  AND NOT EXISTS (SELECT 1 FROM photo_children pc WHERE pc.photo_filename = photos.filename)`,
			tagged)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(tx.Rebind(query), args...); err != nil {
			return nil, err
		}
	}
	return files, tx.Commit()
}

// Permissions is what one user may do, child by child and feature by feature.
type Permissions struct {
	Admin    bool
	children map[int]map[string]string
}

// LoadPermissions reads a user's permissions in one go, for a caller that has
// several checks to make. A user that does not exist has none.
func LoadPermissions(db *sqlx.DB, userID int) (*Permissions, error) {
	p := &Permissions{children: map[int]map[string]string{}}
	err := db.Get(&p.Admin, `SELECT is_admin FROM users WHERE id = $1`, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if p.Admin {
		return p, nil
	}

	var rows []struct {
		ChildID int    `db:"child_id"`
		Feature string `db:"feature"`
		Level   string `db:"access_level"`
	}
	err = db.Select(&rows, `
		SELECT uc.child_id,
		       COALESCE(rp.feature, '') AS feature,
		       COALESCE(rp.access_level, 'none') AS access_level
		FROM user_children uc
		LEFT JOIN role_permissions rp ON rp.role_id = uc.role_id
		WHERE uc.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		features := p.children[row.ChildID]
		if features == nil {
			features = map[string]string{}
			p.children[row.ChildID] = features
		}
		if row.Feature != "" {
			features[row.Feature] = row.Level
		}
	}
	return p, nil
}

// Level returns the user's access level to one feature of one child: "none",
// "read" or "write".
func (p *Permissions) Level(childID int, feature string) string {
	if p.Admin {
		return "write"
	}
	switch level := p.children[childID][feature]; level {
	case "read", "write":
		return level
	}
	return "none"
}

// HasChild reports whether the child is assigned to the user at all.
func (p *Permissions) HasChild(childID int) bool {
	if p.Admin {
		return true
	}
	_, ok := p.children[childID]
	return ok
}

// ChildrenWith returns the children assigned to the user for which the access
// level to the feature is at least "read", or "write" when write is set.
// Admins have no assignments: check Admin first.
func (p *Permissions) ChildrenWith(feature string, write bool) []int {
	var ids []int
	for childID := range p.children {
		level := p.Level(childID, feature)
		if level == "write" || (!write && level == "read") {
			ids = append(ids, childID)
		}
	}
	sort.Ints(ids)
	return ids
}

// CanViewPhoto reports whether the user may see the photo.
//
// A photo attached to an entry is visible with read access to that kind of
// entry or to the child's gallery, a profile picture to everyone the child is
// assigned to, a tagged photo with read access to that child's gallery. A
// shared photo is in every gallery, so read access to any one of them is
// enough.
func (p *Permissions) CanViewPhoto(f *PhotoFile) bool {
	if p.Admin {
		return true
	}
	if len(f.Owners) == 0 {
		return f.Shared() && len(p.ChildrenWith("photo", false)) > 0
	}
	for _, o := range f.Owners {
		switch {
		case o.Feature == ProfilePicture:
			if p.HasChild(o.ChildID) {
				return true
			}
		case p.Level(o.ChildID, o.Feature) != "none", p.Level(o.ChildID, "photo") != "none":
			return true
		}
	}
	return false
}

// CanTagPhoto reports whether the user may change which children the photo is
// tagged with. That takes write access to the gallery of a child the photo
// already belongs to. A shared photo belongs to nobody yet: it can be claimed
// by anyone who may add it to a gallery, which the caller checks for every
// tag it adds.
func (p *Permissions) CanTagPhoto(f *PhotoFile) bool {
	if p.Admin {
		return true
	}
	if len(f.Owners) == 0 {
		return f.Shared()
	}
	for _, o := range f.Owners {
		if p.Level(o.ChildID, "photo") == "write" {
			return true
		}
	}
	return false
}
