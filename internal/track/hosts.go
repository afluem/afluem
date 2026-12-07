package track

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/jobs"
	"github.com/afluem/afluem/internal/store"
)

// Hosts is the set of verified tracking hosts of the domains with
// tracking on, read by Run every interval, so a request is answered from
// memory: a host in the set is allowed, any other is not, without a
// database read.
type Hosts struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger

	mu  sync.RWMutex
	set map[string]bool
}

// Refresh reads the hosts; on error the set read last stays.
func (h *Hosts) Refresh(ctx context.Context) error {
	list, err := store.New(h.Pool).ListTrackingHosts(ctx)
	if err != nil {
		return fmt.Errorf("track: hosts: %w", err)
	}
	set := make(map[string]bool, len(list))
	for _, host := range list {
		set[strings.ToLower(host)] = true
	}
	h.mu.Lock()
	h.set = set
	h.mu.Unlock()
	return nil
}

// Run refreshes the hosts at once and then every interval until ctx
// ends.
func (h *Hosts) Run(ctx context.Context, interval time.Duration) error {
	return jobs.Every(ctx, interval, h.Log, "tracking hosts not read", h.Refresh)
}

// Allowed reports whether host is a tracking host, and known false
// before the first read succeeded.
func (h *Hosts) Allowed(host string) (ok, known bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.set[strings.ToLower(host)], h.set != nil
}
