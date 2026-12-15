package router

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// limitsOwnBody lists the routes whose handlers set the size limit
// themselves, because what they take is an upload rather than a few JSON
// fields.
var limitsOwnBody = map[string]bool{
	"POST /api/auth/setup-restore":               true,
	"POST /api/backups/restore":                  true,
	"POST /api/photos/":                          true,
	"POST /api/children/{id}/photo":              true,
	"POST /api/milestones/{id}/photo":            true,
	"POST /api/{entityType}/{id}/photo":          true,
	"POST /api/import/nara/preview":              true,
	"POST /api/import/nara":                      true,
	"POST /api/import/nighp-babytracker/preview": true,
	"POST /api/import/nighp-babytracker":         true,
}

// Reading a request body with no limit lets one request take all the memory
// there is, and several of these routes answer before anyone has signed in.
// Every route that takes a body has a limit in front of it, bar the uploads
// listed above. A new route without one fails here.
func TestRoutesThatTakeABodyLimitIt(t *testing.T) {
	e := newPhotoEnv(t)
	routes, ok := e.h.(chi.Routes)
	if !ok {
		t.Fatal("the router cannot be walked")
	}

	// limits reports whether a middleware, on its own, stops a long body
	// from being read through.
	limits := func(mw func(http.Handler) http.Handler, method string) bool {
		limited := false
		probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, err := io.Copy(io.Discard, r.Body)
			var tooLarge *http.MaxBytesError
			limited = errors.As(err, &tooLarge)
		})
		req := httptest.NewRequest(method, "/", strings.NewReader(strings.Repeat("x", 2<<20)))
		mw(probe).ServeHTTP(httptest.NewRecorder(), req)
		return limited
	}

	checked := 0
	err := chi.Walk(routes, func(method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		switch method {
		case http.MethodPost, http.MethodPut, http.MethodPatch:
		default:
			return nil
		}
		// The app's own files, whatever the method: nothing there reads a
		// body.
		if route == "/*" {
			return nil
		}
		checked++
		limited := false
		for _, mw := range mws {
			if limits(mw, method) {
				limited = true
				break
			}
		}
		name := method + " " + route
		switch {
		case limitsOwnBody[name] && limited:
			t.Errorf("%s is listed as an upload but sits behind the limit for JSON bodies", name)
		case !limitsOwnBody[name] && !limited:
			t.Errorf("%s reads its body without a size limit", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 50 {
		t.Fatalf("only %d routes with a body were found; the walk is missing most of them", checked)
	}
}

// What that limit means to the routes anyone can call: a body far longer than
// a sign-in is refused instead of being read into memory and worked on.
func TestOversizedBodiesAreRefusedBeforeSignIn(t *testing.T) {
	e := newPhotoEnv(t)
	long := strings.Repeat("a", 100<<10)

	post := func(path, body string) (int, string) {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	// A sign-in for nobody: with the body read, the answer would be about
	// the credentials.
	if code, body := post("/api/auth/login", `{"username":"nobody","password":"`+long+`"}`); code != http.StatusBadRequest {
		t.Errorf("sign-in with a 100 KiB password: got %d, want 400 (body: %s)", code, body)
	}
	if code, body := post("/api/auth/login", `{"username":"nobody","password":"short"}`); code != http.StatusUnauthorized {
		t.Errorf("sign-in of ordinary size: got %d, want 401 (body: %s)", code, body)
	}

	// The network setup of a device that has not been set up yet: with the
	// body read, the answer would be about the missing network name.
	e.cfg.SetSetupMode(true)
	defer e.cfg.SetSetupMode(false)
	code, body := post("/api/setup/wifi/connect", `{"ssid":"","password":"`+long+`"}`)
	if code != http.StatusBadRequest || strings.Contains(body, "ssid") {
		t.Errorf("network setup with a 100 KiB password: got %d %s, want 400 for the body itself", code, body)
	}
	code, body = post("/api/setup/wifi/connect", `{"ssid":"","password":"short"}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "ssid") {
		t.Errorf("network setup of ordinary size: got %d %s, want 400 for the missing ssid", code, body)
	}
}

// X-Forwarded-Proto says the browser's side of a reverse proxy is HTTPS. Sent
// by a client that connected directly, it says nothing: no HSTS for a site
// that may have no HTTPS, and no session cookie the browser would withhold on
// the plain-HTTP requests that follow.
func TestForwardingHeadersFromClientsAreIgnored(t *testing.T) {
	e := newPhotoEnv(t)
	_, _, _ = e.call(http.MethodPost, "/api/users/", `{"username":"parent","password":"Correct-Horse-9-Battery"}`, e.admin, "")

	signIn := func(peer string) *http.Response {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
			strings.NewReader(`{"username":"parent","password":"Correct-Horse-9-Battery"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.RemoteAddr = peer
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("sign-in from %s: got %d (body: %s)", peer, rec.Code, rec.Body.String())
		}
		return rec.Result()
	}
	sessionCookie := func(res *http.Response) *http.Cookie {
		for _, c := range res.Cookies() {
			if c.Name == "refresh_token" {
				return c
			}
		}
		t.Fatal("no session cookie")
		return nil
	}

	direct := signIn("203.0.113.7:4000")
	if got := direct.Header.Get("Strict-Transport-Security"); got != "" {
		t.Errorf("a client's own X-Forwarded-Proto switched HSTS on: %q", got)
	}
	if sessionCookie(direct).Secure {
		t.Error("a client's own X-Forwarded-Proto made the session cookie Secure")
	}

	proxied := signIn("172.18.0.3:4000")
	if got := proxied.Header.Get("Strict-Transport-Security"); got == "" {
		t.Error("no HSTS behind a reverse proxy that terminates TLS")
	}
	if !sessionCookie(proxied).Secure {
		t.Error("the session cookie is not Secure behind a reverse proxy that terminates TLS")
	}
}

// The first-run network setup is there until the device has been set up, and
// then none of it is: not the status either, which looks at the network
// interfaces for anyone who asks.
func TestNetworkSetupIsThereOnlyInSetupMode(t *testing.T) {
	e := newPhotoEnv(t)
	get := func(path string) int {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code
	}

	for _, path := range []string{"/api/setup/status", "/api/setup/wifi/scan"} {
		if code := get(path); code != http.StatusNotFound {
			t.Errorf("GET %s on a device that is set up: got %d, want 404", path, code)
		}
	}

	e.cfg.SetSetupMode(true)
	defer e.cfg.SetSetupMode(false)
	if code := get("/api/setup/status"); code != http.StatusOK {
		t.Errorf("GET /api/setup/status in setup mode: got %d, want 200", code)
	}
}
