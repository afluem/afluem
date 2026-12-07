package rekey_test

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"testing"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/rekey"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

func key(b byte) string { return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32)) }

func box(t *testing.T, ring string) *secrets.Box {
	t.Helper()
	b, err := secrets.New(ring)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRekeySealsEveryValueUnderTheNewKey(t *testing.T) {
	pool := connectiontest.Database(t)
	old := box(t, key(1))
	d, err := domains.Add(t.Context(), pool, old, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := (certs.Cache{Pool: pool, Box: old}).Put(t.Context(), "mail.example.com", []byte("certificate")); err != nil {
		t.Fatal(err)
	}
	rotated := box(t, key(2)+","+key(1))
	r := &rekey.Rekey{Pool: pool, Box: rotated, Log: slog.New(slog.DiscardHandler)}
	n, err := r.Once(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("first pass sealed %d values, %v; want 2", n, err)
	}
	if n, err := r.Once(t.Context()); err != nil || n != 0 {
		t.Fatalf("second pass sealed %d values, %v; want 0", n, err)
	}
	next := box(t, key(2))
	stored, err := store.New(pool).GetDomain(t.Context(), d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domains.PrivateKey(next, stored); err != nil {
		t.Fatalf("the DKIM key does not open once the old key left the ring: %v", err)
	}
	if got, err := (certs.Cache{Pool: pool, Box: next}).Get(t.Context(), "mail.example.com"); err != nil || string(got) != "certificate" {
		t.Fatalf("the certificate does not open once the old key left the ring: %q %v", got, err)
	}
}
