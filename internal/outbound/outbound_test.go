package outbound

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}

// served starts a server on addr and counts the requests that reach it.
func served(t *testing.T, addr string, h http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", addr, err)
	}
	var hits atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if h != nil {
			h(w, r)
		}
	}))
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestWhatIsWithinReach(t *testing.T) {
	cases := []struct {
		addr            string
		public, private bool // within reach of the zero Policy, and of one with Private
	}{
		{"8.8.8.8", true, true},
		{"93.184.216.34", true, true},
		{"2606:4700:4700::1111", true, true},

		{"10.0.0.5", false, true},
		{"172.16.0.1", false, true},
		{"172.31.255.255", false, true},
		{"192.168.1.10", false, true},
		{"100.64.0.1", false, true}, // carrier-grade NAT, where a tailnet lives
		{"fd12:3456::1", false, true},
		{"fec0::1", false, true},
		{"::ffff:192.168.1.10", false, true},
		{"64:ff9b::c0a8:10a", false, true}, // 192.168.1.10 behind NAT64

		{"127.0.0.1", false, false},
		{"127.8.9.10", false, false},
		{"::1", false, false},
		{"::ffff:127.0.0.1", false, false},
		{"::127.0.0.1", false, false},
		{"64:ff9b::7f00:1", false, false}, // 127.0.0.1 behind NAT64
		{"0.0.0.0", false, false},
		{"0.1.2.3", false, false},
		{"::", false, false},
		{"169.254.169.254", false, false}, // cloud metadata
		{"169.254.1.1", false, false},
		{"::ffff:169.254.169.254", false, false},
		{"64:ff9b::a9fe:a9fe", false, false},
		{"100.100.100.200", false, false}, // metadata inside the CGNAT range
		{"fd00:ec2::254", false, false},   // metadata inside the unique local range
		{"fd20:ce::254", false, false},
		{"fe80::1", false, false},
		{"fe80::1%eth0", false, false},
		{"224.0.0.1", false, false},
		{"ff02::1", false, false},
		{"255.255.255.255", false, false},
		{"240.0.0.1", false, false},
	}
	for _, c := range cases {
		addr := netip.MustParseAddr(c.addr)
		if got := (Policy{}).Allows(addr); got != c.public {
			t.Errorf("public only: Allows(%s) = %v, want %v", c.addr, got, c.public)
		}
		if got := (Policy{Private: true}).Allows(addr); got != c.private {
			t.Errorf("with private networks: Allows(%s) = %v, want %v", c.addr, got, c.private)
		}
	}
	if (Policy{Private: true}).Allows(netip.Addr{}) {
		t.Error("no address at all is within reach")
	}
}

func TestListedAddressesAreWithinReach(t *testing.T) {
	also, err := ParseAllow("127.0.0.1, 169.254.0.0/16 ,::1,::ffff:10.1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Also: also}
	for addr, want := range map[string]bool{
		"127.0.0.1":        true,
		"::ffff:127.0.0.1": true,
		"64:ff9b::7f00:1":  true,
		"127.0.0.2":        false,
		"169.254.169.254":  true,
		"::1":              true,
		"10.1.2.3":         true,
		"10.1.2.4":         false,
		"192.168.1.1":      false,
		"8.8.8.8":          true,
	} {
		if got := p.Allows(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Allows(%s) = %v, want %v", addr, got, want)
		}
	}
}

func TestParseAllowLeavesOutWhatItCannotRead(t *testing.T) {
	got, err := ParseAllow("127.0.0.1,localhost, 10.0.0.0/33,192.168.7.9/24")
	if err == nil || !strings.Contains(err.Error(), "localhost") || !strings.Contains(err.Error(), "10.0.0.0/33") {
		t.Errorf("err = %v, want it to name the entries that are not addresses", err)
	}
	want := []string{"127.0.0.1/32", "192.168.7.0/24"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("entry %d = %s, want %s", i, got[i], want[i])
		}
	}
	if got, err := ParseAllow("  "); err != nil || len(got) != 0 {
		t.Errorf("an empty list: %v, %v", got, err)
	}
}

func TestCheckHost(t *testing.T) {
	network := Policy{Private: true}
	for host, ok := range map[string]bool{
		"ha.example":      true, // a name is checked when it is connected to
		"192.168.1.10":    true,
		"8.8.8.8":         true,
		"localhost":       false,
		"LOCALHOST.":      false,
		"app.localhost":   false,
		"127.0.0.1":       false,
		"::1":             false,
		"0.0.0.0":         false,
		"169.254.169.254": false,
		"fe80::1%eth0":    false,
	} {
		err := network.CheckHost(host)
		if (err == nil) != ok {
			t.Errorf("CheckHost(%q) = %v, want ok=%v", host, err, ok)
		}
		if err != nil && !errors.Is(err, ErrNotAllowed) {
			t.Errorf("CheckHost(%q) = %v, want ErrNotAllowed", host, err)
		}
	}
	if err := (Policy{}).CheckHost("192.168.1.10"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("public only: CheckHost of a private address = %v", err)
	}
	listed := Policy{Also: loopback}
	for _, host := range []string{"localhost", "127.0.0.1"} {
		if err := listed.CheckHost(host); err != nil {
			t.Errorf("with loopback listed: CheckHost(%q) = %v", host, err)
		}
	}
}

// The address a connection goes to is what counts: one that is out of reach
// is never connected to, whether the URL names it or a name resolves to it.
func TestClientConnectsOnlyWithinReach(t *testing.T) {
	srv, hits := served(t, "127.0.0.1:0", nil)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	for _, p := range []Policy{{}, {Private: true}} {
		client := p.Client(5 * time.Second)
		for _, host := range []string{"127.0.0.1", "localhost"} {
			target := "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/"
			resp, err := client.Get(target)
			if err == nil {
				resp.Body.Close()
				t.Fatalf("GET %s went through", target)
			}
			if !errors.Is(err, ErrNotAllowed) {
				t.Errorf("GET %s: %v, want ErrNotAllowed", target, err)
			}
		}
		if _, err := p.Dialer().Dial("tcp", srv.Listener.Addr().String()); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("Dial: %v, want ErrNotAllowed", err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests reached a server that is out of reach", n)
	}

	resp, err := Policy{Also: loopback}.Client(5 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatalf("with the address listed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || hits.Load() != 1 {
		t.Errorf("with the address listed: status %d, %d requests", resp.StatusCode, hits.Load())
	}
}

// A server that is within reach cannot hand the request on to one that is not.
func TestRedirectsAreCheckedToo(t *testing.T) {
	inner, innerHits := served(t, "127.0.0.2:0", nil)
	outer, outerHits := served(t, "127.0.0.1:0", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inner.URL+"/secret", http.StatusFound)
	})

	resp, err := Policy{Also: loopback}.Client(5 * time.Second).Get(outer.URL)
	if err == nil {
		resp.Body.Close()
		t.Fatalf("the redirect was followed: status %d", resp.StatusCode)
	}
	if !errors.Is(err, ErrNotAllowed) {
		t.Errorf("err = %v, want ErrNotAllowed", err)
	}
	if outerHits.Load() != 1 || innerHits.Load() != 0 {
		t.Errorf("requests: %d to the first server, %d to the one out of reach", outerHits.Load(), innerHits.Load())
	}
}

// With a proxy in the environment the proxy connects, so the URL is what
// there is to check.
func TestThroughAProxyTheURLIsChecked(t *testing.T) {
	var asked atomic.Value
	proxy, hits := served(t, "127.0.0.1:0", func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.String())
	})
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Private: true, proxy: func(*http.Request) (*url.URL, error) { return proxyURL, nil }}
	client := p.Client(5 * time.Second)

	for _, target := range []string{"http://127.0.0.1:9/", "http://localhost:9/", "http://169.254.169.254/latest/", "http://[::1]:9/"} {
		resp, err := client.Get(target)
		if err == nil {
			resp.Body.Close()
			t.Fatalf("GET %s went to the proxy", target)
		}
		if !errors.Is(err, ErrNotAllowed) {
			t.Errorf("GET %s: %v, want ErrNotAllowed", target, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests for addresses out of reach went to the proxy", n)
	}

	resp, err := client.Get("http://ha.example/api/webhook/abc")
	if err != nil {
		t.Fatalf("GET through the proxy: %v", err)
	}
	resp.Body.Close()
	if got, _ := asked.Load().(string); got != "http://ha.example/api/webhook/abc" {
		t.Errorf("the proxy was asked for %q", got)
	}
}
