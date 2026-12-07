package clientip_test

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/afluem/afluem/internal/clientip"
)

func TestOf(t *testing.T) {
	trusted := clientip.Trusted{netip.MustParsePrefix("10.0.0.0/16"), netip.MustParsePrefix("2001:db8::/32")}
	for _, c := range []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"no proxy", "198.51.100.7:4242", nil, "198.51.100.7"},
		{"an untrusted peer's header is ignored", "198.51.100.7:4242", []string{"192.0.2.1"}, "198.51.100.7"},
		{"behind the load balancer", "10.0.3.4:4242", []string{"192.0.2.1"}, "192.0.2.1"},
		{"a forged entry left of the client is not read", "10.0.3.4:4242", []string{"203.0.113.9, 192.0.2.1"}, "192.0.2.1"},
		{"two trusted hops", "10.0.3.4:4242", []string{"192.0.2.1, 10.0.9.9"}, "192.0.2.1"},
		{"split over two headers", "10.0.3.4:4242", []string{"192.0.2.1", "10.0.9.9"}, "192.0.2.1"},
		{"only trusted hops", "10.0.3.4:4242", []string{"10.0.9.9"}, "10.0.9.9"},
		{"no header", "10.0.3.4:4242", nil, "10.0.3.4"},
		{"a malformed entry stops at the last good one", "10.0.3.4:4242", []string{"192.0.2.1, unknown"}, "10.0.3.4"},
		{"IPv6 proxy", "[2001:db8::1]:4242", []string{"2001:db8:ffff::5, 2001:db8::2"}, "2001:db8:ffff::5"},
		{"IPv4-mapped peer", "[::ffff:10.0.3.4]:4242", []string{"192.0.2.1"}, "192.0.2.1"},
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = c.remote
		for _, v := range c.xff {
			r.Header.Add("X-Forwarded-For", v)
		}
		if got := trusted.Of(r); got.String() != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

func TestHandlerRewritesRemoteAddr(t *testing.T) {
	var seen string
	h := clientip.Trusted{netip.MustParsePrefix("10.0.0.0/8")}.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.RemoteAddr }))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.1.2.3:5555"
	r.Header.Set("X-Forwarded-For", "192.0.2.1")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if seen != "192.0.2.1:0" {
		t.Fatalf("RemoteAddr %q", seen)
	}
	if a := clientip.Addr(&http.Request{RemoteAddr: seen}); a.String() != "192.0.2.1" {
		t.Fatalf("Addr %s", a)
	}
}

func TestKeyGroupsAnIPv6HostByItsSlash64(t *testing.T) {
	key := func(remote string) string {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		return clientip.Key(r)
	}
	if a, b := key("[2001:db8:1:2::1]:1"), key("[2001:db8:1:2:ffff::9]:2"); a != b || a != "2001:db8:1:2::/64" {
		t.Fatalf("one /64: %q and %q", a, b)
	}
	if a, b := key("[2001:db8:1:2::1]:1"), key("[2001:db8:1:3::1]:1"); a == b {
		t.Fatalf("two /64s share %q", a)
	}
	if k := key("192.0.2.7:1"); k != "192.0.2.7" {
		t.Fatalf("IPv4 %q", k)
	}
	if k := key("[::ffff:192.0.2.7]:1"); k != "192.0.2.7" {
		t.Fatalf("IPv4-mapped %q", k)
	}
}
