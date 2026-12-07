package certs

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// RenewBefore is how long before expiry a certificate is renewed, or a
// third of its lifetime when that is shorter.
const RenewBefore = 30 * 24 * time.Hour

// Due reports whether leaf is within its renewal window at now.
func Due(leaf *x509.Certificate, now time.Time) bool {
	return leaf.NotAfter.Sub(now) < min(leaf.NotAfter.Sub(leaf.NotBefore)/3, RenewBefore)
}

// accountKey is where the ACME account key is stored, as autocert keeps
// it.
const accountKey = "acme_account+key"

// OrderTimeout bounds one order, from the order to the stored
// certificate.
const OrderTimeout = 5 * time.Minute

// Orderer gets the certificate of each name that has none, and renews
// each one within RenewBefore of its expiry. It runs as one jobs loop,
// so one process orders at a time over every replica.
type Orderer struct {
	Cache  Cache
	Client *acme.Client
	// Email is the contact of the ACME account; empty registers none.
	Email string
	// Names lists the names that need a certificate.
	Names func(ctx context.Context) ([]string, error)
	// Ready reports whether name may be ordered now, such as once its DNS
	// points at the instance; nil orders every name.
	Ready func(ctx context.Context, name string) (bool, error)
	// Retry is how long a name whose order failed waits for the next.
	Retry time.Duration
	Log   *slog.Logger
	Now   func() time.Time

	mu         sync.Mutex
	registered bool
	failed     map[string]time.Time
}

// Once orders the certificates that are missing or due. It returns the
// errors of the names it could not order; the other names go on.
func (o *Orderer) Once(ctx context.Context) error {
	names, err := o.Names(ctx)
	if err != nil {
		return fmt.Errorf("certs: names: %w", err)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.Now()
	var errs []error
	for _, name := range names {
		if until, ok := o.failed[name]; ok && now.Before(until) {
			continue
		}
		leaf, err := Current(ctx, o.Cache, name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if leaf != nil && !Due(leaf, now) {
			continue
		}
		if o.Ready != nil {
			ok, err := o.Ready(ctx, name)
			if err != nil {
				errs = append(errs, fmt.Errorf("certs: %s: %w", name, err))
				continue
			}
			if !ok {
				continue
			}
		}
		octx, cancel := context.WithTimeout(ctx, OrderTimeout)
		err = o.order(octx, name)
		cancel()
		if err != nil {
			if o.failed == nil {
				o.failed = map[string]time.Time{}
			}
			o.failed[name] = now.Add(o.Retry)
			errs = append(errs, fmt.Errorf("certs: order %s: %w", name, err))
			continue
		}
		delete(o.failed, name)
		if o.Log != nil {
			o.Log.InfoContext(ctx, "certificate stored", "hostname", name, "renewal", leaf != nil)
		}
	}
	return errors.Join(errs...)
}

// account loads or creates the account key and registers it once per
// process.
func (o *Orderer) account(ctx context.Context) error {
	if o.registered {
		return nil
	}
	if _, err := o.Client.Discover(ctx); err != nil {
		return fmt.Errorf("read the directory: %w", err)
	}
	if o.Client.Key == nil {
		key, err := o.accountKey(ctx)
		if err != nil {
			return err
		}
		o.Client.Key = key
	}
	a := &acme.Account{}
	if o.Email != "" {
		a.Contact = []string{"mailto:" + o.Email}
	}
	if _, err := o.Client.Register(ctx, a, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return fmt.Errorf("register the account: %w", err)
	}
	o.registered = true
	return nil
}

func (o *Orderer) accountKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	data, err := o.Cache.Get(ctx, accountKey)
	if err == nil {
		b, _ := pem.Decode(data)
		if b == nil {
			return nil, errors.New("the stored account key is not PEM")
		}
		return x509.ParseECPrivateKey(b.Bytes)
	}
	if !errors.Is(err, autocert.ErrCacheMiss) {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := o.Cache.Put(ctx, accountKey, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})); err != nil {
		return nil, err
	}
	return key, nil
}

// order gets a certificate for name through HTTP-01: each token waits in
// the cache, where every role's Challenges answers it, until the CA
// validated it.
func (o *Orderer) order(ctx context.Context, name string) error {
	if err := o.account(ctx); err != nil {
		return err
	}
	c := o.Client
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(name))
	if err != nil {
		return fmt.Errorf("new order: %w", err)
	}
	for _, u := range order.AuthzURLs {
		z, err := c.GetAuthorization(ctx, u)
		if err != nil {
			return fmt.Errorf("authorization: %w", err)
		}
		if z.Status != acme.StatusPending {
			continue
		}
		if err := o.authorize(ctx, z); err != nil {
			return err
		}
	}
	if _, err := c.WaitOrder(ctx, order.URI); err != nil {
		return fmt.Errorf("wait for the order: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}}, key)
	if err != nil {
		return err
	}
	chain, _, err := c.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return fmt.Errorf("finalize: %w", err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	_ = pem.Encode(&out, &pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	for _, b := range chain {
		_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: b})
	}
	return o.Cache.Put(ctx, name, out.Bytes())
}

func (o *Orderer) authorize(ctx context.Context, z *acme.Authorization) error {
	var chal *acme.Challenge
	for _, ch := range z.Challenges {
		if ch.Type == "http-01" {
			chal = ch
		}
	}
	if chal == nil {
		return fmt.Errorf("the CA offers no http-01 challenge for %s", z.Identifier.Value)
	}
	resp, err := o.Client.HTTP01ChallengeResponse(chal.Token)
	if err != nil {
		return err
	}
	key := chal.Token + "+http-01"
	if err := o.Cache.Put(ctx, key, []byte(resp)); err != nil {
		return err
	}
	defer func() { _ = o.Cache.Delete(context.WithoutCancel(ctx), key) }()
	if _, err := o.Client.Accept(ctx, chal); err != nil {
		return fmt.Errorf("accept the challenge: %w", err)
	}
	if _, err := o.Client.WaitAuthorization(ctx, z.URI); err != nil {
		return fmt.Errorf("wait for the authorization: %w", err)
	}
	return nil
}
