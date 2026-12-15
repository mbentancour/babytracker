package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/pagination"
)

// Map URL path prefixes to feature names for permission checking
var pathFeatureMap = map[string]string{
	"/api/feedings/":           "feeding",
	"/api/sleep/":              "sleep",
	"/api/changes/":            "diaper",
	"/api/tummy-times/":        "tummy",
	"/api/temperature/":        "temp",
	"/api/weight/":             "weight",
	"/api/height/":             "height",
	"/api/head-circumference/": "headcirc",
	"/api/pumping/":            "pumping",
	// Uneaten milk and the stock summary derived from it are gated by the
	// pumping permission — see the note in models/access.go.
	"/api/milk-waste/": "pumping",
	"/api/milk-stock":  "pumping",
	"/api/bmi/":                "bmi",
	"/api/medications/":        "medication",
	"/api/milestones/":         "milestone",
	"/api/notes/":              "note",
	"/api/photos/":             "photo",
	"/api/timers/":             "feeding",
	"/api/gallery/":            "photo",
}

// Paths that bypass RBAC entirely (auth still required)
var bypassPaths = map[string]bool{
	"/api/config":         true,
	"/api/auth/":          true,
	"/api/users/me":       true,
	"/api/display":        true,
	"/api/display/events": true,
	"/api/backups/":       true,
	"/api/import/":        true,
}

// Paths that only admins can write to (GET is open to all authenticated users)
var adminWritePaths = map[string]bool{
	"/api/children/": true,
	"/api/tags/":     true,
	"/api/tokens/":   true,
	"/api/webhooks/": true,
	"/api/users/":    true,
	"/api/roles/":    true,
}

// Action POSTs on an existing timer row. They carry no child in the body or
// query, so like PATCH/DELETE the handler's ensureWritable resolves the row's
// real child_id and checks ownership; the middleware just lets them through.
var timerActionPath = regexp.MustCompile(`^/api/timers/\d+/(pause|resume)/$`)

// POSTs that write to galleries and name their children where the middleware
// does not look: an upload names its child in a form field, and the tagging
// request names a set of them. PhotosHandler.Upload and GalleryHandler.TagPhoto
// check every child they write to; the middleware only asks that the caller
// may write to some child's gallery.
var galleryWritePaths = map[string]bool{
	"/api/photos/":     true,
	"/api/gallery/tag": true,
}

// RBAC middleware checks per-child, per-feature permissions for non-admin users.
func RBAC(db *sqlx.DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Admins bypass all checks
			if isAdmin, ok := r.Context().Value(IsAdminKey).(bool); ok && isAdmin {
				next.ServeHTTP(w, r)
				return
			}

			path := r.URL.Path

			// Check if this path bypasses RBAC entirely
			for bp := range bypassPaths {
				if path == bp || strings.HasPrefix(path, bp) {
					next.ServeHTTP(w, r)
					return
				}
			}

			// Carve-out: /api/tags/<entityType>/<entityId>/ are per-entity tag
			// operations that use entity-level ownership (handler calls
			// EnsureEntityAccessible / EnsureEntityWritable), not global admin
			// rights. Tag *management* (/api/tags/ and /api/tags/{id}/) stays
			// admin-gated by the adminWritePaths block below. Placed before
			// adminWritePaths because /api/tags/ matches both shapes.
			if strings.HasPrefix(path, "/api/tags/") {
				parts := strings.Split(strings.Trim(path, "/"), "/")
				if len(parts) >= 4 && parts[0] == "api" && parts[1] == "tags" {
					next.ServeHTTP(w, r)
					return
				}
			}

			// Check admin-write paths: non-admins can GET but not POST/PATCH/DELETE
			for awp := range adminWritePaths {
				if path == awp || strings.HasPrefix(path, awp) {
					if r.Method != http.MethodGet {
						pagination.WriteError(w, http.StatusForbidden, "admin access required")
						return
					}
					next.ServeHTTP(w, r)
					return
				}
			}

			// Media paths — authenticated is enough
			if strings.HasPrefix(path, "/api/media/") {
				next.ServeHTTP(w, r)
				return
			}
			// The export answers to the feature of each kind of entry it is
			// asked for, which the handler works out (ExportCSV).
			if path == "/api/export/csv" {
				next.ServeHTTP(w, r)
				return
			}
			// Photo upload/delete on entities: child_id is not in the URL path
			// so we can't pre-compute the RBAC decision here. The handlers
			// (media.go UploadEntryPhoto / DeleteEntryPhoto / UploadMilestonePhoto
			// and photos.go Update/Delete) MUST call ensureWritable or
			// ensurePhotoWritable to enforce per-record ownership themselves.
			// Adding a new /photo-suffix handler without that check reopens
			// the IDOR class fixed in 2026-04.
			if strings.HasSuffix(path, "/photo") {
				next.ServeHTTP(w, r)
				return
			}

			// Determine which feature this request is for
			feature := ""
			for prefix, f := range pathFeatureMap {
				if strings.HasPrefix(path, prefix) {
					feature = f
					break
				}
			}
			if feature == "" {
				// Unknown path — deny by default for non-admins
				pagination.WriteError(w, http.StatusForbidden, "access denied")
				return
			}

			userID := GetUserID(r.Context())

			// Determine child ID from query param or request body
			childID := getChildIDFromRequest(r)
			if childID == 0 && r.Method == http.MethodPost && timerActionPath.MatchString(path) {
				next.ServeHTTP(w, r)
				return
			}
			if childID == 0 && r.Method == http.MethodPost && galleryWritePaths[path] {
				perms, err := models.LoadPermissions(db, userID)
				if err != nil {
					pagination.WriteError(w, http.StatusInternalServerError, "access check failed")
					return
				}
				if len(perms.ChildrenWith("photo", true)) == 0 {
					pagination.WriteError(w, http.StatusForbidden, "you don't have write access to any child's photos")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if childID == 0 {
				// Caller has to have access to at least one child. If they
				// do, we decide how strict to be based on method:
				//   GET    — handler scopes via AccessibleChildren, let it pass.
				//   PATCH  — handler's ensureWritable looks up the record's
				//            real child_id and checks ownership, safe to pass.
				//   DELETE — same as PATCH; the URL carries the entity id and
				//            the handler enforces ownership.
				//   POST   — create handlers take child from the body and
				//            have no existing row to look up; require the
				//            request to name a child so we can check it here.
				//            That check is a first gate only: what it reads
				//            (the query string first, the body only when it
				//            is declared as JSON) need not be what the
				//            handler decodes. Create handlers MUST call
				//            ensureCreatable with the child they decoded.
				accessible, _ := models.GetAccessibleChildIDs(db, userID)
				if len(accessible) == 0 {
					pagination.WriteError(w, http.StatusForbidden, "you don't have access to any children")
					return
				}
				switch r.Method {
				case http.MethodGet, http.MethodPatch, http.MethodDelete:
					next.ServeHTTP(w, r)
					return
				default:
					pagination.WriteError(w, http.StatusBadRequest, "child parameter required")
					return
				}
			}

			// Check access for the specific child + feature
			level := models.CheckAccess(db, userID, childID, feature)

			if level == "none" {
				pagination.WriteError(w, http.StatusForbidden, "you don't have access to this child's data")
				return
			}

			// Write operations need "write" level
			if r.Method != http.MethodGet && level != "write" {
				pagination.WriteError(w, http.StatusForbidden, "you have read-only access to this feature")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RequireAdmin guards the endpoints that administer the instance: the caller
// is an admin (RequireAdminUser), and an API token additionally has the admin
// permission (RequireAdminToken). Composes on top of Auth.
func RequireAdmin(next http.Handler) http.Handler {
	return RequireAdminToken(RequireAdminUser(next))
}

// RequireAdminUser lets a request through when its user is an admin. Auth
// reads the user from the database on every request, so this is the account
// as it is now and not as it was when it signed in.
//
// On its own it lets an admin's API tokens of any permission through, which
// is for the few admin endpoints an integration is meant to use.
func RequireAdminUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if GetUserID(r.Context()) == 0 {
			pagination.WriteError(w, http.StatusUnauthorized, "not authenticated")
			return
		}
		if isAdmin, ok := r.Context().Value(IsAdminKey).(bool); !ok || !isAdmin {
			pagination.WriteError(w, http.StatusForbidden, "admin access required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// getChildIDFromRequest extracts the child ID from query params or JSON body.
func getChildIDFromRequest(r *http.Request) int {
	// Try query parameter first
	if c := r.URL.Query().Get("child"); c != "" {
		if id, err := strconv.Atoi(c); err == nil {
			return id
		}
	}

	// For POST/PATCH with JSON body, peek at the "child" field. Only so far
	// into it: a body that goes on past that names no child here, and the
	// handler gets it back whole to judge by its own limit.
	if (r.Method == http.MethodPost || r.Method == http.MethodPatch) &&
		strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		rest := r.Body
		body, err := io.ReadAll(io.LimitReader(rest, maxChildPeek+1))
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(body), rest), rest}
		if err != nil || len(body) > maxChildPeek {
			return 0
		}

		var parsed struct {
			Child int `json:"child"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.Child > 0 {
			return parsed.Child
		}
	}

	return 0
}

// maxChildPeek is how much of a JSON body getChildIDFromRequest reads: the
// size the JSON routes accept at all.
const maxChildPeek = 1 << 20
