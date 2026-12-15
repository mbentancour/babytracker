package handlers

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mbentancour/babytracker/internal/models"
	"github.com/mbentancour/babytracker/internal/outbound"
)

// A webhook is for a receiver on the internet or the home network. A URL that
// names this machine or a link-local address is refused when it is saved, as
// is anything that is not an http(s) URL.
func TestWebhookURLHasToBeSomewhereDeliveriesGo(t *testing.T) {
	db := setupDB(t)
	admin := mkUser(t, db, "admin", true)
	h := NewWebhooksHandler(db, outbound.Policy{Private: true})

	create := func(h *WebhooksHandler, target string) (int, int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"name": "hook", "url": target, "secret": testWebhookSecret})
		rec := asAdmin(h.Create, http.MethodPost, "/api/webhooks/", string(body), admin, nil)
		var created struct {
			ID int `json:"id"`
		}
		json.Unmarshal(rec.Body.Bytes(), &created)
		return rec.Code, created.ID
	}

	var id int
	for _, target := range []string{
		"https://hooks.example.com/babytracker",
		"http://192.168.1.10:8123/api/webhook/abc",
		"http://homeassistant.local:8123/api/webhook/abc",
		"http://[fd12:3456::10]:8123/api/webhook/abc",
	} {
		code, created := create(h, target)
		if code != http.StatusCreated {
			t.Errorf("create with %s: got %d, want 201", target, code)
		}
		id = created
	}
	for _, target := range []string{
		"http://127.0.0.1:8123/api/webhook/abc",
		"http://localhost:8123/api/webhook/abc",
		"http://[::1]:8123/api/webhook/abc",
		"http://[::ffff:127.0.0.1]:8123/",
		"http://0.0.0.0:8080/",
		"http://169.254.169.254/latest/meta-data/",
		"ftp://hooks.example.com/babytracker",
		"file:///etc/passwd",
		"hooks.example.com/babytracker",
		"http:///babytracker",
	} {
		if code, _ := create(h, target); code != http.StatusBadRequest {
			t.Errorf("create with %s: got %d, want 400", target, code)
		}
	}

	// The same when an existing webhook is pointed somewhere else.
	stored := func() string {
		return storedText(t, db, `SELECT url FROM webhooks WHERE id = $1`, id)
	}
	before := stored()
	for _, body := range []string{`{"url":"http://127.0.0.1:9000/"}`, `{"url":"gopher://hooks.example.com/"}`, `{"url":42}`, `{"url":null}`} {
		rec := asAdmin(h.Update, http.MethodPatch, "/api/webhooks/1/", body, admin, map[string]string{"id": fmt.Sprint(id)})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("update with %s: got %d, want 400", body, rec.Code)
		}
	}
	if got := stored(); got != before {
		t.Fatalf("a refused update changed the URL to %q", got)
	}
	rec := asAdmin(h.Update, http.MethodPatch, "/api/webhooks/1/", `{"url":"https://hooks.example.com/moved"}`, admin,
		map[string]string{"id": fmt.Sprint(id)})
	if rec.Code != http.StatusOK || stored() != "https://hooks.example.com/moved" {
		t.Errorf("update to another receiver: got %d, URL %q", rec.Code, stored())
	}

	// An address the operator listed is somewhere deliveries go.
	listed := NewWebhooksHandler(db, outbound.Policy{Private: true, Also: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}})
	if code, _ := create(listed, "http://127.0.0.1:8123/api/webhook/abc"); code != http.StatusCreated {
		t.Errorf("create with a listed address: got %d, want 201", code)
	}
	if n, err := models.ListWebhooks(db, admin, nil); err != nil || len(n) != 5 {
		t.Errorf("%d webhooks stored (err=%v), want the 5 that were accepted", len(n), err)
	}
}

// The Baby Buddy import reads from a server on the internet. Its client does
// not connect anywhere else, whatever the URL check let through before the
// name resolved to something different, and it reads no more of a page than
// a page can be.
func TestBabyBuddyClientConnectsOnlyToPublicAddresses(t *testing.T) {
	var requests atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `{"count":1,"next":null,"results":[{"id":1}]}`)
	}))
	defer local.Close()

	if got := bbFetchAll(bbClient(), local.URL, "token", "/api/children/"); len(got) != 0 {
		t.Errorf("fetched %d entries from a server on this machine", len(got))
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("%d requests were made to a server on this machine", n)
	}
}

func TestBabyBuddyPagesAreBounded(t *testing.T) {
	onThisMachine := outbound.Policy{Also: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}.Client(0)

	ordinary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"count":1,"next":null,"results":[{"id":1,"notes":"slept well"}]}`)
	}))
	defer ordinary.Close()
	if got := bbFetchAll(onThisMachine, ordinary.URL, "token", "/api/notes/"); len(got) != 1 {
		t.Fatalf("fetched %d entries from an ordinary page, want 1", len(got))
	}

	// A page that goes on and on: several times what is read of one.
	var sent atomic.Int64
	endless := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"count":1,"next":null,"results":[{"id":1,"notes":"`)
		chunk := []byte(strings.Repeat("a", 1<<20))
		for sent.Load() < 4*maxBBPage {
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				return
			}
		}
		fmt.Fprint(w, `"}]}`)
	}))
	defer endless.Close()
	if got := bbFetchAll(onThisMachine, endless.URL, "token", "/api/notes/"); len(got) != 0 {
		t.Errorf("fetched %d entries from a page larger than a page can be", len(got))
	}
	endless.Close() // waits for the handler, so sent is final
	if n := sent.Load(); n > 2*maxBBPage {
		t.Errorf("%d MiB of the page were taken in, want no more than about %d", n>>20, maxBBPage>>20)
	}
}

// Asking a server for its certificate says whether one came back, and not
// how the attempt failed: that would tell an open port from a closed one on
// any host the server can reach.
func TestCertificateInspectionDoesNotDescribeFailures(t *testing.T) {
	db := setupDB(t)
	h, _ := backupHandler(t, db)
	inspect := func(target string) (int, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"url": target})
		rec := asAdmin(h.InspectCert, http.MethodPost, "/api/backups/destinations/inspect-cert", string(body), 1, nil)
		return rec.Code, rec.Body.String()
	}

	// A port nothing listens on, and one where something other than TLS does.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closed.Addr().String()
	closed.Close()
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()

	closedCode, closedBody := inspect("https://" + closedAddr + "/")
	plainCode, plainBody := inspect("https://" + plain.Listener.Addr().String() + "/")
	if closedCode != http.StatusBadGateway || plainCode != http.StatusBadGateway {
		t.Errorf("status %d for a closed port and %d for a port without TLS, want 502 for both", closedCode, plainCode)
	}
	if closedBody != plainBody {
		t.Errorf("the reply tells the two apart:\n closed port: %s\n no TLS:     %s", closedBody, plainBody)
	}
	for _, detail := range []string{"refused", "EOF", "tls", "dial", "handshake", closedAddr} {
		if strings.Contains(strings.ToLower(closedBody+plainBody), strings.ToLower(detail)) {
			t.Errorf("the reply carries %q: %s / %s", detail, closedBody, plainBody)
		}
	}

	for _, target := range []string{"http://nas.example/", "nas.example", "https:///dav", ""} {
		if code, _ := inspect(target); code != http.StatusBadRequest {
			t.Errorf("inspect %q: got %d, want 400", target, code)
		}
	}

	// A server with a certificate still shows it.
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer secure.Close()
	code, body := inspect(secure.URL)
	if code != http.StatusOK || !strings.Contains(body, "sha256_fingerprint") {
		t.Errorf("inspect a TLS server: got %d (body: %s)", code, body)
	}
}
