package connection

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Triggers of a check run.
const (
	TriggerConnect   = "connect"
	TriggerSchedule  = "schedule"
	TriggerVerifyNow = "verify_now"
)

// Every is how often a connection's checks run again on their own.
const Every = 15 * time.Minute

// RateWindow is the window of the bounce and complaint rates.
const RateWindow = 24 * time.Hour

// Checker runs the checks of connections and stores their runs and
// account health.
type Checker struct {
	Pool      *pgxpool.Pool
	AWS       AWS
	Principal *Principal
	Log       *slog.Logger
	// Interval is how often Run looks for connections whose checks are
	// due; Every says when one is.
	Interval time.Duration
}

// Run is one stored check run.
type Run struct {
	ID      string
	At      time.Time
	Trigger string
	Passed  bool
	Checks  []Check
}

// Failures returns the failed checks of r.
func (r Run) Failures() []Check {
	var out []Check
	for _, c := range r.Checks {
		if c.Status != StatusOK {
			out = append(out, c)
		}
	}
	return out
}

// RegionOK reports whether the role and every SES check of r passed in
// region; a failure of the event stream is the connection's, not the
// region's.
func (r Run) RegionOK(region string) bool {
	for _, c := range r.Failures() {
		if c.Group == GroupEventStream {
			continue
		}
		if len(c.Regions) == 0 {
			return false
		}
		for _, x := range c.Regions {
			if x == region {
				return false
			}
		}
	}
	return true
}

// RunOf decodes a stored run.
func RunOf(row store.ProviderCheckRun) (Run, error) {
	r := Run{ID: row.ID.String(), At: row.RanAt.Time, Trigger: row.Trigger, Passed: row.Passed}
	if err := json.Unmarshal(row.Checks, &r.Checks); err != nil {
		return Run{}, fmt.Errorf("connection: decode check run %s: %w", r.ID, err)
	}
	return r, nil
}

// TargetOf returns what the checks of a stored connection check.
func TargetOf(s store.ProviderSetup, principal string) Target {
	t := Target{ExternalID: s.ExternalID, Principal: principal, Regions: s.Regions}
	if s.Credentials != nil {
		t.Credentials = *s.Credentials
	}
	if s.RoleArn != nil {
		t.RoleARN = *s.RoleArn
	}
	if s.QueueUrl != nil {
		t.QueueURL = *s.QueueUrl
	}
	return t
}

// Record stores res as a run of connection id. With health, it also
// stores the account health of each region res read, forgets the regions
// outside regions, and recomputes the bounce and complaint rates.
func (c *Checker) Record(ctx context.Context, id pgtype.UUID, trigger string, res Result, health bool, regions []string) (Run, error) {
	checks, err := json.Marshal(res.Checks)
	if err != nil {
		return Run{}, fmt.Errorf("connection: encode checks: %w", err)
	}
	tx, err := c.Pool.Begin(ctx)
	if err != nil {
		return Run{}, fmt.Errorf("connection: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	row, err := q.InsertProviderCheckRun(ctx, store.InsertProviderCheckRunParams{ConnectionID: id, Trigger: trigger, Passed: res.Passed(), Checks: checks})
	if err != nil {
		return Run{}, fmt.Errorf("connection: insert check run: %w", err)
	}
	if health {
		for region, a := range res.Accounts {
			var ids []byte
			if found, ok := res.Identities[region]; ok {
				if ids, err = json.Marshal(found); err != nil {
					return Run{}, fmt.Errorf("connection: encode identities: %w", err)
				}
			}
			if err := q.UpsertProviderRegionHealth(ctx, store.UpsertProviderRegionHealthParams{
				ConnectionID:      id,
				Region:            region,
				Production:        a.Production,
				SendingEnabled:    a.SendingEnabled,
				EnforcementStatus: Enforcement(a.EnforcementStatus),
				SentLast24h:       count(a.SentLast24Hours),
				Max24hSend:        count(a.Max24HourSend),
				MaxSendRate:       max(a.MaxSendRate, 0),
				Identities:        ids,
			}); err != nil {
				return Run{}, fmt.Errorf("connection: store health: %w", err)
			}
		}
		if err := q.DeleteProviderRegionHealthOutside(ctx, store.DeleteProviderRegionHealthOutsideParams{ConnectionID: id, Regions: regions}); err != nil {
			return Run{}, fmt.Errorf("connection: forget regions: %w", err)
		}
		if err := refreshRates(ctx, q, id); err != nil {
			return Run{}, err
		}
		if res.QueueDepth != nil {
			if err := q.SetProviderQueueDepth(ctx, store.SetProviderQueueDepthParams{ID: id, MessagesInQueue: int32p(*res.QueueDepth)}); err != nil {
				return Run{}, fmt.Errorf("connection: store queue depth: %w", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Run{}, fmt.Errorf("connection: commit: %w", err)
	}
	return RunOf(row)
}

// refreshRates sets the bounce and complaint rates of each region of id
// from the events of the last RateWindow: the share of messages with a
// permanent bounce and with a complaint. A region without events gets 0.
func refreshRates(ctx context.Context, q *store.Queries, id pgtype.UUID) error {
	rows, err := q.ProviderRegionRates(ctx, store.ProviderRegionRatesParams{ConnectionID: id, Since: pgtype.Timestamptz{Time: time.Now().Add(-RateWindow), Valid: true}})
	if err != nil {
		return fmt.Errorf("connection: rates: %w", err)
	}
	health, err := q.ListProviderRegionHealth(ctx, []pgtype.UUID{id})
	if err != nil {
		return fmt.Errorf("connection: list health: %w", err)
	}
	byRegion := map[string]store.ProviderRegionRatesRow{}
	for _, r := range rows {
		byRegion[r.Region] = r
	}
	for _, h := range health {
		r := byRegion[h.Region]
		bounce, complaint := 0.0, 0.0
		if r.Messages > 0 {
			bounce = float64(r.Bounced) / float64(r.Messages)
			complaint = float64(r.Complained) / float64(r.Messages)
		}
		if err := q.SetProviderRegionRates(ctx, store.SetProviderRegionRatesParams{ConnectionID: id, Region: h.Region, BounceRate: &bounce, ComplaintRate: &complaint}); err != nil {
			return fmt.Errorf("connection: set rates: %w", err)
		}
	}
	return nil
}

// Enforcement maps an SES EnforcementStatus, lowercased, to the API's
// healthy, probation or shutdown; an unknown status is probation, so it
// is not shown as healthy.
func Enforcement(s string) string {
	switch s {
	case "", "healthy":
		return "healthy"
	case "shutdown":
		return "shutdown"
	}
	return "probation"
}

func int32p(n int) *int32 {
	v := int32(min(max(n, 0), math.MaxInt32))
	return &v
}

func count(f float64) int64 {
	if math.IsNaN(f) || f < 0 {
		return 0
	}
	return int64(min(f, math.MaxInt32))
}

// Recheck probes a verified connection again and records the run under
// trigger, with its account health.
func (c *Checker) Recheck(ctx context.Context, s store.ProviderSetup, trigger string) (Run, error) {
	principal := ""
	if c.Principal != nil {
		principal, _ = c.Principal.Get(ctx)
	}
	res := Probe(ctx, c.AWS, TargetOf(s, principal))
	return c.Record(ctx, s.ID, trigger, res, true, s.Regions)
}

// CheckDue runs the checks of every connection whose next check is due,
// claiming each so that one worker of many runs it, and returns how many
// ran.
func (c *Checker) CheckDue(ctx context.Context) (int, error) {
	q := store.New(c.Pool)
	n := 0
	for {
		due, err := q.ClaimDueProviderChecks(ctx, store.ClaimDueProviderChecksParams{EverySeconds: Every.Seconds(), Batch: 10})
		if err != nil {
			return n, fmt.Errorf("connection: claim due checks: %w", err)
		}
		if len(due) == 0 {
			return n, nil
		}
		for _, s := range due {
			run, err := c.Recheck(ctx, s, TriggerSchedule)
			if err != nil {
				if ctx.Err() != nil {
					return n, nil
				}
				c.Log.ErrorContext(ctx, "provider check not stored", "connection_id", s.ID.String(), "error", err)
				continue
			}
			n++
			if !run.Passed {
				c.Log.WarnContext(ctx, "provider check failed", "connection_id", s.ID.String(), "failures", len(run.Failures()))
			}
		}
	}
}

// Run checks the due connections every Interval until ctx is done, then
// returns nil.
func (c *Checker) Run(ctx context.Context) error {
	ticker := time.NewTicker(c.Interval)
	defer ticker.Stop()
	for {
		if _, err := c.CheckDue(ctx); err != nil && ctx.Err() == nil {
			c.Log.WarnContext(ctx, "provider checks not run", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
