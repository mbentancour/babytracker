package middleware

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

const clientIPKey contextKey = "client_ip"

// forwardingHeaders are how a reverse proxy describes the request it passed
// on. From anyone else they are something the client typed.
var forwardingHeaders = []string{
	"Forwarded",
	"X-Forwarded-For",
	"X-Forwarded-Host",
	"X-Forwarded-Port",
	"X-Forwarded-Proto",
	"X-Real-Ip",
}

// TrustedProxies is the set of peers that may speak for a client: the reverse
// proxies in front of this server (TRUSTED_PROXIES).
type TrustedProxies struct {
	nets []netip.Prefix
	// listed is set when the operator named the proxies. Otherwise every
	// loopback, private and link-local peer is taken for one, which is where a
	// proxy on the same host, in the same Docker network or on the LAN
	// connects from — and so do the clients on that network, which is why
	// X-Forwarded-For only names the client once the proxies are listed.
	listed bool
}

// ParseTrustedProxies reads TRUSTED_PROXIES: IP addresses and CIDR ranges
// separated by commas, or "none". Entries it cannot read are left out and
// reported, so a typo narrows what is trusted rather than widening it.
func ParseTrustedProxies(raw string) (*TrustedProxies, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return &TrustedProxies{}, nil
	}
	t := &TrustedProxies{listed: true}
	if strings.EqualFold(raw, "none") {
		return t, nil
	}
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
			t.nets = append(t.nets, netip.PrefixFrom(addr, bits).Masked())
			continue
		}
		addr, err := netip.ParseAddr(item)
		if err != nil {
			unreadable = append(unreadable, item)
			continue
		}
		addr = addr.Unmap().WithZone("")
		t.nets = append(t.nets, netip.PrefixFrom(addr, addr.BitLen()))
	}
	if len(unreadable) > 0 {
		return t, fmt.Errorf("not an IP address or CIDR range: %s", strings.Join(unreadable, ", "))
	}
	return t, nil
}

func (t *TrustedProxies) trusts(addr netip.Addr) bool {
	if !t.listed {
		return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
	}
	for _, n := range t.nets {
		if n.Contains(addr) {
			return true
		}
	}
	return false
}

// Middleware settles who a request is from before anything else looks at it.
// The forwarding headers are removed unless the connection comes from a
// trusted proxy, so nothing further down has to ask who wrote them. The
// client's address (ClientIP) is the peer's or, with the proxies listed, the
// nearest hop in X-Forwarded-For that is not one of them.
func (t *TrustedProxies) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		client := remoteHost(r)
		peer, err := netip.ParseAddr(client)
		if err == nil {
			peer = peer.Unmap().WithZone("")
			client = peer.String()
		}
		switch {
		case err != nil || !t.trusts(peer):
			for _, h := range forwardingHeaders {
				r.Header.Del(h)
			}
		case t.listed:
			client = t.clientOf(peer, r.Header.Values("X-Forwarded-For")).String()
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientIPKey, client)))
	})
}

// clientOf reads X-Forwarded-For from the end the trusted peer wrote, past
// every hop that is itself a trusted proxy. Whatever a client put in the
// header sits before the first address a proxy added, and is never reached.
func (t *TrustedProxies) clientOf(peer netip.Addr, forwardedFor []string) netip.Addr {
	client := peer
	hops := strings.Split(strings.Join(forwardedFor, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, ok := parseHop(hops[i])
		if !ok {
			break
		}
		client = hop
		if !t.trusts(hop) {
			break
		}
	}
	return client
}

// parseHop reads one X-Forwarded-For entry: an address, which some proxies
// write with a port.
func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	addr, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]"))
	if err != nil {
		withPort, perr := netip.ParseAddrPort(s)
		if perr != nil {
			return netip.Addr{}, false
		}
		addr = withPort.Addr()
	}
	return addr.Unmap().WithZone(""), true
}

func remoteHost(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ClientIP is the address a request came from, as far as this server can
// tell: see TrustedProxies.
func ClientIP(r *http.Request) string {
	if ip, ok := r.Context().Value(clientIPKey).(string); ok {
		return ip
	}
	return remoteHost(r)
}

// ClientKey is what a per-client limit counts against: the client's address,
// or for IPv6 the /64 around it, which is what one client has to pick
// addresses from.
func ClientKey(r *http.Request) string {
	ip := ClientIP(r)
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		if prefix, err := addr.Prefix(64); err == nil {
			return prefix.String()
		}
	}
	return addr.String()
}
