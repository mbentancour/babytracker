package handlers

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

type GalleryHandler struct {
	db  *sqlx.DB
	cfg *config.Config
}

func NewGalleryHandler(db *sqlx.DB, cfg *config.Config) *GalleryHandler {
	return &GalleryHandler{db: db, cfg: cfg}
}

type GalleryItem struct {
	ID             int     `db:"id" json:"id"`
	EntityType     string  `db:"entity_type" json:"entity_type"`
	Photo          string  `db:"photo" json:"photo"`
	Date           string  `db:"date" json:"date"`
	Label          string  `db:"label" json:"label"`
	Detail         *string `db:"detail" json:"detail"`
	TaggedChildren []int   `json:"tagged_children,omitempty"`
}

// List returns every photo visible in one child's gallery: their entry photos
// (feeding/sleep/height/…), their profile picture, photos tagged to them in
// photo_children, and untagged "shared" photos.
//
// Deliberate constraint: a photo tagged ONLY to a different child does not
// appear here even if the caller has access to both children. The UI's tag
// toggles only show children the caller can write to, so to add a second
// child's tag, open that first child's gallery (where the photo IS visible)
// and add the second child from there. Documented in USER-GUIDE.md → Photos.
func (h *GalleryHandler) List(w http.ResponseWriter, r *http.Request) {
	childIDStr := r.URL.Query().Get("child")
	if childIDStr == "" {
		pagination.WriteError(w, http.StatusBadRequest, "child parameter is required")
		return
	}
	childID, err := strconv.Atoi(childIDStr)
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid child id")
		return
	}

	// Verify the user has access to this child
	userID := middleware.GetUserID(r.Context())
	perms, err := models.LoadPermissions(h.db, userID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		return
	}
	if perms.Level(childID, "photo") == "none" {
		pagination.WriteError(w, http.StatusForbidden, "access denied")
		return
	}

	// Union query across all tables that have photos, including child profile
	query := `
		SELECT id, 'profile' AS entity_type, picture AS photo, updated_at::date::text AS date,
			CONCAT(first_name, ' ', last_name) AS label, 'Profile photo' AS detail
		FROM children WHERE id = $1 AND picture != ''
		UNION ALL
		SELECT id, 'weight' AS entity_type, photo, date::text AS date,
			CONCAT(weight, ' kg') AS label, notes AS detail
		FROM weight WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'height' AS entity_type, photo, date::text AS date,
			CONCAT(height, ' cm') AS label, notes AS detail
		FROM height WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'head_circumference' AS entity_type, photo, date::text AS date,
			CONCAT(head_circumference, ' cm') AS label, notes AS detail
		FROM head_circumference WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'milestone' AS entity_type, photo, date::text AS date,
			title AS label, description AS detail
		FROM milestones WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'temperature' AS entity_type, photo, time::date::text AS date,
			CONCAT(temperature, '°') AS label, notes AS detail
		FROM temperature WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'medication' AS entity_type, photo, time::date::text AS date,
			name AS label, CONCAT(dosage, ' ', dosage_unit) AS detail
		FROM medications WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'feeding' AS entity_type, photo, start_time::date::text AS date,
			CONCAT(type, ' - ', method) AS label, notes AS detail
		FROM feedings WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'sleep' AS entity_type, photo, start_time::date::text AS date,
			'Sleep' AS label, notes AS detail
		FROM sleep WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'tummy_time' AS entity_type, photo, start_time::date::text AS date,
			'Tummy Time' AS label, milestone AS detail
		FROM tummy_times WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'diaper' AS entity_type, photo, time::date::text AS date,
			'Diaper Change' AS label, notes AS detail
		FROM changes WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT id, 'note' AS entity_type, photo, time::date::text AS date,
			'Note' AS label, note AS detail
		FROM notes WHERE child_id = $1 AND photo != ''
		UNION ALL
		SELECT DISTINCT p.id, 'photo' AS entity_type, p.filename AS photo, p.date::text AS date,
			COALESCE(NULLIF(p.caption, ''), 'Photo') AS label, NULL AS detail
		FROM photos p
		JOIN photo_children pc ON pc.photo_filename = p.filename
		WHERE pc.child_id = $1
		ORDER BY date DESC
	`

	var items []GalleryItem
	if err := h.db.Select(&items, query, childID); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to load gallery")
		return
	}
	if items == nil {
		items = []GalleryItem{}
	}

	// The gallery is gated by the photo feature. What an entry says belongs
	// to the entry's own feature: a caller who may not read it gets the photo
	// without the entry's details.
	for i := range items {
		table, ok := models.TagEntityTypeToTable[items[i].EntityType]
		if !ok {
			continue
		}
		if feature, ok := models.TableFeature(table); ok && perms.Level(childID, feature) == "none" {
			items[i].Label = "Photo"
			items[i].Detail = nil
		}
	}

	// Add photos from the photos table that have NO child tags (shared)
	var sharedDBPhotos []GalleryItem
	h.db.Select(&sharedDBPhotos, `
		SELECT p.id, 'shared' AS entity_type, p.filename AS photo, p.date::text AS date,
			COALESCE(NULLIF(p.caption, ''), 'Photo') AS label, NULL AS detail
		FROM photos p
		LEFT JOIN photo_children pc ON pc.photo_filename = p.filename
		WHERE pc.id IS NULL
	`)
	items = append(items, sharedDBPhotos...)

	// Scan PhotosDir for files not tracked in any database table.
	// These are also "shared" photos — visible to all children until tagged.
	// Fail closed: with an incomplete list of tracked files, another child's
	// photo would be taken for an untracked one.
	tracked, err := models.TrackedPhotoFiles(h.db)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to load gallery")
		return
	}

	// Build a map of photo_filename -> tagged child IDs
	type photoTag struct {
		Filename string `db:"photo_filename"`
		ChildID  int    `db:"child_id"`
	}
	var tags []photoTag
	if err := h.db.Select(&tags, "SELECT photo_filename, child_id FROM photo_children"); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to load gallery")
		return
	}
	tagMap := make(map[string][]int)
	for _, t := range tags {
		tagMap[t.Filename] = append(tagMap[t.Filename], t.ChildID)
	}

	photosDir := h.cfg.PhotosDir()
	if entries, err := os.ReadDir(photosDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !isPhotoName(entry.Name()) {
				continue
			}
			if tracked[entry.Name()] {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			taggedChildren := tagMap[entry.Name()]
			// If tagged with specific children, only show for the requested child
			if len(taggedChildren) > 0 {
				found := false
				for _, cid := range taggedChildren {
					if cid == childID {
						found = true
						break
					}
				}
				if !found {
					continue
				}
			} else if !perms.Admin && !(&models.PhotoFile{Name: entry.Name()}).Shared() {
				// A file the application stored for someone and that has
				// lost its owner: for an admin to sort out, not shared.
				continue
			}
			entityType := "shared"
			if len(taggedChildren) > 0 {
				entityType = "photo"
			}
			items = append(items, GalleryItem{
				ID:             0,
				EntityType:     entityType,
				Photo:          entry.Name(),
				Date:           info.ModTime().Format("2006-01-02"),
				Label:          "Photo",
				Detail:         nil,
				TaggedChildren: taggedChildren,
			})
		}
	}

	// Also enrich DB-sourced items with their tags
	for i := range items {
		if tc, ok := tagMap[items[i].Photo]; ok && len(items[i].TaggedChildren) == 0 {
			items[i].TaggedChildren = tc
		}
	}

	pagination.WriteJSON(w, http.StatusOK, pagination.Response{
		Count:   len(items),
		Results: items,
	})
}

// TagPhoto sets which children a photo is tagged with.
// POST /api/gallery/tag
//
// child_ids is the wanted set of tags. Tags are only added for, and removed
// from, children whose gallery the caller may write to; the photo's other
// tags stay as they are.
func (h *GalleryHandler) TagPhoto(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Filename string `json:"filename"`
		ChildIDs []int  `json:"child_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Filename == "" {
		pagination.WriteError(w, http.StatusBadRequest, "filename is required")
		return
	}
	if !isPhotoName(req.Filename) {
		pagination.WriteError(w, http.StatusBadRequest, "invalid filename")
		return
	}

	// Verify file exists
	if info, err := os.Stat(filepath.Join(h.cfg.PhotosDir(), req.Filename)); err != nil || !info.Mode().IsRegular() {
		pagination.WriteError(w, http.StatusNotFound, "file not found")
		return
	}

	userID := middleware.GetUserID(r.Context())
	perms, err := models.LoadPermissions(h.db, userID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "database error")
		return
	}
	photo, err := models.LookupPhoto(h.db, req.Filename)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "database error")
		return
	}

	// Authorization: the photo itself must be the caller's to tag. Checking
	// the target children alone would let anyone who knows a file name pull
	// another child's photo into a gallery of their own.
	if !perms.CanTagPhoto(photo) {
		pagination.WriteError(w, http.StatusForbidden, "you don't have access to this photo")
		return
	}

	tagged := map[int]bool{}
	for _, owner := range photo.Owners {
		if owner.Feature == "photo" {
			tagged[owner.ChildID] = true
		}
	}
	wanted := map[int]bool{}
	var add, remove []int
	for _, childID := range req.ChildIDs {
		if wanted[childID] {
			continue
		}
		wanted[childID] = true
		if tagged[childID] {
			continue
		}
		if perms.Level(childID, "photo") != "write" {
			pagination.WriteError(w, http.StatusForbidden, "you don't have access to one or more of the selected children")
			return
		}
		add = append(add, childID)
	}
	// Only remove tags the caller is authorised over. Without this filter,
	// a caller could strip tags for children they can't access (e.g. another
	// family's), silently orphaning the photo from those children's galleries.
	for childID := range tagged {
		if !wanted[childID] && perms.Level(childID, "photo") == "write" {
			remove = append(remove, childID)
		}
	}

	if err := models.RetagPhoto(h.db, req.Filename, add, remove); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update tags")
		return
	}

	for _, childID := range remove {
		delete(tagged, childID)
	}
	for _, childID := range add {
		tagged[childID] = true
	}
	childIDs := make([]int, 0, len(tagged))
	for childID := range tagged {
		childIDs = append(childIDs, childID)
	}
	sort.Ints(childIDs)

	pagination.WriteJSON(w, http.StatusOK, map[string]any{
		"filename":  req.Filename,
		"child_ids": childIDs,
	})
}
