package domains

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// ErrNotFound means no domain has the id.
var ErrNotFound = errors.New("domains: no such domain")

// Pending is the state of a record no check has read yet.
const Pending = "pending"

// Severities of a record's state.
const (
	SeverityOK   = "ok"
	SeverityWarn = "warn"
	SeverityFail = "fail"
)

// Statuses of a domain, from its records.
const (
	StatusFailing   = "failing"
	StatusAttention = "attention"
	StatusPending   = "pending"
	StatusVerified  = "verified"
)

// States of a domain's tracking.
const (
	TrackingOff     = "off"
	TrackingPending = "pending"
	TrackingActive  = "active"
)

// Severity of a record's state: a missing DMARC record, a missing or
// wrong report authorization, or a missing or wrong MTA-STS, TLS-RPT or
// tracking record costs deliverability, reports, the TLS of mail to the
// return path or tracking, which waits for its record; any other missing
// or wrong record stops mail or bounces it.
func Severity(kind, state string) string {
	switch {
	case state == Verified || state == Pending:
		return SeverityOK
	case kind == KindDMARC && state == Missing, kind == KindDMARCReport,
		kind == KindMTASTS, kind == KindMTASTSHost, kind == KindTLSRPT, kind == KindTracking:
		return SeverityWarn
	}
	return SeverityFail
}

// Checked is a record a domain needs with its state at the last check.
type Checked struct {
	Record
	State    string
	Found    *string
	Severity string
}

// View is a domain with each record it needs, its status and the state
// of its tracking.
type View struct {
	store.Domain
	Records   []Checked
	Status    string
	Tracking  string
	LastCheck *LastCheck
}

// ViewOf is d with recs, the records of its last check, on an instance
// named hostname. The domain is failing with a failing record, pending
// with a record not checked yet, needs attention with a warning, and is
// verified otherwise; a tracking record waits without making it pending.
func ViewOf(d store.Domain, recs []store.DomainRecord, hostname string) (View, error) {
	byKind := map[string]store.DomainRecord{}
	for _, r := range recs {
		byKind[r.Kind] = r
	}
	out := View{Domain: d, Status: StatusVerified, Tracking: TrackingOff}
	if Tracking(d) {
		out.Tracking = TrackingPending
		if r, ok := byKind[KindTracking]; ok && r.State == Verified {
			out.Tracking = TrackingActive
		}
	}
	for _, e := range Expected(d, hostname) {
		c := Checked{Record: e, State: Pending}
		if r, ok := byKind[e.Kind]; ok && d.CheckedAt.Valid {
			c.State, c.Found = r.State, r.Found
		}
		c.Severity = Severity(e.Kind, c.State)
		out.Records = append(out.Records, c)
		switch {
		case c.State == Pending && e.Kind == KindTracking:
		case c.State == Pending:
			out.Status = StatusPending
		case c.Severity == SeverityFail && out.Status != StatusPending:
			out.Status = StatusFailing
		case c.Severity == SeverityWarn && out.Status == StatusVerified:
			out.Status = StatusAttention
		}
	}
	if len(d.LastCheck) > 0 {
		out.LastCheck = &LastCheck{}
		if err := json.Unmarshal(d.LastCheck, out.LastCheck); err != nil {
			return out, fmt.Errorf("domains: %s: last check: %w", d.Name, err)
		}
	}
	return out, nil
}

var statusOrder = map[string]int{StatusFailing: 0, StatusAttention: 1, StatusPending: 2, StatusVerified: 3}

// List answers the domains, failing first, then needing attention,
// pending and verified, each by name.
func List(ctx context.Context, db store.DBTX, hostname string) ([]View, error) {
	q := store.New(db)
	ds, err := q.ListDomains(ctx)
	if err != nil {
		return nil, fmt.Errorf("domains: list: %w", err)
	}
	ids := make([]pgtype.UUID, len(ds))
	for i, d := range ds {
		ids[i] = d.ID
	}
	recs, err := q.ListDomainRecords(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("domains: list records: %w", err)
	}
	out := make([]View, 0, len(ds))
	for _, d := range ds {
		mine := slices.DeleteFunc(slices.Clone(recs), func(r store.DomainRecord) bool { return r.DomainID != d.ID })
		v, err := ViewOf(d, mine, hostname)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b View) int {
		return cmp.Or(statusOrder[a.Status]-statusOrder[b.Status], strings.Compare(a.Name, b.Name))
	})
	return out, nil
}

// load reads the domain id names.
func load(ctx context.Context, db store.DBTX, id string) (store.Domain, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return store.Domain{}, ErrNotFound
	}
	d, err := store.New(db).GetDomain(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, fmt.Errorf("domains: get: %w", err)
	}
	return d, nil
}

// view reads the records of d's last check.
func view(ctx context.Context, db store.DBTX, d store.Domain, hostname string) (View, error) {
	recs, err := store.New(db).ListDomainRecords(ctx, []pgtype.UUID{d.ID})
	if err != nil {
		return View{}, fmt.Errorf("domains: records: %w", err)
	}
	return ViewOf(d, recs, hostname)
}

// Get answers the domain id names.
func Get(ctx context.Context, db store.DBTX, id, hostname string) (View, error) {
	d, err := load(ctx, db, id)
	if err != nil {
		return View{}, err
	}
	return view(ctx, db, d, hostname)
}

// Recheck checks the records of the domain id names now.
func Recheck(ctx context.Context, pool *pgxpool.Pool, r Resolver, id, hostname string, now time.Time) (View, error) {
	if hostname == "" {
		return View{}, ErrNoHostname
	}
	d, err := load(ctx, pool, id)
	if err != nil {
		return View{}, err
	}
	if d, err = Check(ctx, pool, r, d, hostname, now); err != nil {
		return View{}, err
	}
	return view(ctx, pool, d, hostname)
}

// SetTracking turns open and click tracking on or off (nil keeps each)
// and sets the tracking subdomain (nil keeps it); a new subdomain forgets
// the old record's state. With a hostname, it checks the records at
// once, so the answer says whether tracking is active.
func SetTracking(ctx context.Context, pool *pgxpool.Pool, r Resolver, id string, opens, clicks *bool, subdomain *string, hostname string, now time.Time) (View, error) {
	d, err := load(ctx, pool, id)
	if err != nil {
		return View{}, err
	}
	on, click, sub := d.OpenTracking, d.ClickTracking, d.TrackingSubdomain
	if opens != nil {
		on = *opens
	}
	if clicks != nil {
		click = *clicks
	}
	if subdomain != nil {
		if sub, err = NormalizeSubdomain(*subdomain); err != nil {
			return View{}, err
		}
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if sub != d.TrackingSubdomain {
			if err := q.DeleteDomainRecord(ctx, store.DeleteDomainRecordParams{DomainID: d.ID, Kind: KindTracking}); err != nil {
				return err
			}
		}
		var err error
		d, err = q.SetDomainTracking(ctx, store.SetDomainTrackingParams{ID: d.ID, OpenTracking: on, ClickTracking: click, TrackingSubdomain: sub})
		return err
	})
	if err != nil {
		return View{}, fmt.Errorf("domains: set tracking: %w", err)
	}
	if hostname != "" && Tracking(d) {
		if d, err = Check(ctx, pool, r, d, hostname, now); err != nil {
			return View{}, fmt.Errorf("domains: set tracking: check: %w", err)
		}
	}
	return view(ctx, pool, d, hostname)
}
