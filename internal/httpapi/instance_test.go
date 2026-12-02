package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/connection/connectiontest"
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
