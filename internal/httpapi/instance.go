package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/submission"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/version"
)

// GetInstanceSettings answers how the instance is set up: its name, its
// queue settings, its SPF record, its database, the listeners a
// submission process ran in the last Stale, and the ACME certificate of
// the hostname once one was issued; the SPF record lists every sending
// address.
func (s Server) GetInstanceSettings(ctx context.Context, _ GetInstanceSettingsRequestObject) (GetInstanceSettingsResponseObject, error) {
	q := store.New(s.pool)
	db, err := q.DatabaseSize(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance settings: %w", err)
	}
	addrs, err := q.ListIPAddresses(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance settings: addresses: %w", err)
	}
	d := s.instance
	out := GetInstanceSettings200JSONResponse{
		Hostname:  d.Hostname,
		Version:   version.String(),
		StartedAt: d.StartedAt.UTC(),
		Listeners: []ListenerSettings{},
	}
	out.Queue.LifetimeSeconds = int(s.giveUp.Seconds())
	out.Queue.FirstRetrySeconds = int(d.RetryBase.Seconds())
	out.Queue.MaxRetrySeconds = int(d.RetryMax.Seconds())
	out.Spf.Value = ips.SPFRecord(addrs)
	out.Spf.Status = CheckStatusOk
	switch {
	case d.Hostname == "":
		out.Spf.Status = CheckStatusFail
	case len(addrs) == 0:
		out.Spf.Status = CheckStatusWarn
	}
	if d.Hostname != "" {
		out.Spf.Host = ips.SPFHost(d.Hostname)
	}
	rows, err := q.ListListeners(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance settings: listeners: %w", err)
	}
	now := time.Now()
	for _, r := range rows {
		state := ListenerStateListening
		if now.Sub(r.SeenAt.Time) > submission.Stale {
			state = ListenerStateStopped
		}
		out.Listeners = append(out.Listeners, ListenerSettings{
			Name: ListenerSettingsName(r.Name), Address: r.Address, Port: int(r.Port), Tls: ListenerSettingsTls(r.Tls),
			Auth: ListenerSettingsAuth(r.Auth), MaxMessageBytes: int(r.MaxMessageBytes), State: state,
		})
	}
	if d.Hostname != "" && d.Secrets != nil {
		leaf, err := certs.Current(ctx, certs.Cache{Pool: s.pool, Box: d.Secrets}, d.Hostname)
		if err != nil {
			return nil, fmt.Errorf("instance settings: certificate: %w", err)
		}
		if leaf != nil {
			out.Certificate = &struct {
				Issuer   string      `json:"issuer"`
				Names    []string    `json:"names"`
				NotAfter time.Time   `json:"not_after"`
				Status   CheckStatus `json:"status"`
			}{Issuer: leaf.Issuer.CommonName, Names: leaf.DNSNames, NotAfter: leaf.NotAfter.UTC(), Status: certificateStatus(leaf.NotAfter, now)}
		}
	}
	out.Database.Name = db.Name
	out.Database.SizeBytes = int(db.SizeBytes)
	out.Database.Status = CheckStatusOk
	return out, nil
}

// certificateStatus is fail once the certificate expired, and warn once
// its renewal is 10 days late.
func certificateStatus(notAfter, now time.Time) CheckStatus {
	switch left := notAfter.Sub(now); {
	case left <= 0:
		return CheckStatusFail
	case left < certs.RenewBefore-10*24*time.Hour:
		return CheckStatusWarn
	}
	return CheckStatusOk
}
