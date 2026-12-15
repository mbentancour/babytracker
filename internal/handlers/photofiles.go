package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
	"github.com/mbentancour/babytracker/internal/photostore"
)

// allowedImageTypes maps the image types an upload may have to the extension
// its file is stored with.
var allowedImageTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

// imageExts are the extensions a file in the photos directory must have to be
// listed in a gallery or served.
var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
}

// errNotAnImage is returned for an upload that is not one of allowedImageTypes.
var errNotAnImage = errors.New("file must be JPEG, PNG, WebP, or GIF")

// isPhotoName reports whether name can be a photo in the photos directory: a
// plain file name with an image extension.
func isPhotoName(name string) bool {
	return photostore.ValidName(name) && imageExts[strings.ToLower(filepath.Ext(name))]
}

// requestedPhoto returns the file name a media request asks for. Only files
// directly inside the photos directory can be asked for.
func requestedPhoto(r *http.Request) (string, bool) {
	name := chi.URLParam(r, "*")
	// chi matches on the escaped path when the request has one, and the
	// parameter is then still percent-encoded.
	if r.URL.RawPath != "" {
		unescaped, err := url.PathUnescape(name)
		if err != nil {
			return "", false
		}
		name = unescaped
	}
	name = strings.TrimPrefix(name, "photos/")
	return name, isPhotoName(name)
}

// imageExtension returns the extension for the image type found in the
// content of f, and rewinds f. The type the client declared is not consulted:
// the stored extension decides the Content-Type the file is later served with.
func imageExtension(f io.ReadSeeker) (string, error) {
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	ext, ok := allowedImageTypes[http.DetectContentType(head[:n])]
	if !ok {
		return "", errNotAnImage
	}
	return ext, nil
}

// storePhoto writes an upload into the photos directory and returns the name
// it was given: prefix, a random part and the extension that matches its
// content. The random part keeps names from being guessed from record ids.
// The file only appears under its final name once it is complete.
func storePhoto(photosDir, prefix string, src io.ReadSeeker) (string, error) {
	ext, err := imageExtension(src)
	if err != nil {
		return "", err
	}
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	name := prefix + "-" + hex.EncodeToString(random) + ext

	tmpPath := filepath.Join(photosDir, ".upload-"+name)
	tmp, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(tmp, src)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpPath, filepath.Join(photosDir, name))
	}
	if err != nil {
		os.Remove(tmpPath)
		return "", err
	}
	return name, nil
}

// writeUploadError answers a failed storePhoto.
func writeUploadError(w http.ResponseWriter, err error) {
	if errors.Is(err, errNotAnImage) {
		pagination.WriteError(w, http.StatusBadRequest, errNotAnImage.Error())
		return
	}
	slog.Error("could not store an uploaded photo", "error", err)
	pagination.WriteError(w, http.StatusInternalServerError, "failed to save photo")
}

// discardPhoto deletes a photo file and its cached thumbnails once nothing in
// the database points at it any more. Call it after the reference that was
// just dropped has been written.
//
// A file that was put into the photos directory by hand is not the
// application's to delete just because the entry, picture or child it was
// used for went away: it stays where it was found. deleteAny is for when
// someone asked for that very photo to be deleted.
//
// The name comes from the database, so it is not trusted: anything but a
// plain file name is left alone, and the removal cannot leave the photos
// directory.
func discardPhoto(db *sqlx.DB, photosDir, name string, deleteAny bool) {
	if !photostore.ValidName(name) {
		return
	}
	if !deleteAny && !models.StoredPhotoName(name) {
		return
	}
	referenced, err := models.PhotoReferenced(db, name)
	if err != nil {
		slog.Warn("could not check whether a photo is still in use; keeping the file", "file", name, "error", err)
		return
	}
	if referenced {
		return
	}
	if err := photostore.Remove(photosDir, name); err != nil {
		slog.Warn("could not delete a photo file", "file", name, "error", err)
		return
	}
	removeThumbnails(photosDir, name)
}

// removeThumbnails deletes the cached renditions of a photo.
func removeThumbnails(photosDir, name string) {
	root, err := os.OpenRoot(photosDir)
	if err != nil {
		return
	}
	defer root.Close()
	for size := range thumbnailSizes {
		root.Remove(filepath.Join(thumbnailDir, size, thumbnailName(name)))
	}
}
