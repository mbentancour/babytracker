// Package outbound makes the requests whose destination somebody typed into
// the app: webhook deliveries and the Baby Buddy import. A URL says little
// about where a request ends up — a name can resolve to anything and a
// server can redirect — so what is checked is the address each connection
// actually goes to.
package outbound

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrNotAllowed is why a request or connection was refused.
var ErrNotAllowed = errors.New("address is out of reach for outbound requests")

// Policy says which addresses are within reach. The zero value reaches
// public addresses only.
type Policy struct {
	// Private adds the private networks: RFC 1918, carrier-grade NAT and
	// unique local IPv6, where a Home Assistant or a NAS lives.
	Private bool
	// Also lists addresses that are within reach whatever they are.
	Also []netip.Prefix

	// proxy stands in for http.ProxyFromEnvironment in tests.
	proxy func(*http.Request) (*url.URL, error)
}

var (
	// never is this machine and what only it can reach: loopback, link-local
	// (where cloud metadata services listen), "this network", multicast and
	// reserved space, and the metadata addresses that sit in private ranges.
	never = prefixes(
		"0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
		"100.100.100.200/32",
		"::/96", "fe80::/10", "ff00::/8", "fd00:ec2::/32", "fd20:ce::/32",
	)
	private = prefixes(
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10",
		"fc00::/7", "fec0::/10", "64:ff9b:1::/48",
	)
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
)

func prefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

func within(set []netip.Prefix, addr netip.Addr) bool {
	for _, p := range set {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Allows reports whether addr is within reach.
func (p Policy) Allows(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap().WithZone("")
	if within(p.Also, addr) {
		return true
	}
	if nat64.Contains(addr) {
		// A NAT64 gateway forwards to the IPv4 address in the last four bytes.
		b := addr.As16()
		addr = netip.AddrFrom4([4]byte(b[12:]))
		if within(p.Also, addr) {
			return true
		}
	}
	switch {
	case within(never, addr):
		return false
	case within(private, addr):
		return p.Private
	}
	return true
}

// CheckHost refuses a URL's host that is out of reach by what it says: an
// address, or a name for this machine. Any other name is checked when it is
// connected to.
func (p Policy) CheckHost(host string) error {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if p.Allows(netip.AddrFrom4([4]byte{127, 0, 0, 1})) || p.Allows(netip.IPv6Loopback()) {
			return nil
		}
		return fmt.Errorf("%w: %s", ErrNotAllowed, host)
	}
	if addr, err := netip.ParseAddr(host); err == nil && !p.Allows(addr) {
		return fmt.Errorf("%w: %s", ErrNotAllowed, host)
	}
	return nil
}

// control runs for every connection attempt, with the address the name
// resolved to.
func (p Policy) control(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || !p.Allows(ap.Addr()) {
		return fmt.Errorf("%w: %s", ErrNotAllowed, address)
	}
	return nil
}

// Dialer connects only to addresses within reach.
func (p Policy) Dialer() *net.Dialer {
	return &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: p.control}
}

// Client is an HTTP client that connects only to addresses within reach,
// on redirects too.
func (p Policy) Client(timeout time.Duration) *http.Client {
	proxy := p.proxy
	if proxy == nil {
		proxy = http.ProxyFromEnvironment
	}
	base := func(dial *net.Dialer, via func(*http.Request) (*url.URL, error)) *http.Transport {
		return &http.Transport{
			Proxy:                 via,
			DialContext:           dial.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          10,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
		}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &transport{
			policy:  p,
			proxy:   proxy,
			direct:  base(p.Dialer(), nil),
			proxied: base(&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}, proxy),
		},
	}
}

type transport struct {
	policy  Policy
	proxy   func(*http.Request) (*url.URL, error)
	direct  *http.Transport
	proxied *http.Transport
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	via, err := t.proxy(req)
	if err != nil {
		return nil, err
	}
	if via == nil {
		return t.direct.RoundTrip(req)
	}
	// Through a proxy from the environment the connection goes to the proxy
	// and the proxy does the resolving, so what can be checked is what the
	// URL itself says.
	if err := t.policy.CheckHost(req.URL.Hostname()); err != nil {
		return nil, err
	}
	return t.proxied.RoundTrip(req)
}

// ParseAllow reads a list of IP addresses and CIDR ranges separated by
// commas. Entries it cannot read are left out and reported.
func ParseAllow(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	var unreadable []string
	for _, item := range strings.Split(raw, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(item); err == nil {
			addr, bits := prefix.Addr(), prefix.Bits()
			if addr.Is4In6() && bits >= 96 {
				addr, bits = addr.Unmap(), bits-96
			}
			out = append(out, netip.PrefixFrom(addr, bits).Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			unreadable = append(unreadable, item)
			continue
		}
		addr = addr.Unmap().WithZone("")
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	if len(unreadable) > 0 {
		return out, fmt.Errorf("not an IP address or CIDR range: %s", strings.Join(unreadable, ", "))
	}
	return out, nil
}
