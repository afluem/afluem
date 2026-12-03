package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/mtasts"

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
		mode, err := mtasts.StoredMode(s.pool)(ctx)
		if err != nil {
			return nil, fmt.Errorf("instance settings: %w", err)
		}
		out.MtaSts = mtaSTSSettings(d.Hostname, mode)
	}
	rows, err := q.ListListeners(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance settings: listeners: %w", err)
	}
	now := time.Now()
	for _, r := range rows {
		state := listenerState(r.SeenAt.Time, now)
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

// listenerState is stopped once no process reported the listener for
// listeners.Stale.
func listenerState(seen, now time.Time) ListenerState {
	if now.Sub(seen) > listeners.Stale {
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
	q := store.New(s.pool)
	now := time.Now().UTC()
	out := GetInstance200JSONResponse{Hostname: s.instance.Hostname, Version: version.String(), Listeners: []Listener{}}
	rows, err := q.ListListeners(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance: listeners: %w", err)
	}
	for _, r := range rows {
		out.Listeners = append(out.Listeners, Listener{Name: ListenerName(r.Name), Port: int(r.Port), State: listenerState(r.SeenAt.Time, now)})
	}
	waiting, err := q.QueueWaiting(ctx, store.QueueWaitingParams{
		Now: ts(now), AgeBounds: []float64{}, ExpiringBefore: ts(now), SendingDomains: []string{},
	})
	if err != nil {
		return nil, fmt.Errorf("instance: queue: %w", err)
	}
	var oldest time.Time
	for _, r := range waiting {
		out.Queue.Messages += int(r.Waiting)
		if oldest.IsZero() || r.Oldest.Time.Before(oldest) {
			oldest = r.Oldest.Time
		}
	}
	if !oldest.IsZero() {
		out.Queue.OldestSeconds = int(now.Sub(oldest).Seconds())
	}
	out.Queue.Status = CheckStatusOk
	if time.Duration(out.Queue.OldestSeconds)*time.Second >= queueWarnAfter {
		out.Queue.Status = CheckStatusWarn
	}
	db, err := q.DatabaseSize(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance: database: %w", err)
	}
	out.Database.SizeBytes = int(db.SizeBytes)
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

// UpdateMtaStsSettings sets the mode of the inbound's MTA-STS policy;
// only an admin may.
func (s Server) UpdateMtaStsSettings(ctx context.Context, req UpdateMtaStsSettingsRequestObject) (UpdateMtaStsSettingsResponseObject, error) {
	if user, _ := ctx.Value(userContext{}).(store.User); user.Role != string(UserRoleAdmin) {
		return nil, problem{http.StatusForbidden, "only the admin may change the MTA-STS policy"}
	}
	if s.instance.Hostname == "" {
		return nil, problem{http.StatusConflict, "set AFLUEM_HOSTNAME: the policy names it as the MX"}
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
