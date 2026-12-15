package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func mustProxies(t *testing.T, raw string) *TrustedProxies {
	t.Helper()
	proxies, err := ParseTrustedProxies(raw)
	if err != nil {
		t.Fatalf("ParseTrustedProxies(%q): %v", raw, err)
	}
	return proxies
}

// through sends a request from peer through the middleware and returns it as
// the next handler saw it.
func through(proxies *TrustedProxies, peer string, headers map[string]string) *http.Request {
	var seen *http.Request
	h := proxies.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r }))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = peer
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
	return seen
}

// A client that connects straight to this server can write any header it
// likes. What a reverse proxy would say about the request only counts from
// where a reverse proxy can be.
func TestForwardingHeadersOnlyCountFromTrustedProxies(t *testing.T) {
	forged := map[string]string{
		"X-Forwarded-Proto": "https",
		"X-Forwarded-Host":  "elsewhere.example",
		"X-Forwarded-For":   "10.1.2.3",
		"X-Real-IP":         "10.1.2.3",
		"Forwarded":         "for=10.1.2.3;proto=https",
	}
	cases := []struct {
		name, proxies, peer string
		kept                bool
	}{
		{"default: a client from the internet", "", "203.0.113.7:4000", false},
		{"default: a client from the internet over IPv6", "", "[2001:db8::7]:4000", false},
		{"default: a proxy on the same host", "", "127.0.0.1:4000", true},
		{"default: a proxy in the Docker network", "", "172.18.0.3:4000", true},
		{"default: a proxy on the LAN", "", "192.168.1.2:4000", true},
		{"default: an IPv4 peer on a dual-stack socket", "", "[::ffff:192.168.1.2]:4000", true},
		{"default: a public peer on a dual-stack socket", "", "[::ffff:203.0.113.7]:4000", false},
		{"none: nobody speaks for anyone", "none", "127.0.0.1:4000", false},
		{"listed: the proxy", "10.0.0.2", "10.0.0.2:4000", true},
		{"listed: its neighbour", "10.0.0.2", "10.0.0.3:4000", false},
		{"listed: inside the range", "10.0.0.0/24, 2001:db8:1::/48", "10.0.0.200:4000", true},
		{"listed: inside the IPv6 range", "10.0.0.0/24, 2001:db8:1::/48", "[2001:db8:1::5]:4000", true},
		{"listed: loopback is not implied", "10.0.0.2", "127.0.0.1:4000", false},
		{"an address that cannot be read", "", "somewhere", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			seen := through(mustProxies(t, c.proxies), c.peer, forged)
			for name, sent := range forged {
				got := seen.Header.Get(name)
				if c.kept && got != sent {
					t.Errorf("%s = %q, want it passed on as %q", name, got, sent)
				}
				if !c.kept && got != "" {
					t.Errorf("%s = %q reached the application from a peer that is no proxy", name, got)
				}
			}
		})
	}
}

// Who the client is decides whose attempts a limit counts. By default that is
// the peer: with every private address taken for a proxy, X-Forwarded-For
// cannot tell the proxies from the clients behind them. Once the proxies are
// listed, it is the nearest hop that is not one of them — never something
// the client wrote ahead of that.
func TestClientAddress(t *testing.T) {
	cases := []struct {
		name, proxies, peer, forwardedFor, want string
	}{
		{"default: the peer", "", "203.0.113.7:4000", "", "203.0.113.7"},
		{"default: the peer, whatever it says", "", "192.168.1.2:4000", "198.51.100.9", "192.168.1.2"},
		{"listed: what the proxy saw", "10.0.0.2", "10.0.0.2:4000", "198.51.100.9", "198.51.100.9"},
		{"listed: not what the client claimed", "10.0.0.2", "10.0.0.2:4000", "1.1.1.1, 198.51.100.9", "198.51.100.9"},
		{"listed: through two proxies", "10.0.0.2, 10.0.0.3", "10.0.0.2:4000", "1.1.1.1, 198.51.100.9, 10.0.0.3", "198.51.100.9"},
		{"listed: a proxy nobody listed is the client", "10.0.0.2", "10.0.0.2:4000", "198.51.100.9, 10.0.0.3", "10.0.0.3"},
		{"listed: a request of the proxy's own", "10.0.0.2", "10.0.0.2:4000", "", "10.0.0.2"},
		{"listed: nothing readable in the header", "10.0.0.2", "10.0.0.2:4000", "unknown", "10.0.0.2"},
		{"listed: stops at what it cannot read", "10.0.0.2, 10.0.0.3", "10.0.0.2:4000", "198.51.100.9, garbage, 10.0.0.3", "10.0.0.3"},
		{"listed: a hop written with its port", "10.0.0.2", "10.0.0.2:4000", "198.51.100.9:5123", "198.51.100.9"},
		{"listed: an IPv6 hop", "10.0.0.2", "10.0.0.2:4000", "[2001:db8::9]:5123", "2001:db8::9"},
		{"listed: someone else's connection", "10.0.0.2", "203.0.113.7:4000", "198.51.100.9", "203.0.113.7"},
		{"none: the peer", "none", "192.168.1.2:4000", "198.51.100.9", "192.168.1.2"},
		{"a dual-stack peer is its IPv4 self", "", "[::ffff:203.0.113.7]:4000", "", "203.0.113.7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			headers := map[string]string{}
			if c.forwardedFor != "" {
				headers["X-Forwarded-For"] = c.forwardedFor
			}
			seen := through(mustProxies(t, c.proxies), c.peer, headers)
			if got := ClientIP(seen); got != c.want {
				t.Errorf("ClientIP = %q, want %q", got, c.want)
			}
		})
	}
}

// A proxy may send the chain as several header lines.
func TestClientAddressReadsEveryForwardedForLine(t *testing.T) {
	var seen *http.Request
	h := mustProxies(t, "10.0.0.2, 10.0.0.3").Middleware(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r }))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "10.0.0.2:4000"
	req.Header.Add("X-Forwarded-For", "1.1.1.1, 198.51.100.9")
	req.Header.Add("X-Forwarded-For", "10.0.0.3")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got := ClientIP(seen); got != "198.51.100.9" {
		t.Errorf("ClientIP = %q, want 198.51.100.9", got)
	}
}

// Without the middleware (a handler called on its own) the peer is all
// there is.
func TestClientIPWithoutTheMiddleware(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.7:4000"
	req.Header.Set("X-Forwarded-For", "198.51.100.9")
	if got := ClientIP(req); got != "203.0.113.7" {
		t.Errorf("ClientIP = %q, want the peer", got)
	}
}

// A typo in TRUSTED_PROXIES must not widen what is trusted: the entries that
// can be read stand, the rest is reported, and the defaults do not come back.
func TestParseTrustedProxiesLeavesOutWhatItCannotRead(t *testing.T) {
	proxies, err := ParseTrustedProxies("10.0.0.2, 10.0.0/24, traefik")
	if err == nil {
		t.Fatal("no error for entries that are neither an address nor a range")
	}
	if proxies == nil {
		t.Fatal("no proxies returned alongside the error")
	}
	if seen := through(proxies, "10.0.0.2:4000", map[string]string{"X-Forwarded-Proto": "https"}); seen.Header.Get("X-Forwarded-Proto") == "" {
		t.Error("the entry that could be read is not trusted")
	}
	for _, peer := range []string{"127.0.0.1:4000", "192.168.1.2:4000", "10.0.0.9:4000"} {
		if seen := through(proxies, peer, map[string]string{"X-Forwarded-Proto": "https"}); seen.Header.Get("X-Forwarded-Proto") != "" {
			t.Errorf("%s is trusted although TRUSTED_PROXIES does not name it", peer)
		}
	}
}

// One IPv6 client has a whole /64 of addresses to make requests from, so a
// per-client limit counts the network. An IPv4 client is its address.
func TestClientKeyGroupsIPv6ByNetwork(t *testing.T) {
	key := func(remoteAddr string) string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = remoteAddr
		return ClientKey(req)
	}
	if a, b := key("[2001:db8:1:2::1]:4000"), key("[2001:db8:1:2:ffff::9]:5000"); a != b {
		t.Errorf("two addresses of one /64 are counted apart: %q and %q", a, b)
	}
	if a, b := key("[2001:db8:1:2::1]:4000"), key("[2001:db8:1:3::1]:4000"); a == b {
		t.Errorf("two /64 networks share the key %q", a)
	}
	if a, b := key("203.0.113.7:4000"), key("203.0.113.8:4000"); a == b {
		t.Errorf("two IPv4 clients share the key %q", a)
	}
	if a, b := key("203.0.113.7:4000"), key("[::ffff:203.0.113.7]:5000"); a != b {
		t.Errorf("one IPv4 client is counted apart on a dual-stack socket: %q and %q", a, b)
	}
}
