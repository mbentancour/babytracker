package router

import (
	"io/fs"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jmoiron/sqlx"
	btacme "github.com/mbentancour/babytracker/internal/acme"
	"github.com/mbentancour/babytracker/internal/config"
	"github.com/mbentancour/babytracker/internal/handlers"
	"github.com/mbentancour/babytracker/internal/middleware"
	"github.com/mbentancour/babytracker/internal/pagination"
)

func New(db *sqlx.DB, cfg *config.Config) *chi.Mux {
	r := chi.NewRouter()

	// Global middleware
	r.Use(trustedProxies(cfg))
	r.Use(middleware.Ingress) // Strip HA ingress path prefix before routing
	r.Use(middleware.SecurityHeaders)
	r.Use(middleware.Logging)

	// Live updates: any successful write wakes the open screens.
	liveH := handlers.NewLiveHandler(db, cfg)
	cfg.LiveSubs = liveH // main.go will call CloseAll() at shutdown
	r.Use(liveH.Middleware)

	// Handlers
	authH := handlers.NewAuthHandler(db, cfg)
	oidcH := handlers.NewOIDCHandler(db, cfg, authH)
	childrenH := handlers.NewChildrenHandler(db)
	feedingsH := handlers.NewFeedingsHandler(db)
	sleepH := handlers.NewSleepHandler(db)
	changesH := handlers.NewChangesHandler(db)
	tummyTimesH := handlers.NewTummyTimesHandler(db)
	timersH := handlers.NewTimersHandler(db)
	temperatureH := handlers.NewTemperatureHandler(db)
	weightH := handlers.NewWeightHandler(db)
	heightH := handlers.NewHeightHandler(db)
	pumpingH := handlers.NewPumpingHandler(db)
	milkWasteH := handlers.NewMilkWasteHandler(db)
	milkStockH := handlers.NewMilkStockHandler(db)
	notesH := handlers.NewNotesHandler(db)
	configH := handlers.NewConfigHandler(cfg)
	displayH := handlers.NewDisplayHandler(db)
	cfg.DisplaySubs = displayH // main.go will call CloseAll() at shutdown
	mediaH := handlers.NewMediaHandler(cfg, db, displayH)
	deleteH := handlers.NewGenericDeleteHandler(db, cfg)

	// New feature handlers
	headCircH := handlers.NewHeadCircumferenceHandler(db)
	tagsH := handlers.NewTagsHandler(db)
	medicationsH := handlers.NewMedicationsHandler(db)
	milestonesH := handlers.NewMilestonesHandler(db)
	apiTokensH := handlers.NewAPITokensHandler(db)
	webhooksH := handlers.NewWebhooksHandler(db, cfg.WebhookReach())
	bmiH := handlers.NewBMIHandler(db)
	exportH := handlers.NewExportHandler(db)
	galleryH := handlers.NewGalleryHandler(db, cfg)
	photosH := handlers.NewPhotosHandler(db, cfg, displayH)
	usersH := handlers.NewUsersHandler(db, authH)
	backupH := handlers.NewBackupHandler(cfg, db)
	bbImportH := handlers.NewBBImportHandler(db)
	naraImportH := handlers.NewNaraImportHandler(db, cfg)
	nighpImportH := handlers.NewNighpImportHandler(db, cfg)
	domainH := handlers.NewDomainHandler(db)
	systemH := handlers.NewSystemHandler()

	// TLS handler — pass the ACME manager from config (set by main.go at startup)
	var acmeMgr *btacme.Manager
	if cfg.ACMEManager != nil {
		acmeMgr, _ = cfg.ACMEManager.(*btacme.Manager)
	}
	tlsH := handlers.NewTLSHandler(db, cfg.CertsDir, acmeMgr)

	// Auth routes. Split into three tiers so a user who's been kicked off
	// and tries to log in doesn't hit a rate limit burned by their browser's
	// background /status and /refresh calls.
	//
	//   Login/register — the brute-force surface.
	//   Refresh        — gated by a valid refresh token already.
	//   Logout/status  — unthrottled: logout invalidates the attacker's own
	//                    session, status is a read-only "am I logged in".
	//
	// These IP-keyed ceilings are whole-deployment flood guards, not per-client
	// limits: under HA ingress every request carries the Supervisor's address,
	// so this key cannot tell one family member from another. They're sized to
	// let a household through. The limits that actually protect an account live
	// in the handlers, keyed by username and by session — see auth.go.
	//
	// What these routes read before anyone has signed in is a few short JSON
	// fields, and that is all the room a body gets.
	smallBody := middleware.MaxBodySize(64 << 10)
	r.Group(func(r chi.Router) {
		r.Use(middleware.RateLimit(60, time.Minute))
		r.Use(smallBody)
		r.Post("/api/auth/register", authH.Register)
		r.Post("/api/auth/login", authH.Login)

		// OIDC sign-in: browser navigations, not fetches — see oidc.go.
		r.Get("/api/auth/oidc/login", oidcH.Login)
		r.Get("/api/auth/oidc/callback", oidcH.Callback)
	})
	r.Group(func(r chi.Router) {
		r.Use(middleware.RateLimit(180, time.Minute))
		r.Use(smallBody)
		r.Post("/api/auth/refresh", authH.Refresh)
	})
	r.With(smallBody).Post("/api/auth/logout", authH.Logout)
	r.Get("/api/auth/status", authH.Status)

	// Setup-mode restore: pre-auth, only works when no user exists yet.
	// Handler verifies user count internally; here we just give it a rate
	// limiter to deter blind-upload abuse during the brief setup window.
	r.Group(func(r chi.Router) {
		r.Use(middleware.RateLimit(3, time.Minute))
		r.Post("/api/auth/setup-restore", backupH.SetupRestore)
	})

	// Config endpoint (public - needed before login for demo mode detection)
	r.Get("/api/config", configH.Get)

	// Setup endpoints (public during setup mode, blocked otherwise)
	setupH := handlers.NewSetupHandler(cfg, db)
	r.Group(func(r chi.Router) {
		r.Use(setupH.RequireSetupMode)
		r.Use(smallBody)
		r.Get("/api/setup/status", setupH.Status)
		r.Get("/api/setup/wifi/scan", setupH.WifiScan)
		r.Post("/api/setup/wifi/connect", setupH.WifiConnect)
		r.Post("/api/setup/ethernet", setupH.EthernetSetup)
		r.Post("/api/setup/complete", setupH.Complete)
	})

	// Media serving (authenticated via JWT header OR refresh_token cookie)
	r.Get("/api/media/*", mediaH.ServePhoto)

	// SSE for display state changes (uses cookie auth, EventSource can't send headers)
	r.Get("/api/display/events", displayH.Events)

	// SSE telling open screens to refetch after a change (the same cookie, or
	// the access token for a browser that has no cookie)
	r.Get("/api/events", liveH.Events)

	// Protected API routes (with 1MB body limit for JSON endpoints, set
	// first: the access check reads the body too)
	r.Group(func(r chi.Router) {
		r.Use(middleware.MaxBodySize(1 << 20))
		r.Use(middleware.Auth(cfg.JWTSecret, db))
		r.Use(middleware.RBAC(db))

		// Children
		r.Get("/api/children/", childrenH.List)
		r.Post("/api/children/", childrenH.Create)
		r.Patch("/api/children/{id}/", childrenH.Update)
		r.Put("/api/children/{id}/photo", mediaH.SetChildPhotoFromFilename)
		r.Delete("/api/children/{id}/", deleteH.DeleteChild())

		// Feedings
		r.Get("/api/feedings/", feedingsH.List)
		r.Post("/api/feedings/", feedingsH.Create)
		r.Patch("/api/feedings/{id}/", feedingsH.Update)
		r.Delete("/api/feedings/{id}/", deleteH.DeleteFeeding())

		// Sleep
		r.Get("/api/sleep/", sleepH.List)
		r.Post("/api/sleep/", sleepH.Create)
		r.Patch("/api/sleep/{id}/", sleepH.Update)
		r.Delete("/api/sleep/{id}/", deleteH.DeleteSleep())

		// Changes (diapers)
		r.Get("/api/changes/", changesH.List)
		r.Post("/api/changes/", changesH.Create)
		r.Patch("/api/changes/{id}/", changesH.Update)
		r.Delete("/api/changes/{id}/", deleteH.DeleteChange())

		// Tummy times
		r.Get("/api/tummy-times/", tummyTimesH.List)
		r.Post("/api/tummy-times/", tummyTimesH.Create)
		r.Patch("/api/tummy-times/{id}/", tummyTimesH.Update)
		r.Delete("/api/tummy-times/{id}/", deleteH.DeleteTummyTime())

		// Timers
		r.Get("/api/timers/", timersH.List)
		r.Post("/api/timers/", timersH.Create)
		r.Patch("/api/timers/{id}/", timersH.Update)
		r.Post("/api/timers/{id}/pause/", timersH.Pause)
		r.Post("/api/timers/{id}/resume/", timersH.Resume)
		r.Delete("/api/timers/{id}/", timersH.Delete)

		// Temperature
		r.Get("/api/temperature/", temperatureH.List)
		r.Post("/api/temperature/", temperatureH.Create)
		r.Patch("/api/temperature/{id}/", temperatureH.Update)
		r.Delete("/api/temperature/{id}/", deleteH.DeleteTemperature())

		// Weight
		r.Get("/api/weight/", weightH.List)
		r.Post("/api/weight/", weightH.Create)
		r.Patch("/api/weight/{id}/", weightH.Update)
		r.Delete("/api/weight/{id}/", deleteH.DeleteWeight())

		// Height
		r.Get("/api/height/", heightH.List)
		r.Post("/api/height/", heightH.Create)
		r.Patch("/api/height/{id}/", heightH.Update)
		r.Delete("/api/height/{id}/", deleteH.DeleteHeight())

		// Pumping
		r.Get("/api/pumping/", pumpingH.List)
		r.Post("/api/pumping/", pumpingH.Create)
		r.Patch("/api/pumping/{id}/", pumpingH.Update)
		r.Delete("/api/pumping/{id}/", deleteH.DeletePumping())

		// Uneaten milk, and the stash balance derived from it. Both gated by
		// the pumping feature — see pathFeatureMap in middleware/rbac.go.
		r.Get("/api/milk-waste/", milkWasteH.List)
		r.Post("/api/milk-waste/", milkWasteH.Create)
		r.Patch("/api/milk-waste/{id}/", milkWasteH.Update)
		r.Delete("/api/milk-waste/{id}/", deleteH.DeleteMilkWaste())
		r.Get("/api/milk-stock", milkStockH.Get)

		// Notes
		r.Get("/api/notes/", notesH.List)
		r.Post("/api/notes/", notesH.Create)
		r.Patch("/api/notes/{id}/", notesH.Update)
		r.Delete("/api/notes/{id}/", deleteH.DeleteNote())

		// Head circumference
		r.Get("/api/head-circumference/", headCircH.List)
		r.Post("/api/head-circumference/", headCircH.Create)
		r.Patch("/api/head-circumference/{id}/", headCircH.Update)
		r.Delete("/api/head-circumference/{id}/", deleteH.DeleteHeadCircumference())

		// Tags
		r.Get("/api/tags/", tagsH.List)
		r.Post("/api/tags/", tagsH.Create)
		r.Patch("/api/tags/{id}/", tagsH.Update)
		r.Delete("/api/tags/{id}/", tagsH.Delete)
		// `bulk` route is registered BEFORE the {entityType} pattern so chi
		// doesn't route "bulk" as an entity type.
		r.Get("/api/tags/bulk", tagsH.GetEntityTagsBulk)
		r.Get("/api/tags/{entityType}/{entityId}/", tagsH.GetEntityTags)
		r.Put("/api/tags/{entityType}/{entityId}/", tagsH.SetEntityTags)

		// Medications
		r.Get("/api/medications/", medicationsH.List)
		r.Post("/api/medications/", medicationsH.Create)
		r.Patch("/api/medications/{id}/", medicationsH.Update)
		r.Delete("/api/medications/{id}/", deleteH.DeleteMedication())

		// Milestones
		r.Get("/api/milestones/", milestonesH.List)
		r.Post("/api/milestones/", milestonesH.Create)
		r.Patch("/api/milestones/{id}/", milestonesH.Update)
		r.Delete("/api/milestones/{id}/", deleteH.DeleteMilestone())

		// BMI
		r.Get("/api/bmi/", bmiH.List)
		r.Post("/api/bmi/", bmiH.Create)
		r.Patch("/api/bmi/{id}/", bmiH.Update)
		r.Delete("/api/bmi/{id}/", deleteH.DeleteBMI())

		// API tokens (for external integrations) are managed from a
		// signed-in session, or with a token that was given the admin
		// permission: a token for logging entries is not one for handing out
		// further access.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdminToken)
			r.Get("/api/tokens/", apiTokensH.List)
			r.Post("/api/tokens/", apiTokensH.Create)
			r.Delete("/api/tokens/{id}/", apiTokensH.Delete)
		})

		// Webhooks. An integration registers its own with its API token;
		// the handlers keep such a token to the webhooks it registered.
		r.Get("/api/webhooks/", webhooksH.List)
		r.Post("/api/webhooks/", webhooksH.Create)
		r.Patch("/api/webhooks/{id}/", webhooksH.Update)
		r.Delete("/api/webhooks/{id}/", webhooksH.Delete)

		// Data export
		r.Get("/api/export/csv", exportH.ExportCSV)

		// Standalone photos (GET, PATCH, DELETE are small payloads)
		r.Get("/api/photos/", photosH.List)
		r.Patch("/api/photos/{id}/", photosH.Update)
		r.Delete("/api/photos/{id}/", photosH.Delete)

		// Photo gallery (aggregates all photos)
		r.Get("/api/gallery/", galleryH.List)
		r.Post("/api/gallery/tag", galleryH.TagPhoto)

		// Display control (for Home Assistant / external automation)
		r.Get("/api/display", displayH.GetState)
		r.Put("/api/display", displayH.SetState)

		// The state of the backups, and starting one, are for admins and
		// for their API tokens of any permission: integrations report the
		// first and offer the second.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdminUser)
			r.Get("/api/backups/", backupH.List)
			r.Post("/api/backups/", backupH.Create)
			r.Get("/api/backups/destinations", backupH.ListDestinations)
		})

		// Admin-only routes. Handlers still call requireAdmin for
		// belt-and-braces.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdmin)

			// Backups
			r.Get("/api/backups/download", backupH.Download)
			r.Delete("/api/backups/", backupH.Delete)

			// Backup destinations
			r.Post("/api/backups/destinations", backupH.CreateDestination)
			r.Patch("/api/backups/destinations/{id}", backupH.UpdateDestination)
			r.Delete("/api/backups/destinations/{id}", backupH.DeleteDestination)
			r.Post("/api/backups/destinations/{id}/test", backupH.TestDestination)
			r.Post("/api/backups/destinations/inspect-cert", backupH.InspectCert)

			// Baby Buddy import
			r.Post("/api/import/babybuddy", bbImportH.Import)

			// User management (me/password routes are NOT admin-only — handled below)
			r.Get("/api/users/", usersH.List)
			r.Post("/api/users/", usersH.Create)
			r.Delete("/api/users/{id}/", usersH.Delete)
			r.Post("/api/users/{id}/access", usersH.GrantAccess)
			r.Delete("/api/users/{userId}/access/{childId}", usersH.RevokeAccess)
			r.Put("/api/users/{id}/password", usersH.ResetPassword)
			r.Put("/api/users/{id}/ui", usersH.SetUserUI)
			// The UI for every account without a choice of its own.
			r.Put("/api/settings/ui", usersH.SetDefaultUI)

			// Roles
			r.Get("/api/roles/", usersH.ListRoles)
			r.Post("/api/roles/", usersH.CreateRole)
			r.Put("/api/roles/{id}/permissions", usersH.UpdateRolePermissions)
			r.Delete("/api/roles/{id}/", usersH.DeleteRole)

			// Domain/TLS settings
			r.Get("/api/settings/domain", domainH.Get)
			r.Put("/api/settings/domain", domainH.Set)
			r.Get("/api/settings/tls", tlsH.Get)
			r.Put("/api/settings/tls", tlsH.Set)
			r.Post("/api/settings/tls/test", tlsH.Test)
		})

		// Non-admin user-management self-service endpoints
		r.Get("/api/users/me", usersH.GetCurrentUserAccess)
		r.Post("/api/auth/oidc/link", oidcH.Link)
		r.Put("/api/users/me/password", usersH.ChangeOwnPassword)
		r.Put("/api/users/me/ui", usersH.SetOwnUI)

		r.Delete("/api/{entityType}/{id}/photo", mediaH.DeleteEntryPhoto)

		// System controls (admin only — checked here and in the handlers)
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdmin)
			r.Post("/api/system/restart", systemH.Restart)
			r.Post("/api/system/shutdown", systemH.Shutdown)
			r.Get("/api/system/storage", systemH.Storage)
			r.Get("/api/system/version", systemH.VersionInfo)
			r.Get("/api/system/update/check", systemH.UpdateCheck)
			r.Post("/api/system/update/apply", systemH.UpdateApply)
		})
	})

	// Upload routes (auth required, NO body size limit — handlers set their own)
	r.Group(func(r chi.Router) {
		r.Use(middleware.Auth(cfg.JWTSecret, db))
		r.Use(middleware.RBAC(db))
		r.Post("/api/photos/", photosH.Upload)
		r.Post("/api/children/{id}/photo", mediaH.UploadChildPhoto)
		r.Post("/api/milestones/{id}/photo", mediaH.UploadMilestonePhoto)
		r.Post("/api/{entityType}/{id}/photo", mediaH.UploadEntryPhoto)

		// Restore is the single most destructive endpoint — drop+recreate
		// schema.
		r.Group(func(r chi.Router) {
			r.Use(middleware.RequireAdmin)
			r.Post("/api/backups/restore", backupH.Restore)

			// Nara Baby import: an export upload, so it lives here rather
			// than behind the 1 MB JSON body limit.
			r.Post("/api/import/nara/preview", naraImportH.Preview)
			r.Post("/api/import/nara", naraImportH.Import)

			// Nighp Baby Tracker import: a zip or CSV upload, as above.
			r.Post("/api/import/nighp-babytracker/preview", nighpImportH.Preview)
			r.Post("/api/import/nighp-babytracker", nighpImportH.Import)
		})
	})

	// Whatever no route above claims: the web app and its files, and inside
	// the API a JSON answer.
	serveRest(r, newSPAHandler())

	return r
}

// isAPIPath reports whether a path belongs to the API and not to the web app.
func isAPIPath(path string) bool {
	return path == "/api" || strings.HasPrefix(path, "/api/")
}

// serveRest sets what the router answers where no route does. Outside the API
// that is the web app: one of its files, or its page for a route of its own.
// Inside the API it is JSON like every other answer there: 404 for a path the
// API does not have, 405 for one it has for other methods. The app's page and
// a 200 would tell a client that its request worked.
func serveRest(r *chi.Mux, app http.Handler) {
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if isAPIPath(req.URL.Path) {
			pagination.WriteError(w, http.StatusNotFound, "not found")
			return
		}
		app.ServeHTTP(w, req)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		// The router matches on the escaped path when a request has one.
		path := req.URL.RawPath
		if path == "" {
			path = req.URL.Path
		}
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			if r.Match(chi.NewRouteContext(), method, path) {
				w.Header().Add("Allow", method)
			}
		}
		pagination.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
	})
}

// trustedProxies is the first middleware of every router: it decides whose
// forwarding headers the rest gets to see.
func trustedProxies(cfg *config.Config) func(http.Handler) http.Handler {
	proxies, err := middleware.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		slog.Error("TRUSTED_PROXIES: leaving out what could not be read", "error", err)
	}
	return proxies.Middleware
}

// spaHandler serves the embedded React SPA.
type spaHandler struct {
	staticFS   http.FileSystem
	fileServer http.Handler
}

func newSPAHandler() *spaHandler {
	staticFS := getStaticFS()
	// Fail loudly if the frontend didn't get embedded correctly. Without this,
	// a broken build (e.g. the frontend copied to static/dist/ instead of
	// static/) silently serves a directory listing on a blank page instead of
	// the app — invisible until a user hits it. One clear log line at startup
	// turns that into an obvious diagnosis.
	if f, err := staticFS.Open("index.html"); err != nil {
		slog.Error("embedded frontend is missing index.html at its root — " +
			"the app will not render (check the frontend build/copy step); " +
			"serving API only")
	} else {
		f.Close()
	}
	return &spaHandler{
		staticFS:   staticFS,
		fileServer: http.FileServer(staticFS),
	}
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path

	// Try to serve the file directly
	if f, err := h.staticFS.Open(path); err == nil {
		stat, _ := f.Stat()
		f.Close()
		if stat != nil && !stat.IsDir() {
			r.URL.Path = path
			h.fileServer.ServeHTTP(w, r)
			return
		}
	}

	// A missing hashed asset (e.g. /assets/index-ABC123.js requested by a
	// stale index.html after a redeploy) must 404, not fall through to the
	// SPA index. Serving text/html for a .js/.css request only surfaces as a
	// confusing MIME error in the browser and hides the real cause — the
	// chunk is gone. The SPA fallback is only correct for navigation routes.
	if isStaticAssetPath(path) {
		http.NotFound(w, r)
		return
	}

	// SPA fallback: serve index.html for all other (navigation) routes
	r.URL.Path = "/"
	h.fileServer.ServeHTTP(w, r)
}

// isStaticAssetPath reports whether a path is a request for a built asset
// (rather than a client-side route). Vite emits everything under /assets/
// with a content hash; we also treat common asset extensions as assets so a
// missing file returns 404 instead of an HTML body.
func isStaticAssetPath(path string) bool {
	if strings.HasPrefix(path, "/assets/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".css", ".map", ".json", ".png", ".jpg", ".jpeg", ".gif",
		".svg", ".webp", ".ico", ".woff", ".woff2", ".ttf", ".eot", ".wasm":
		return true
	}
	return false
}

func getStaticFS() http.FileSystem {
	if staticFiles != nil {
		subFS, err := fs.Sub(staticFiles, "static")
		if err == nil {
			return http.FS(subFS)
		}
	}
	return http.Dir("frontend/dist")
}
