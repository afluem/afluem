package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/database"
	"github.com/afluem/afluem/internal/listeners/beat"
	"github.com/afluem/afluem/internal/mtasts"
	"github.com/afluem/afluem/internal/queue"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/version"
)

// GetInstanceSettings answers how the instance is set up: its name, its
// queue settings, its SPF record, its database, the listeners a
// submission process ran in the last Stale, and the ACME certificate of
// the hostname once one was issued; the SPF record lists every sending
// address.
func (s Server) GetInstanceSettings(ctx context.Context, _ GetInstanceSettingsRequestObject) (GetInstanceSettingsResponseObject, error) {
	dbName, dbSize, err := database.Size(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	spf, addrs, err := ips.SPF(ctx, s.pool)
	if err != nil {
		return nil, err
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
	out.Spf.Value = spf
	out.Spf.Status = CheckStatusOk
	switch {
	case d.Hostname == "":
		out.Spf.Status = CheckStatusFail
	case addrs == 0:
		out.Spf.Status = CheckStatusWarn
	}
	if d.Hostname != "" {
		out.Spf.Host = ips.SPFHost(d.Hostname)
		mode, err := mtasts.StoredMode(s.pool)(ctx)
		if err != nil {
			return nil, fmt.Errorf("instance settings: %w", err)
		}
		out.MtaSts = mtaSTSSettings(d.Hostname, mode)
	}
	now := time.Now()
	rows, err := beat.List(ctx, s.pool, now)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		state := listenerState(r)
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
				ExpiresAt time.Time   `json:"expires_at"`
				Issuer    string      `json:"issuer"`
				Names     []string    `json:"names"`
				Status    CheckStatus `json:"status"`
			}{ExpiresAt: leaf.NotAfter.UTC(), Issuer: leaf.Issuer.CommonName, Names: leaf.DNSNames, Status: certificateStatus(leaf.NotAfter, now)}
		}
	}
	out.Database.Name = dbName
	out.Database.SizeBytes = int(dbSize)
	out.Database.Status = CheckStatusOk
	return out, nil
}

func listenerState(l beat.Seen) ListenerState {
	if !l.Listening {
		return ListenerStateStopped
	}
	return ListenerStateListening
}

// queueWarnAfter is how long the oldest waiting message may wait before
// the queue warns.
const queueWarnAfter = 3 * time.Hour

// GetInstance answers the state of the instance for the console's
// sidebar: its listeners, what waits in the queue and the database size.
func (s Server) GetInstance(ctx context.Context, _ GetInstanceRequestObject) (GetInstanceResponseObject, error) {
	now := time.Now().UTC()
	out := GetInstance200JSONResponse{Hostname: s.instance.Hostname, Version: version.String(), Listeners: []Listener{}}
	rows, err := beat.List(ctx, s.pool, now)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out.Listeners = append(out.Listeners, Listener{Name: ListenerName(r.Name), Port: int(r.Port), State: listenerState(r)})
	}
	var oldest time.Time
	if out.Queue.Messages, oldest, err = queue.Depth(ctx, s.pool, now); err != nil {
		return nil, err
	}
	if !oldest.IsZero() {
		out.Queue.OldestSeconds = int(now.Sub(oldest).Seconds())
	}
	out.Queue.Status = CheckStatusOk
	if time.Duration(out.Queue.OldestSeconds)*time.Second >= queueWarnAfter {
		out.Queue.Status = CheckStatusWarn
	}
	_, size, err := database.Size(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	out.Database.SizeBytes = int(size)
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

func mtaSTSSettings(hostname string, mode mtasts.Mode) *InstanceMtaSts {
	out := &InstanceMtaSts{
		Id:      mtasts.PolicyID(mtasts.PolicyText(mode, hostname)),
		Mode:    InstanceMtaStsMode(mode),
		Records: []ZoneRecord{},
	}
	for _, r := range mtasts.Records(mode, hostname) {
		out.Records = append(out.Records, ZoneRecord{Host: r.Host, Type: ZoneRecordType(r.Type), Value: r.Value})
	}
	return out
}

// UpdateMtaStsSettings sets the mode of the inbound's MTA-STS policy.
func (s Server) UpdateMtaStsSettings(ctx context.Context, req UpdateMtaStsSettingsRequestObject) (UpdateMtaStsSettingsResponseObject, error) {
	if s.instance.Hostname == "" {
		return nil, problem{http.StatusConflict, "", "set AFLUEM_HOSTNAME: the policy names it as the MX"}
	}
	if req.Body == nil || !req.Body.Mode.Valid() {
		return nil, badRequest("mode must be one of testing, enforce")
	}
	mode := mtasts.Mode(req.Body.Mode)
	if err := mtasts.SetMode(ctx, s.pool, mode, time.Now()); err != nil {
		return nil, err
	}
	return UpdateMtaStsSettings200JSONResponse(*mtaSTSSettings(s.instance.Hostname, mode)), nil
}
