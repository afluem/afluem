package httpapi

import (
	"context"
	"fmt"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/version"
)

// GetInstanceSettings answers how the instance is set up: its name, its
// queue settings, its SPF record and its database. Listeners and the
// certificate are absent until the instance receives mail, and the SPF
// record holds no address until it has sending addresses.
func (s Server) GetInstanceSettings(ctx context.Context, _ GetInstanceSettingsRequestObject) (GetInstanceSettingsResponseObject, error) {
	db, err := store.New(s.pool).DatabaseSize(ctx)
	if err != nil {
		return nil, fmt.Errorf("instance settings: %w", err)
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
	out.Spf.Value = "v=spf1 -all"
	out.Spf.Status = CheckStatusWarn
	if d.Hostname == "" {
		out.Spf.Status = CheckStatusFail
	} else {
		out.Spf.Host = "_spf." + d.Hostname
	}
	out.Database.Name = db.Name
	out.Database.SizeBytes = int(db.SizeBytes)
	out.Database.Status = CheckStatusOk
	return out, nil
}
