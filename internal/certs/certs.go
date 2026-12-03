// Package certs gets and renews the certificate of AFLUEM_HOSTNAME from an
// ACME CA, Let's Encrypt by default, and keeps it in the database sealed
// by AFLUEM_SECRET_KEY, so every process presents the same one.
package certs

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"

	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// RenewBefore is how long before expiry the certificate is renewed.
const RenewBefore = 30 * 24 * time.Hour

// Cache is an autocert.Cache over the acme_cache table: the account key,
// the certificate with its private key, and HTTP-01 tokens, so a token
// one process asked for is answered by any process behind port 80.
type Cache struct {
	Pool *pgxpool.Pool
	Box  *secrets.Box
}

func label(key string) string { return "acme:" + key }

// Get returns the value stored under key, or autocert.ErrCacheMiss.
func (c Cache) Get(ctx context.Context, key string) ([]byte, error) {
	sealed, err := store.New(c.Pool).GetACMECache(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, autocert.ErrCacheMiss
	}
	if err != nil {
		return nil, fmt.Errorf("certs: %w", err)
	}
	return c.Box.Open(sealed, label(key))
}

// Put seals data and stores it under key.
func (c Cache) Put(ctx context.Context, key string, data []byte) error {
	sealed, err := c.Box.Seal(data, label(key))
	if err != nil {
		return err
	}
	if err := store.New(c.Pool).PutACMECache(ctx, store.PutACMECacheParams{Key: key, Sealed: sealed}); err != nil {
		return fmt.Errorf("certs: %w", err)
	}
	return nil
}

// Delete removes the value stored under key.
func (c Cache) Delete(ctx context.Context, key string) error {
	if err := store.New(c.Pool).DeleteACMECache(ctx, key); err != nil {
		return fmt.Errorf("certs: %w", err)
	}
	return nil
}

// New returns a manager that gets a certificate for hostname, and for the
// names also allows when also is set, with the account email when set,
// from the directory of client.
func New(c Cache, hostname, email string, client *acme.Client, also func(ctx context.Context, host string) (bool, error)) *autocert.Manager {
	only := autocert.HostWhitelist(hostname)
	return &autocert.Manager{
		Prompt: autocert.AcceptTOS,
		HostPolicy: func(ctx context.Context, host string) error {
			err := only(ctx, host)
			if err == nil || also == nil {
				return err
			}
			ok, aerr := also(ctx, host)
			switch {
			case aerr != nil:
				return fmt.Errorf("certs: %w", aerr)
			case !ok:
				return err
			}
			return nil
		},
		Cache: c, Email: email, Client: client, RenewBefore: RenewBefore,
	}
}

// Hello is the ClientHello of a TLS 1.3 client that takes ECDSA, for
// asking a manager for the certificate before a client connects.
func Hello(hostname string) *tls.ClientHelloInfo {
	return &tls.ClientHelloInfo{
		ServerName: hostname, SupportedVersions: []uint16{tls.VersionTLS13},
		CipherSuites:     []uint16{tls.TLS_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256},
		SignatureSchemes: []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256}, SupportedCurves: []tls.CurveID{tls.CurveP256},
	}
}

// Current returns the stored certificate of hostname, the ECDSA one
// before the RSA one autocert keeps for older clients, or nil when there
// is none yet.
func Current(ctx context.Context, c Cache, hostname string) (*x509.Certificate, error) {
	data, err := c.Get(ctx, hostname)
	if errors.Is(err, autocert.ErrCacheMiss) {
		data, err = c.Get(ctx, hostname+"+rsa")
	}
	if errors.Is(err, autocert.ErrCacheMiss) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, errors.New("certs: no certificate stored with the key")
		}
		if b.Type == "CERTIFICATE" {
			return x509.ParseCertificate(b.Bytes)
		}
	}
}

// Resolver looks up the addresses of a name.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// PointingHere allows a name that allowed accepts and whose addresses
// include one of hostname's, so a certificate is asked for only once the
// name's DNS points at the instance: a name whose validation would fail
// costs no order against the CA's limits, whoever sends it as SNI.
func PointingHere(r Resolver, hostname string, allowed func(context.Context, string) (bool, error)) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, host string) (bool, error) {
		if ok, err := allowed(ctx, host); !ok || err != nil {
			return ok, err
		}
		here, err := r.LookupNetIP(ctx, "ip", hostname)
		if err != nil {
			return false, fmt.Errorf("look up %s: %w", hostname, err)
		}
		there, err := r.LookupNetIP(ctx, "ip", host)
		var dns *net.DNSError
		if errors.As(err, &dns) && dns.IsNotFound {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("look up %s: %w", host, err)
		}
		for _, a := range there {
			if slices.ContainsFunc(here, func(h netip.Addr) bool { return h.Unmap() == a.Unmap() }) {
				return true, nil
			}
		}
		return false, nil
	}
}
