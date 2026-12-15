package acme

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSimplyEnsureAResolvesProduct(t *testing.T) {
	var requests []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("unexpected Authorization header %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/my/products/" {
			json.NewEncoder(w).Encode(map[string]any{"products": []map[string]any{
				{"object": "kvolbæk.dk", "domain": map[string]any{"name": "kvolbæk.dk", "name_idn": "xn--kvolbk-tua.dk"}},
				{"object": "example.com", "domain": map[string]any{"name": "example.com", "name_idn": "example.com"}},
				{"object": "www.example.com", "domain": map[string]any{"name": "www.example.com", "name_idn": "www.example.com"}},
			}})
			return
		}
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, strings.TrimSpace(r.Method+" "+r.RequestURI+" "+string(body)))
		if r.Method == http.MethodGet && r.URL.Path == "/my/products/www.example.com/dns/records/" {
			json.NewEncoder(w).Encode(map[string]any{"records": []map[string]any{
				{"record_id": 5, "name": "baby", "type": "A", "data": "192.0.2.1"},
			}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"records": []any{}})
	}))
	defer server.Close()

	originalURL := simplyBaseURL
	simplyBaseURL = server.URL
	defer func() { simplyBaseURL = originalURL }()

	creds := map[string]string{"SIMPLY_API_KEY": "secret"}
	if err := simplyEnsureA("Baby.XN--KVOLBK-TUA.DK", "192.0.2.10", creds); err != nil {
		t.Fatalf("IDN domain: %v", err)
	}
	if err := simplyEnsureA("baby.www.example.com.", "192.0.2.11", creds); err != nil {
		t.Fatalf("subdomain product: %v", err)
	}

	expected := []string{
		"GET /my/products/kvolb%C3%A6k.dk/dns/records/",
		`POST /my/products/kvolb%C3%A6k.dk/dns/records/ {"data":"192.0.2.10","name":"baby","ttl":3600,"type":"A"}`,
		"GET /my/products/www.example.com/dns/records/",
		`PUT /my/products/www.example.com/dns/records/5/ {"data":"192.0.2.11","name":"baby","ttl":3600,"type":"A"}`,
	}
	if strings.Join(requests, "\n") != strings.Join(expected, "\n") {
		t.Errorf("requests:\n%s\nwant:\n%s", strings.Join(requests, "\n"), strings.Join(expected, "\n"))
	}

	if err := simplyEnsureA("baby.unknown.dk", "192.0.2.12", creds); err == nil {
		t.Error("expected error for a domain without a product")
	}
	if err := simplyEnsureA("www.example.com", "192.0.2.13", creds); err == nil {
		t.Error("expected error for a domain that is a product itself")
	}
}

// duckdnsAt points the DuckDNS update at a test server for the rest of the
// test.
func duckdnsAt(t *testing.T, url string) {
	t.Helper()
	original := duckdnsBaseURL
	duckdnsBaseURL = url
	t.Cleanup(func() { duckdnsBaseURL = original })
}

// What goes into the update request arrives as it was given: a character
// that means something in a query string does not end one value and start
// another.
func TestDuckDNSUpdateSendsItsValuesWhole(t *testing.T) {
	var got url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		io.WriteString(w, "OK")
	}))
	defer server.Close()
	duckdnsAt(t, server.URL)

	creds := map[string]string{"DUCKDNS_TOKEN": "to&ken=1 #x+y%20"}
	if err := duckdnsEnsureA("home&ip=198.51.100.9.duckdns.org", "203.0.113.7", creds); err != nil {
		t.Fatal(err)
	}
	want := url.Values{
		"domains": {"home&ip=198.51.100.9"},
		"token":   {"to&ken=1 #x+y%20"},
		"ip":      {"203.0.113.7"},
	}
	if got.Encode() != want.Encode() {
		t.Errorf("the server was sent %v, want %v", got, want)
	}
}

// The token is part of the request URL, and an HTTP client's error quotes the
// URL. The error ends up in the log and on the settings screen, so the URL is
// taken out of it.
func TestDuckDNSErrorsDoNotCarryTheToken(t *testing.T) {
	const token = "5a7c1d9e-token-that-must-stay-out"
	creds := map[string]string{"DUCKDNS_TOKEN": token}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "KO")
	}))
	duckdnsAt(t, server.URL)

	err := duckdnsEnsureA("home.duckdns.org", "203.0.113.7", creds)
	if err == nil || strings.Contains(err.Error(), token) {
		t.Errorf("refused update: got %v, want an error without the token", err)
	}

	// Nothing listens any more: the client's own error.
	server.Close()
	err = duckdnsEnsureA("home.duckdns.org", "203.0.113.7", creds)
	if err == nil {
		t.Fatal("no error from a server that is gone")
	}
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "token=") {
		t.Errorf("the error carries the request URL: %v", err)
	}
	if !strings.Contains(err.Error(), "duckdns update") || !strings.Contains(err.Error(), "connect") {
		t.Errorf("the error no longer says what failed: %v", err)
	}

	plain := errors.New("something else")
	if withoutURL(plain) != plain {
		t.Error("an error that is not an HTTP client's was changed")
	}
}
