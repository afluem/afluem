package certs_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/secrets"
)

const pebbleImage = "ghcr.io/letsencrypt/pebble:2.10.3@sha256:0c81f05db371f436c97fb894bd6d2ab8fc9c8e2ce40f8bef8a8e15941bcd75ef"

func pebble(t *testing.T) *acme.Client {
	t.Helper()
	ctx := t.Context()
	c, err := testcontainers.Run(ctx, pebbleImage,
		testcontainers.WithEnv(map[string]string{"PEBBLE_VA_ALWAYS_VALID": "1", "PEBBLE_WFE_NONCEREJECT": "0", "PEBBLE_VA_NOSLEEP": "1"}),
		testcontainers.WithExposedPorts("14000/tcp"),
		testcontainers.WithWaitStrategy(wait.ForListeningPort("14000/tcp")),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.CopyFileFromContainer(ctx, "/test/certs/pebble.minica.pem")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := io.ReadAll(r)
	_ = r.Close()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(root) {
		t.Fatal("no Pebble root")
	}
	endpoint, err := c.PortEndpoint(ctx, "14000/tcp", "")
	if err != nil {
		t.Fatal(err)
	}
	return &acme.Client{
		DirectoryURL: "https://" + endpoint + "/dir",
		HTTPClient: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "localhost", MinVersion: tls.VersionTLS12},
		}},
	}
}

func cache(t *testing.T) certs.Cache {
	t.Helper()
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	return certs.Cache{Pool: connectiontest.Database(t), Box: box}
}

func TestCacheSealsByKey(t *testing.T) {
	c := cache(t)
	ctx := t.Context()
	if _, err := c.Get(ctx, "a"); !errors.Is(err, autocert.ErrCacheMiss) {
		t.Fatalf("missing key: %v", err)
	}
	if err := c.Put(ctx, "a", []byte("secret value")); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Get(ctx, "a"); err != nil || string(got) != "secret value" {
		t.Fatalf("get %q %v", got, err)
	}
	var stored []byte
	if err := c.Pool.QueryRow(ctx, `SELECT sealed FROM acme_cache WHERE key = 'a'`).Scan(&stored); err != nil || bytes.Contains(stored, []byte("secret")) {
		t.Fatalf("stored in the clear: %v", err)
	}
	if _, err := c.Pool.Exec(ctx, `INSERT INTO acme_cache (key, sealed) SELECT 'b', sealed FROM acme_cache WHERE key = 'a'`); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "b"); err == nil {
		t.Fatal("a value copied to another key opened")
	}
	if err := c.Put(ctx, "a", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Get(ctx, "a"); string(got) != "new" {
		t.Fatalf("replaced %q", got)
	}
	if err := c.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "a"); !errors.Is(err, autocert.ErrCacheMiss) {
		t.Fatalf("deleted key: %v", err)
	}
	if leaf, err := certs.Current(ctx, c, "mail.example.com"); leaf != nil || err != nil {
		t.Fatalf("no certificate yet: %v %v", leaf, err)
	}
}

func selfSigned(t *testing.T, name string, notAfter time.Time) []byte {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return append(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
}

func orderer(c certs.Cache, client *acme.Client, names ...string) *certs.Orderer {
	return &certs.Orderer{
		Cache: c, Client: client, Retry: time.Hour, Now: time.Now, Log: slog.New(slog.DiscardHandler),
		Names: func(context.Context) ([]string, error) { return names, nil },
	}
}

func TestTheOrdererOrdersEachNameOnceAndRenewsADueOne(t *testing.T) {
	c := cache(t)
	o := orderer(c, pebble(t), "mail.example.com", "mta-sts.mail.example.com", "mta-sts.elsewhere.com", "mta-sts.down.example")
	o.Email = "postmaster@example.com"
	o.Ready = func(_ context.Context, name string) (bool, error) {
		switch name {
		case "mta-sts.elsewhere.com":
			return false, nil
		case "mta-sts.down.example":
			return false, errors.New("lookup failed")
		}
		return true, nil
	}
	if err := o.Once(t.Context()); err == nil || !strings.Contains(err.Error(), "mta-sts.down.example") || strings.Contains(err.Error(), "order") {
		t.Fatalf("Once = %v, want only the failed readiness check", err)
	}
	serial := map[string]*big.Int{}
	for _, name := range []string{"mail.example.com", "mta-sts.mail.example.com"} {
		leaf, err := certs.Current(t.Context(), c, name)
		if err != nil || leaf == nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != name {
			t.Fatalf("%s: %v %v", name, leaf, err)
		}
		if _, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok {
			t.Fatalf("%s: key %T, want ECDSA", name, leaf.PublicKey)
		}
		serial[name] = leaf.SerialNumber
	}
	if leaf, _ := certs.Current(t.Context(), c, "mta-sts.elsewhere.com"); leaf != nil {
		t.Fatal("ordered a name that is not ready")
	}

	o.Ready = nil
	o.Names = func(context.Context) ([]string, error) {
		return []string{"mail.example.com", "mta-sts.mail.example.com"}, nil
	}
	if err := c.Put(t.Context(), "mta-sts.mail.example.com", selfSigned(t, "mta-sts.mail.example.com", time.Now().Add(10*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := o.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if leaf, _ := certs.Current(t.Context(), c, "mail.example.com"); leaf.SerialNumber.Cmp(serial["mail.example.com"]) != 0 {
		t.Fatal("a certificate far from its expiry was ordered again")
	}
	leaf, _ := certs.Current(t.Context(), c, "mta-sts.mail.example.com")
	if leaf.SerialNumber.Cmp(big.NewInt(1)) == 0 || certs.Due(leaf, time.Now()) {
		t.Fatalf("a certificate due for renewal was kept: expires %s", leaf.NotAfter)
	}
}

func TestAFailedOrderWaitsBeforeTheNext(t *testing.T) {
	var calls atomic.Int32
	ca := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "down", http.StatusBadRequest)
	}))
	t.Cleanup(ca.Close)
	o := orderer(cache(t), &acme.Client{DirectoryURL: ca.URL, HTTPClient: ca.Client()}, "mail.example.com")
	if err := o.Once(t.Context()); err == nil {
		t.Fatal("an order against a CA that is down succeeded")
	}
	first := calls.Load()
	if first == 0 {
		t.Fatal("the orderer did not reach the CA")
	}
	if err := o.Once(t.Context()); err != nil || calls.Load() != first {
		t.Fatalf("the name was ordered again before Retry: %v, %d calls", err, calls.Load()-first)
	}
}

func TestTheStoreServesFromMemory(t *testing.T) {
	c := cache(t)
	other, err := pgxpool.NewWithConfig(t.Context(), c.Pool.Config().Copy())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put(t.Context(), "mail.example.com", selfSigned(t, "mail.example.com", time.Now().Add(60*24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := c.Put(t.Context(), "token+http-01", []byte("not a certificate")); err != nil {
		t.Fatal(err)
	}
	s := &certs.Store{Cache: certs.Cache{Pool: other, Box: c.Box}}
	if err := s.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	other.Close()
	get := s.For("mail.example.com")
	for _, sni := range []string{"mail.example.com", "MAIL.example.com.", ""} {
		cert, err := get(&tls.ClientHelloInfo{ServerName: sni})
		if err != nil || cert.Leaf == nil || cert.Leaf.DNSNames[0] != "mail.example.com" {
			t.Fatalf("SNI %q with the database closed: %v", sni, err)
		}
	}
	if _, err := get(&tls.ClientHelloInfo{ServerName: "other.example.com"}); !errors.Is(err, certs.ErrNoCertificate) {
		t.Fatalf("an unknown name: %v", err)
	}
	if err := s.Refresh(t.Context()); err == nil {
		t.Fatal("a refresh with the database closed succeeded")
	}
	if _, err := get(&tls.ClientHelloInfo{ServerName: "mail.example.com"}); err != nil {
		t.Fatalf("a failed refresh dropped the certificates: %v", err)
	}
}

func TestChallengesAnswerTheStoredToken(t *testing.T) {
	c := cache(t)
	if err := c.Put(t.Context(), "abc+http-01", []byte("abc.thumbprint")); err != nil {
		t.Fatal(err)
	}
	h := certs.Challenges(c)
	for path, want := range map[string]int{
		"/.well-known/acme-challenge/abc":         http.StatusOK,
		"/.well-known/acme-challenge/missing":     http.StatusNotFound,
		"/.well-known/acme-challenge/abc+http-01": http.StatusNotFound,
		"/.well-known/acme-challenge/":            http.StatusNotFound,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want || (want == http.StatusOK && w.Body.String() != "abc.thumbprint") {
			t.Errorf("%s: %d %q, want %d", path, w.Code, w.Body.String(), want)
		}
	}
}

type resolver map[string][]netip.Addr

func (r resolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if host == "broken.example.com" {
		return nil, &net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}
	}
	a, ok := r[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return a, nil
}

func TestPointingHereNeedsTheNameToResolveToTheInstance(t *testing.T) {
	r := resolver{
		"mail.example.com":         {netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")},
		"mta-sts.mail.example.com": {netip.MustParseAddr("::ffff:192.0.2.10")},
		"mta-sts.elsewhere.com":    {netip.MustParseAddr("198.51.100.7")},
		"mta-sts.v6.example.com":   {netip.MustParseAddr("2001:db8::10")},
	}
	allowed := func(_ context.Context, host string) (bool, error) { return host != "mta-sts.refused.com", nil }
	policy := certs.PointingHere(r, "mail.example.com", allowed)
	for host, want := range map[string]bool{
		"mta-sts.mail.example.com": true,
		"mta-sts.v6.example.com":   true,
		"mta-sts.elsewhere.com":    false,
		"mta-sts.missing.com":      false,
		"mta-sts.refused.com":      false,
	} {
		if got, err := policy(t.Context(), host); got != want || err != nil {
			t.Errorf("%s: %v, %v; want %v", host, got, err, want)
		}
	}
	if ok, err := policy(t.Context(), "broken.example.com"); ok || err == nil {
		t.Errorf("a failed lookup: %v, %v; want an error and no certificate", ok, err)
	}
}
