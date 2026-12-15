package handlers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/crypto"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
	"github.com/mbentancour/babytracker/internal/photostore"
)

type MediaHandler struct {
	cfg     *config.Config
	db      *sqlx.DB
	display photoBroadcaster
}

func NewMediaHandler(cfg *config.Config, db *sqlx.DB, display photoBroadcaster) *MediaHandler {
	return &MediaHandler{cfg: cfg, db: db, display: display}
}

func (h *MediaHandler) broadcastIfPhoto() {
	if h.display != nil {
		h.display.BroadcastNewPhoto()
	}
}

// viewer identifies who is asking for a photo: by JWT header or by the
// refresh_token cookie. <img> tags can't send Authorization headers, so the
// cookie fallback lets browsers display photos while keeping them
// authenticated.
func (h *MediaHandler) viewer(r *http.Request) (int, bool) {
	if authHeader := r.Header.Get("Authorization"); authHeader != "" {
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) == 2 && parts[0] == "Bearer" {
			if claims, err := crypto.ValidateAccessToken(h.cfg.JWTSecret, parts[1]); err == nil {
				return claims.UserID, true
			}
		}
	}
	if cookie, err := r.Cookie("refresh_token"); err == nil && cookie.Value != "" {
		tokenHash := crypto.HashRefreshToken(cookie.Value)
		if rt, err := models.GetRefreshTokenByHash(h.db, tokenHash); err == nil {
			return rt.UserID, true
		}
	}
	return 0, false
}

func (h *MediaHandler) ServePhoto(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.viewer(r)
	if !ok {
		pagination.WriteError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	// Only image files directly inside the photos directory are served. That
	// leaves out the thumbnail cache: its files are reached through the
	// original (?size=...), which is what the access check below is about.
	name, ok := requestedPhoto(r)
	if !ok {
		http.NotFound(w, r)
		return
	}

	// Authorization: admins see everything, everyone else needs access to a
	// child the photo belongs to (see Permissions.CanViewPhoto). Fail closed:
	// a lookup error must deny.
	perms, err := models.LoadPermissions(h.db, userID)
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
		return
	}
	if !perms.Admin {
		photo, err := models.LookupPhoto(h.db, name)
		if err != nil {
			pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
			return
		}
		if !perms.CanViewPhoto(photo) {
			pagination.WriteError(w, http.StatusForbidden, "access denied")
			return
		}
	}

	fullPath := filepath.Join(h.cfg.PhotosDir(), name)
	if info, err := os.Stat(fullPath); err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	// Optional ?size=thumb|medium|large → serve a cached resized JPEG.
	// Falls back to original if the size is unknown or generation fails.
	if size := r.URL.Query().Get("size"); size != "" {
		thumbPath, err := ensureThumbnail(h.cfg.PhotosDir(), name, size)
		if err == nil && thumbPath != "" {
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("Content-Type", "image/jpeg")
			http.ServeFile(w, r, thumbPath)
			return
		}
		if err != nil {
			slog.Warn("thumbnail generation failed, serving original", "file", name, "size", size, "error", err)
		}
	}

	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, fullPath)
}

// childPicture returns a child's current profile picture. When the child
// cannot be read it answers the request and returns false.
func (h *MediaHandler) childPicture(w http.ResponseWriter, childID int) (string, bool) {
	var picture string
	err := h.db.Get(&picture, `SELECT COALESCE(picture, '') FROM children WHERE id = $1`, childID)
	if errors.Is(err, sql.ErrNoRows) {
		pagination.WriteError(w, http.StatusNotFound, "not found")
		return "", false
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update child")
		return "", false
	}
	return picture, true
}

// keepReplacedPicture puts a profile picture that has just been replaced into
// the child's gallery, unless something else still uses the file. Without
// this the file would belong to nobody.
func (h *MediaHandler) keepReplacedPicture(childID int, previous string) {
	if !isPhotoName(previous) {
		return
	}
	referenced, err := models.PhotoReferenced(h.db, previous)
	if err != nil {
		slog.Warn("could not keep the replaced profile picture in the gallery", "child", childID, "error", err)
		return
	}
	if referenced {
		return
	}
	if info, err := os.Stat(filepath.Join(h.cfg.PhotosDir(), previous)); err != nil || !info.Mode().IsRegular() {
		return
	}
	photo := models.Photo{
		Filename: previous,
		Caption:  "Profile photo",
		Date:     time.Now().Format("2006-01-02"),
	}
	if err := models.AddGalleryPhoto(h.db, &photo, childID); err != nil {
		slog.Warn("could not keep the replaced profile picture in the gallery", "child", childID, "error", err)
	}
}

func (h *MediaHandler) UploadChildPhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}
	previous, ok := h.childPicture(w, id)
	if !ok {
		return
	}

	// 5MB limit for photo uploads
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)

	file, _, err := r.FormFile("photo")
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "missing or invalid photo file")
		return
	}
	defer file.Close()

	name, err := storePhoto(h.cfg.PhotosDir(), fmt.Sprintf("child-%d", id), file)
	if err != nil {
		writeUploadError(w, err)
		return
	}

	child, err := models.UpdateChild(h.db, id, map[string]any{"picture": name})
	if err != nil {
		photostore.Remove(h.cfg.PhotosDir(), name)
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update child")
		return
	}
	h.keepReplacedPicture(id, previous)

	h.broadcastIfPhoto()
	pagination.WriteJSON(w, http.StatusOK, child)
}

// SetChildPhotoFromExisting sets a child's profile picture to an existing photo by filename.
// PUT /api/children/{id}/photo
func (h *MediaHandler) SetChildPhotoFromFilename(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	var req struct {
		Filename string `json:"filename"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Filename == "" {
		pagination.WriteError(w, http.StatusBadRequest, "filename is required")
		return
	}

	// The name must be a photo that is really there.
	if !isPhotoName(req.Filename) {
		pagination.WriteError(w, http.StatusBadRequest, "invalid filename")
		return
	}
	if info, err := os.Stat(filepath.Join(h.cfg.PhotosDir(), req.Filename)); err != nil || !info.Mode().IsRegular() {
		pagination.WriteError(w, http.StatusNotFound, "photo not found")
		return
	}

	previous, ok := h.childPicture(w, id)
	if !ok {
		return
	}

	child, err := models.UpdateChild(h.db, id, map[string]any{"picture": req.Filename})
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update child")
		return
	}
	if previous != req.Filename {
		h.keepReplacedPicture(id, previous)
	}

	pagination.WriteJSON(w, http.StatusOK, child)
}

// entryPhotoTables maps the entity type in an entry photo URL to its table.
var entryPhotoTables = map[string]string{
	"feedings":           "feedings",
	"sleep":              "sleep",
	"changes":            "changes",
	"tummy-times":        "tummy_times",
	"temperature":        "temperature",
	"weight":             "weight",
	"height":             "height",
	"head-circumference": "head_circumference",
	"pumping":            "pumping",
	"medications":        "medications",
	"milestones":         "milestones",
	"notes":              "notes",
	"bmi":                "bmi",
}

// swapPhotoColumn sets the photo column of one row and returns the value it
// had. Table and column must be trusted constants. sql.ErrNoRows means the
// row does not exist.
func swapPhotoColumn(db *sqlx.DB, table, column string, id int, name string) (string, error) {
	var previous string
	err := db.Get(&previous, fmt.Sprintf(`
		UPDATE %[1]s AS row SET %[2]s = $1
		FROM (SELECT id, COALESCE(%[2]s, '') AS name FROM %[1]s WHERE id = $2 FOR UPDATE) AS old
		WHERE row.id = old.id
		RETURNING old.name`, table, column), name, id)
	return previous, err
}

// replaceEntryPhoto stores the uploaded photo of one entry, points the entry
// at it and removes the file it replaces. On failure it answers the request
// and returns false.
func (h *MediaHandler) replaceEntryPhoto(w http.ResponseWriter, r *http.Request, table, prefix string, id int) (string, bool) {
	// RBAC middleware's /photo-suffix carve-out intentionally skips the
	// per-record check — this handler must enforce ownership itself or a
	// non-admin could overwrite any family's record photo.
	if !ensureWritable(w, r, h.db, table, id) {
		return "", false
	}

	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)

	file, _, err := r.FormFile("photo")
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "missing or invalid photo file")
		return "", false
	}
	defer file.Close()

	name, err := storePhoto(h.cfg.PhotosDir(), fmt.Sprintf("%s-%d", prefix, id), file)
	if err != nil {
		writeUploadError(w, err)
		return "", false
	}

	previous, err := swapPhotoColumn(h.db, table, "photo", id, name)
	if err != nil {
		photostore.Remove(h.cfg.PhotosDir(), name)
		if errors.Is(err, sql.ErrNoRows) {
			pagination.WriteError(w, http.StatusNotFound, "not found")
		} else {
			pagination.WriteError(w, http.StatusInternalServerError, "failed to update record")
		}
		return "", false
	}
	discardPhoto(h.db, h.cfg.PhotosDir(), previous, false)
	return name, true
}

// UploadEntryPhoto handles photo uploads for any entity type.
// POST /api/{entityType}/{id}/photo
func (h *MediaHandler) UploadEntryPhoto(w http.ResponseWriter, r *http.Request) {
	entityType := chi.URLParam(r, "entityType")
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	table, ok := entryPhotoTables[entityType]
	if !ok {
		pagination.WriteError(w, http.StatusBadRequest, "invalid entity type")
		return
	}

	name, ok := h.replaceEntryPhoto(w, r, table, entityType, id)
	if !ok {
		return
	}

	h.broadcastIfPhoto()
	pagination.WriteJSON(w, http.StatusOK, map[string]string{"photo": name})
}

// DeleteEntryPhoto removes the photo from an entity and deletes the file.
func (h *MediaHandler) DeleteEntryPhoto(w http.ResponseWriter, r *http.Request) {
	entityType := chi.URLParam(r, "entityType")
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	table, column := entryPhotoTables[entityType], "photo"
	if entityType == "children" {
		table, column = "children", "picture"
	}
	if table == "" {
		pagination.WriteError(w, http.StatusBadRequest, "invalid entity type")
		return
	}

	// Children are admin-only — RBAC middleware's adminWritePaths check on
	// /api/children/ already blocked non-admins before we got here. Every
	// other table is child-owned and needs a record-level ownership check
	// because the /photo-suffix RBAC carve-out skipped it.
	if table != "children" {
		if !ensureWritable(w, r, h.db, table, id) {
			return
		}
	}

	previous, err := swapPhotoColumn(h.db, table, column, id, "")
	if errors.Is(err, sql.ErrNoRows) {
		pagination.WriteError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to remove photo")
		return
	}
	discardPhoto(h.db, h.cfg.PhotosDir(), previous, false)

	w.WriteHeader(http.StatusNoContent)
}

func (h *MediaHandler) UploadMilestonePhoto(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		pagination.WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	if _, ok := h.replaceEntryPhoto(w, r, "milestones", "milestone", id); !ok {
		return
	}

	var ms models.Milestone
	if err := h.db.Get(&ms, `SELECT * FROM milestones WHERE id = $1`, id); err != nil {
		pagination.WriteError(w, http.StatusInternalServerError, "failed to update milestone")
		return
	}

	h.broadcastIfPhoto()
	pagination.WriteJSON(w, http.StatusOK, ms)
}
