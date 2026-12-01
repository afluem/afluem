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

	unnamed := &api{t: t, h: New(Deps{Pool: pool}), pool: pool}
	var u InstanceSettings
	unnamed.do(http.MethodGet, "/v1/settings/instance", "", http.StatusOK, &u)
	if u.Hostname != "" || u.Spf.Host != "" || u.Spf.Status != CheckStatusFail || u.Queue.LifetimeSeconds != 259200 {
		t.Errorf("without AFLUEM_HOSTNAME %+v", u)
	}
}
