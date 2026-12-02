package httpapi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

func TestInstanceSettings(t *testing.T) {
	pool := connectiontest.Database(t)
	started := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	h := New(Deps{Pool: pool, Hostname: "mail.example.com", StartedAt: started, GiveUpAfter: 72 * time.Hour, RetryBase: time.Minute, RetryMax: time.Hour})
	a := &api{t: t, h: h, pool: pool}
	var s InstanceSettings
	a.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &s)
	if s.Hostname != "mail.example.com" || !s.StartedAt.Equal(started) || s.Version == "" || len(s.Listeners) != 0 {
		t.Fatalf("settings %+v", s)
	}
	if s.Queue.LifetimeSeconds != 259200 || s.Queue.FirstRetrySeconds != 60 || s.Queue.MaxRetrySeconds != 3600 {
		t.Errorf("queue %+v", s.Queue)
	}
	if s.Spf.Host != "_spf.mail.example.com" || s.Spf.Value != "v=spf1 -all" || s.Spf.Status != CheckStatusWarn {
		t.Errorf("spf %+v", s.Spf)
	}
	if s.Database.Name == "" || s.Database.SizeBytes <= 0 || s.Database.Status != CheckStatusOk {
		t.Errorf("database %+v", s.Database)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address) SELECT id, 'eni-1', a FROM ip_pools, unnest(ARRAY['203.0.113.25', '203.0.113.24']) a WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &s)
	if s.Spf.Value != "v=spf1 ip4:203.0.113.24 ip4:203.0.113.25 -all" || s.Spf.Status != CheckStatusOk {
		t.Errorf("spf with two addresses %+v", s.Spf)
	}

	unnamed := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}
	var u InstanceSettings
	unnamed.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &u)
	if u.Hostname != "" || u.Spf.Host != "" || u.Spf.Status != CheckStatusFail || u.Queue.LifetimeSeconds != 259200 {
		t.Errorf("without AFLUEM_HOSTNAME %+v", u)
	}
}

func TestInstanceListenersAndCertificate(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	a := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Secrets: box, Hostname: "mail.example.com"})}
	var s InstanceSettings
	a.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &s)
	if len(s.Listeners) != 0 || s.Certificate != nil {
		t.Fatalf("before a submission process %+v %+v", s.Listeners, s.Certificate)
	}

	q := store.New(pool)
	see := func(name string, port int32, ago time.Duration) {
		t.Helper()
		err := q.SeeListener(t.Context(), store.SeeListenerParams{
			Name: name, Address: "0.0.0.0", Port: port, Tls: "starttls_required", Auth: "required", MaxMessageBytes: 40 << 20,
			SeenAt: pgtype.Timestamptz{Time: time.Now().Add(-ago), Valid: true},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	see("submission", 587, 10*time.Second)
	see("submissions", 465, 2*time.Minute)

	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	notAfter := time.Now().Add(60 * 24 * time.Hour).Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "mail.example.com"}, DNSNames: []string{"mail.example.com"},
		Issuer: pkix.Name{CommonName: "Test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	keyDER, _ := x509.MarshalECPrivateKey(priv)
	data := append(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	if err := (certs.Cache{Pool: pool, Box: box}).Put(t.Context(), "mail.example.com+rsa", data); err != nil {
		t.Fatal(err)
	}

	a.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &s)
	want := []ListenerSettings{
		{Name: ListenerSettingsNameSubmissions, Address: "0.0.0.0", Port: 465, Tls: ListenerSettingsTlsStarttlsRequired, Auth: ListenerSettingsAuthRequired, MaxMessageBytes: 40 << 20, State: ListenerStateStopped},
		{Name: ListenerSettingsNameSubmission, Address: "0.0.0.0", Port: 587, Tls: ListenerSettingsTlsStarttlsRequired, Auth: ListenerSettingsAuthRequired, MaxMessageBytes: 40 << 20, State: ListenerStateListening},
	}
	if !reflect.DeepEqual(s.Listeners, want) {
		t.Fatalf("listeners %+v", s.Listeners)
	}
	c := s.Certificate
	if c == nil || c.Issuer != "mail.example.com" || !reflect.DeepEqual(c.Names, []string{"mail.example.com"}) || !c.NotAfter.Equal(notAfter) || c.Status != CheckStatusOk {
		t.Fatalf("certificate %+v", c)
	}

	unsealed := &api{t: t, pool: pool, h: New(Deps{Pool: pool, Hostname: "mail.example.com"})}
	var u InstanceSettings
	unsealed.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &u)
	if u.Certificate != nil {
		t.Fatalf("without AFLUEM_SECRET_KEY %+v", u.Certificate)
	}
}

func TestCertificateStatus(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, c := range []struct {
		left time.Duration
		want CheckStatus
	}{
		{60 * day, CheckStatusOk}, {20 * day, CheckStatusOk}, {20*day - time.Second, CheckStatusWarn},
		{time.Second, CheckStatusWarn}, {0, CheckStatusFail}, {-day, CheckStatusFail},
	} {
		if got := certificateStatus(now.Add(c.left), now); got != c.want {
			t.Errorf("%v left: %s, want %s", c.left, got, c.want)
		}
	}
}
