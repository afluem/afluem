// Package certs keeps the certificates of the instance's own names in
// the database, sealed by AFLUEM_SECRET_KEY: AFLUEM_HOSTNAME, the SMTP
// submission name, the MTA-STS policy hosts and the tracking hosts. One
// Orderer, a loop of the jobs role, gets and renews them from an ACME CA
// (Let's Encrypt by default) with HTTP-01 challenges; every other role
// only reads them into memory (Store) and answers the challenge tokens
// from the database (Challenges), so no TLS handshake waits for the
// database or the CA.
package certs

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/acme/autocert"

	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// Cache is the acme_cache table: the ACME account key, the certificate
// of each name with its private key, and the HTTP-01 tokens, each sealed
// under its key. It keeps the layout of an autocert.Cache.
type Cache struct {
	Pool *pgxpool.Pool
	Box  *secrets.Box
}

// Label is the label an ACME cache entry is sealed under.
func Label(key string) string { return "acme:" + key }

// Get returns the value stored under key, or autocert.ErrCacheMiss.
func (c Cache) Get(ctx context.Context, key string) ([]byte, error) {
	sealed, err := store.New(c.Pool).GetACMECache(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, autocert.ErrCacheMiss
	}
	if err != nil {
		return nil, fmt.Errorf("certs: %w", err)
	}
	return c.Box.Open(sealed, Label(key))
}

// Put seals data and stores it under key.
func (c Cache) Put(ctx context.Context, key string, data []byte) error {
	sealed, err := c.Box.Seal(data, Label(key))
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

// Current returns the stored certificate of hostname, the ECDSA one
// before an RSA one an older release kept for older clients, or nil
// when there is none yet.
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
	return leafOf(data)
}

func leafOf(data []byte) (*x509.Certificate, error) {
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
// include one of hostname's, so a certificate is ordered only once the
// name's DNS points at the instance: a name whose validation would fail
// costs no order against the CA's limits.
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
