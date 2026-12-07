package dmarc_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/dmarc/dmarctest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ips/ipstest"
	"github.com/afluem/afluem/internal/secrets"
)

type failing struct{ ipstest.Resolver }

func (failing) LookupAddr(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "server misbehaving", Name: "x", IsTemporary: true}
}

func TestNamerKeepsOnlyNamesThatResolveBack(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	report, err := dmarc.Parse(strings.NewReader("From: a@b.example\r\nContent-Type: text/xml\r\n\r\n" + dmarctest.XML("google.com", "g-1", "example.com", now,
		dmarctest.Row{IP: "192.0.2.60", HeaderFrom: "example.com", Disposition: "none", DKIM: "pass", SPF: "fail", AuthSPF: "softfail", SPFDomain: "sendgrid.net", Count: 6},
		dmarctest.Row{IP: "192.0.2.61", HeaderFrom: "example.com", Disposition: "none", DKIM: "fail", SPF: "fail", Count: 4},
		dmarctest.Row{IP: "192.0.2.62", HeaderFrom: "example.com", Disposition: "none", DKIM: "fail", SPF: "fail", Count: 2},
		dmarctest.Row{IP: "2001:db8::1", HeaderFrom: "example.com", Disposition: "none", DKIM: "pass", SPF: "pass", Count: 1})))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := dmarc.Store(t.Context(), pool, report, now); err != nil || n != 1 {
		t.Fatalf("stored %d: %v", n, err)
	}

	resolver := ipstest.Resolver{
		"192.0.2.60":              {"o1.ptr4021.SendGrid.net."},
		"o1.ptr4021.sendgrid.net": {"192.0.2.60"},
		"192.0.2.61":              {"mail.sendgrid.net.", "forged.sendgrid.net."},
		"forged.sendgrid.net":     {"198.51.100.1"},
		"2001:db8::1":             {"mx.example.org."},
		"mx.example.org":          {"2001:db8::1"},
	}
	n := &dmarc.Namer{Pool: pool, Resolver: resolver, Log: slog.New(slog.DiscardHandler), Refresh: 7 * 24 * time.Hour, Retry: time.Hour, Timeout: time.Second, Batch: 10, Now: func() time.Time { return now }}
	if got, err := n.Once(t.Context()); err != nil || got != 4 {
		t.Fatalf("named %d: %v", got, err)
	}
	for ip, want := range map[string]struct {
		ptr       string
		confirmed bool
	}{
		"192.0.2.60":  {"o1.ptr4021.sendgrid.net", true},
		"192.0.2.61":  {"mail.sendgrid.net", false},
		"192.0.2.62":  {"", false},
		"2001:db8::1": {"mx.example.org", true},
	} {
		got, err := sourceName(t, pool, netip.MustParseAddr(ip))
		if err != nil {
			t.Fatalf("%s: %v", ip, err)
		}
		ptr := ""
		if got.Ptr != nil {
			ptr = *got.Ptr
		}
		if ptr != want.ptr || got.Confirmed != want.confirmed || got.LastError != nil || !got.LookedUpAt.Equal(now) {
			t.Errorf("%s: %q confirmed=%v error=%v at %v", ip, ptr, got.Confirmed, got.LastError, got.LookedUpAt)
		}
	}
	if got, err := n.Once(t.Context()); err != nil || got != 0 {
		t.Fatalf("named again before the refresh %d: %v", got, err)
	}

	n.Now = func() time.Time { return now.Add(8 * 24 * time.Hour) }
	n.Resolver = failing{}
	if got, err := n.Once(t.Context()); err != nil || got != 4 {
		t.Fatalf("refresh %d: %v", got, err)
	}
	got, err := sourceName(t, pool, netip.MustParseAddr("192.0.2.60"))
	if err != nil || got.LastError == nil || !strings.Contains(*got.LastError, "server misbehaving") || got.Ptr == nil || *got.Ptr != "o1.ptr4021.sendgrid.net" || !got.Confirmed {
		t.Fatalf("a failed lookup keeps the name %+v: %v", got, err)
	}
	n.Now = func() time.Time { return now.Add(8*24*time.Hour + 30*time.Minute) }
	if got, err := n.Once(t.Context()); err != nil || got != 0 {
		t.Fatalf("retried before an hour %d: %v", got, err)
	}
	n.Now = func() time.Time { return now.Add(8*24*time.Hour + 61*time.Minute) }
	if got, err := n.Once(t.Context()); err != nil || got != 4 {
		t.Fatalf("retried after an hour %d: %v", got, err)
	}
}

type name struct {
	Ptr        *string
	Confirmed  bool
	LookedUpAt time.Time
	LastError  *string
}

func sourceName(t *testing.T, pool *pgxpool.Pool, ip netip.Addr) (name, error) {
	t.Helper()
	var n name
	err := pool.QueryRow(t.Context(), `SELECT ptr, confirmed, looked_up_at, last_error FROM dmarc_source_names WHERE source_ip = $1`, ip).
		Scan(&n.Ptr, &n.Confirmed, &n.LookedUpAt, &n.LastError)
	return n, err
}
