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
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/mtasts"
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
	id := mtasts.PolicyID(mtasts.PolicyText(mtasts.ModeTesting, "mail.example.com"))
	if m := s.MtaSts; m == nil || m.Mode != InstanceMtaStsModeTesting || m.Id != id || len(m.Records) != 4 ||
		m.Records[0] != (ZoneRecord{Type: ZoneRecordTypeMX, Host: "mail.example.com", Value: "10 mail.example.com"}) ||
		m.Records[1] != (ZoneRecord{Type: ZoneRecordTypeCNAME, Host: "mta-sts.mail.example.com", Value: "mail.example.com"}) ||
		m.Records[2] != (ZoneRecord{Type: ZoneRecordTypeTXT, Host: "_mta-sts.mail.example.com", Value: "v=STSv1; id=" + id}) ||
		m.Records[3] != (ZoneRecord{Type: ZoneRecordTypeTXT, Host: "_smtp._tls.mail.example.com", Value: "v=TLSRPTv1; rua=mailto:tlsrpt@mail.example.com"}) {
		t.Errorf("mta-sts %+v", s.MtaSts)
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
	if u.Hostname != "" || u.Spf.Host != "" || u.Spf.Status != CheckStatusFail || u.Queue.LifetimeSeconds != 259200 || u.MtaSts != nil {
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
	see("smtp", 25, 2*time.Minute)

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
		{Name: ListenerSettingsNameSmtp, Address: "0.0.0.0", Port: 25, Tls: ListenerSettingsTlsStarttlsRequired, Auth: ListenerSettingsAuthRequired, MaxMessageBytes: 40 << 20, State: ListenerStateStopped},
		{Name: ListenerSettingsNameSubmission, Address: "0.0.0.0", Port: 587, Tls: ListenerSettingsTlsStarttlsRequired, Auth: ListenerSettingsAuthRequired, MaxMessageBytes: 40 << 20, State: ListenerStateListening},
	}
	if !reflect.DeepEqual(s.Listeners, want) {
		t.Fatalf("listeners %+v", s.Listeners)
	}
	c := s.Certificate
	if c == nil || c.Issuer != "mail.example.com" || !reflect.DeepEqual(c.Names, []string{"mail.example.com"}) || !c.ExpiresAt.Equal(notAfter) || c.Status != CheckStatusOk {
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

func TestInstanceState(t *testing.T) {
	pool := connectiontest.Database(t)
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com"}), pool: pool}
	var i Instance
	a.do(http.MethodGet, "/v1/instance", "", http.StatusOK, &i)
	if i.Hostname != "mail.example.com" || i.Version == "" || len(i.Listeners) != 0 ||
		i.Queue.Messages != 0 || i.Queue.OldestSeconds != 0 || i.Queue.Status != CheckStatusOk || i.Database.SizeBytes <= 0 {
		t.Fatalf("an idle instance %+v", i)
	}

	now := time.Now()
	for _, l := range []struct {
		name string
		port int32
		seen time.Time
	}{{"smtp", 25, now}, {"submission", 587, now.Add(-2 * time.Minute)}} {
		if err := store.New(pool).SeeListener(t.Context(), store.SeeListenerParams{
			Name: l.name, Address: "0.0.0.0", Port: l.port, Tls: "starttls_optional", Auth: "none", MaxMessageBytes: 1, SeenAt: pgtype.Timestamptz{Time: l.seen, Valid: true},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `WITH b AS (INSERT INTO mta_bodies (id, raw) VALUES (gen_random_uuid(), '\x00') RETURNING id)
		INSERT INTO mta_queue (recipient, recipient_domain, mail_from, sending_domain, pool_id, body_id, mailbox, destination, created_at)
		SELECT r, split_part(r, '@', 2), 'b+x@bounce.example.com', 'example.com', p.id, b.id, 'other', split_part(r, '@', 2), now() - interval '2 hours'
		FROM ip_pools p, b, unnest(ARRAY['a@example.org', 'b@example.net']) r WHERE p.name = 'default'`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/instance", "", http.StatusOK, &i)
	want := []Listener{{Name: ListenerNameSmtp, Port: 25, State: ListenerStateListening}, {Name: ListenerNameSubmission, Port: 587, State: ListenerStateStopped}}
	if !reflect.DeepEqual(i.Listeners, want) {
		t.Errorf("listeners %+v", i.Listeners)
	}
	if i.Queue.Messages != 2 || i.Queue.OldestSeconds < 7200 || i.Queue.OldestSeconds > 7300 || i.Queue.Status != CheckStatusOk {
		t.Errorf("two messages 2 hours old %+v", i.Queue)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET created_at = now() - interval '3 hours 1 minute' WHERE recipient = 'a@example.org'`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/instance", "", http.StatusOK, &i)
	if i.Queue.Messages != 2 || i.Queue.Status != CheckStatusWarn || i.Queue.OldestSeconds < 3*3600 {
		t.Errorf("a message over 3 hours old %+v", i.Queue)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET created_at = now() - interval '2 hours' - interval '5 hours' * (recipient = 'b@example.net')::int`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodGet, "/v1/instance", "", http.StatusOK, &i)
	if i.Queue.Status != CheckStatusWarn || i.Queue.OldestSeconds < 7*3600 {
		t.Errorf("the other message the oldest %+v", i.Queue)
	}
}

func TestMtaStsModeIsTheAdminsToChange(t *testing.T) {
	pool := connectiontest.Database(t)
	a := &api{t: t, h: New(Deps{Pool: pool, Hostname: "mail.example.com"}), pool: pool}
	var s InstanceSettings
	a.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &s)
	if s.MtaSts == nil || s.MtaSts.Mode != InstanceMtaStsModeTesting {
		t.Fatalf("before a change %+v", s.MtaSts)
	}
	testingID := s.MtaSts.Id

	var m InstanceMtaSts
	a.do(http.MethodPut, "/v1/settings/mta-sts", `{"mode":"enforce"}`, http.StatusOK, &m)
	id := mtasts.PolicyID(mtasts.PolicyText(mtasts.ModeEnforce, "mail.example.com"))
	if m.Mode != InstanceMtaStsModeEnforce || m.Id != id || m.Id == testingID || m.Records[2].Value != "v=STSv1; id="+id {
		t.Fatalf("enforce %+v", m)
	}
	a.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &s)
	if s.MtaSts.Mode != InstanceMtaStsModeEnforce || s.MtaSts.Id != id {
		t.Fatalf("the instance after enforce %+v", s.MtaSts)
	}
	served := &mtasts.Server{Hostname: "mail.example.com", Mode: mtasts.StoredMode(pool)}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "https://mta-sts.mail.example.com"+mtasts.PolicyPath, nil)
	served.ServeHTTP(rec, req)
	if rec.Body.String() != mtasts.PolicyText(mtasts.ModeEnforce, "mail.example.com") {
		t.Fatalf("served %q", rec.Body)
	}

	for _, body := range []string{`{"mode":"none"}`, `{}`, `{"mode":"ENFORCE"}`} {
		a.do(http.MethodPut, "/v1/settings/mta-sts", body, http.StatusBadRequest, nil)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE users SET role = 'member'`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodPut, "/v1/settings/mta-sts", `{"mode":"testing"}`, http.StatusForbidden, nil)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET role = 'admin'`); err != nil {
		t.Fatal(err)
	}
	a.do(http.MethodPut, "/v1/settings/mta-sts", `{"mode":"testing"}`, http.StatusOK, &m)
	if m.Mode != InstanceMtaStsModeTesting || m.Id != testingID {
		t.Fatalf("back to testing %+v", m)
	}

	unnamed := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}
	unnamed.do(http.MethodPut, "/v1/settings/mta-sts", `{"mode":"enforce"}`, http.StatusConflict, nil)
}
