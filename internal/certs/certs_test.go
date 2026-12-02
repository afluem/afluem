package certs_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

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

func TestManagerIssuesOnceForTheHostname(t *testing.T) {
	c := cache(t)
	client := pebble(t)
	m := certs.New(c, "mail.example.com", "postmaster@example.com", client)
	if _, err := m.GetCertificate(certs.Hello("other.example.com")); err == nil {
		t.Fatal("issued for a name other than the hostname")
	}
	cert, err := m.GetCertificate(certs.Hello("mail.example.com"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cert.PrivateKey.(*ecdsa.PrivateKey); !ok {
		t.Fatalf("key %T, want ECDSA", cert.PrivateKey)
	}
	if cert.Leaf == nil || len(cert.Leaf.DNSNames) != 1 || cert.Leaf.DNSNames[0] != "mail.example.com" {
		t.Fatalf("leaf %+v", cert.Leaf)
	}
	leaf, err := certs.Current(t.Context(), c, "mail.example.com")
	if err != nil || leaf == nil || leaf.SerialNumber.Cmp(cert.Leaf.SerialNumber) != 0 {
		t.Fatalf("stored %v %v", leaf, err)
	}

	offline := certs.New(c, "mail.example.com", "", &acme.Client{DirectoryURL: "https://127.0.0.1:1/dir"})
	again, err := offline.GetCertificate(certs.Hello("mail.example.com"))
	if err != nil || again.Leaf.SerialNumber.Cmp(cert.Leaf.SerialNumber) != 0 {
		t.Fatalf("another process did not read the stored certificate: %v", err)
	}
}
