// Package clientip finds the address of the client behind the load
// balancers and proxies the operator trusts (AFLUEM_TRUSTED_PROXIES), so
// rate limits and the request log see the client, not the proxy.
package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// Trusted are the proxies whose X-Forwarded-For the edge believes.
type Trusted []netip.Prefix

func (t Trusted) trusts(a netip.Addr) bool {
	a = a.Unmap()
	return slices.ContainsFunc(t, func(p netip.Prefix) bool { return p.Contains(a) })
}

// Of is the client address of r: the connection's address, or, when that
// is a trusted proxy, the rightmost X-Forwarded-For entry that is not a
// trusted proxy. Entries left of it can be forged by the client, so they
// are never read. A malformed entry stops the walk at the last address
// known good.
func (t Trusted) Of(r *http.Request) netip.Addr {
	peer := Parse(r.RemoteAddr)
	if !peer.IsValid() || !t.trusts(peer) {
		return peer
	}
	hops := forwarded(r.Header.Values("X-Forwarded-For"))
	client := peer
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return client
		}
		client = a.Unmap()
		if !t.trusts(client) {
			return client
		}
	}
	return client
}

// Handler sets r.RemoteAddr to the client address Of finds, before next
// serves r.
func (t Trusted) Handler(next http.Handler) http.Handler {
	if len(t) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := t.Of(r); a.IsValid() {
			r.RemoteAddr = netip.AddrPortFrom(a, 0).String()
		}
		next.ServeHTTP(w, r)
	})
}

// Key is the rate limit key of r's client: its IPv4 address, or the /64
// of its IPv6 address, since one IPv6 host commonly holds a whole /64
// and could take a fresh key per request otherwise.
func Key(r *http.Request) string {
	a := Addr(r)
	if a.Is6() {
		return netip.PrefixFrom(a, 64).Masked().String()
	}
	return a.String()
}

// Addr is the address of r.RemoteAddr, with or without a port; the zero
// Addr when it has none.
func Addr(r *http.Request) netip.Addr { return Parse(r.RemoteAddr) }

// Parse is the address of remote, an IP address with or without a port,
// such as a RemoteAddr; the zero Addr when it holds none.
func Parse(remote string) netip.Addr {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap()
}

// Host is the address of remote as Parse reads it, as text; "" when it
// holds none.
func Host(remote string) string {
	if a := Parse(remote); a.IsValid() {
		return a.String()
	}
	return ""
}

func forwarded(values []string) []string {
	var out []string
	for _, v := range values {
		out = append(out, strings.Split(v, ",")...)
	}
	return out
}
