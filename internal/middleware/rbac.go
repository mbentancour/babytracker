package middleware

import (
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

// RequireFreshAdmin guards the endpoints that administer the instance: the
// caller is an admin right now (RequireFreshAdminUser), and an API token
// additionally has the admin permission (RequireAdminToken).
func RequireFreshAdmin(db *sqlx.DB) func(http.Handler) http.Handler {
	fresh := RequireFreshAdminUser(db)
	return func(next http.Handler) http.Handler {
		return RequireAdminToken(fresh(next))
	}
}

// RequireFreshAdminUser re-checks the current user's admin status against the
// database on every request. The JWT claim carries is_admin for the access
// token's lifetime (15 min) so a demoted admin would otherwise retain privileges
// until expiry — we can't afford that on destructive endpoints (restore,
// destination CRUD, user management, shutdown). Composes on top of Auth.
//
// On its own it lets an admin's API tokens of any permission through, which
// is for the few admin endpoints an integration is meant to use.
func RequireFreshAdminUser(db *sqlx.DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			uid := GetUserID(r.Context())
			if uid == 0 {
				pagination.WriteError(w, http.StatusUnauthorized, "not authenticated")
				return
			}
			user, err := models.GetUserByID(db, uid)
			if err != nil || user == nil || !user.IsAdmin {
				pagination.WriteError(w, http.StatusForbidden, "admin access required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// getChildIDFromRequest extracts the child ID from query params or JSON body.
func getChildIDFromRequest(r *http.Request) int {
	// Try query parameter first
	if c := r.URL.Query().Get("child"); c != "" {
		if id, err := strconv.Atoi(c); err == nil {
			return id
		}
	}

	// For POST/PATCH with JSON body, peek at the "child" field
	if (r.Method == http.MethodPost || r.Method == http.MethodPatch) &&
		strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return 0
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))

		var parsed struct {
			Child int `json:"child"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.Child > 0 {
			return parsed.Child
		}
	}

	return 0
}
