package dmarc

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

// Counts are messages by class.
type Counts map[Class]int64

// evidence classifies one share of a source's mail and names its sender
// and, when it is non-compliant, its fix.
func evidence(ours bool, ptr *string, confirmed, passed, signed, forwarded, aligned, googleKey bool) (Class, Fix, *Sender) {
	var sender *Sender
	if ptr != nil && confirmed {
		if s, ok := Identify(*ptr); ok {
			sender = &s
		}
	}
	e := Evidence{
		Passed: passed, Ours: ours, Sender: sender, ReceiverForwarded: forwarded, AfluemSigned: signed,
		AlignedSignature: aligned, GoogleDefaultKey: googleKey,
	}
	return Classify(e), Diagnose(e), sender
}

// Source is the mail one address sent as one domain in a window, as
// reports counted it.
type Source struct {
	DomainID     pgtype.UUID
	Domain       string
	SourceIP     string
	Ours         bool
	Ptr          *string
	PtrConfirmed bool
	Sender       *Sender
	Classes      Counts
	Messages     int64
	Passed       int64
	DKIMPassed   int64
	SPFPassed    int64
	Quarantined  int64
	Rejected     int64
	Reporters    int64
	LastSeenAt   time.Time
	// Fix is the fix of most of the source's non-compliant mail.
	Fix Fix
}

// Sources counts the messages of reports since from, of the domain (any
// when invalid), by domain and source address, split into classes. Only
// sources with mail of class (any when empty) are kept, those with the
// most of it first, and totals counts every source.
func Sources(ctx context.Context, db store.DBTX, from time.Time, domain pgtype.UUID, class Class) ([]Source, Counts, error) {
	rows, err := store.New(db).DMARCSourceEvidence(ctx, store.DMARCSourceEvidenceParams{RangeFrom: store.Time(from), DomainID: domain})
	if err != nil {
		return nil, nil, fmt.Errorf("dmarc: sources: %w", err)
	}
	type acc struct {
		*Source
		orgs  map[string]bool
		fixes map[Fix]int64
	}
	by := map[string]acc{}
	var order []string
	totals := Counts{}
	for _, r := range rows {
		k := r.DomainID.String() + "|" + r.SourceIp
		src, ok := by[k]
		if !ok {
			src = acc{
				Source: &Source{DomainID: r.DomainID, Domain: r.Domain, SourceIP: r.SourceIp, Ours: r.Ours, Ptr: r.Ptr, PtrConfirmed: r.PtrConfirmed, Classes: Counts{}},
				orgs:   map[string]bool{}, fixes: map[Fix]int64{},
			}
			by[k] = src
			order = append(order, k)
		}
		c, fix, sender := evidence(r.Ours, r.Ptr, r.PtrConfirmed, r.Passed, r.AfluemSigned, r.ReceiverForwarded, r.AlignedSignature, r.GoogleDefaultKey)
		if sender != nil {
			src.Sender = sender
		}
		src.Classes[c] += r.Messages
		totals[c] += r.Messages
		if fix != "" {
			src.fixes[fix] += r.Messages
		}
		src.Messages += r.Messages
		if r.Passed {
			src.Passed += r.Messages
		}
		src.DKIMPassed += r.DkimPassed
		src.SPFPassed += r.SpfPassed
		src.Quarantined += r.Quarantined
		src.Rejected += r.Rejected
		for _, o := range r.Reporters {
			src.orgs[o] = true
		}
		if seen := r.LastSeen.Time.UTC(); seen.After(src.LastSeenAt) {
			src.LastSeenAt = seen
		}
	}
	out := []Source{}
	for _, k := range order {
		src := by[k]
		if class != "" && src.Classes[class] == 0 {
			continue
		}
		src.Reporters = int64(len(src.orgs))
		for f, n := range src.fixes {
			if src.Fix == "" || n > src.fixes[src.Fix] || (n == src.fixes[src.Fix] && f < src.Fix) {
				src.Fix = f
			}
		}
		out = append(out, *src.Source)
	}
	rank := func(x Source) int64 {
		if class != "" {
			return x.Classes[class]
		}
		return x.Messages
	}
	slices.SortFunc(out, func(a, b Source) int {
		return cmp.Or(cmp.Compare(rank(b), rank(a)), cmp.Compare(b.Messages, a.Messages), cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.SourceIP, b.SourceIP))
	})
	return out, totals, nil
}

// Day is the mail of reports whose period ends on one UTC day, by class.
type Day struct {
	Day     time.Time
	Classes Counts
}

// Series counts the messages of reports since from, of the domain (any
// when invalid), by the UTC day a report's period ends in, every day up
// to now.
func Series(ctx context.Context, db store.DBTX, from, now time.Time, domain pgtype.UUID) ([]Day, error) {
	rows, err := store.New(db).DMARCDailyEvidence(ctx, store.DMARCDailyEvidenceParams{RangeFrom: store.Time(from), DomainID: domain})
	if err != nil {
		return nil, fmt.Errorf("dmarc: series: %w", err)
	}
	out := []Day{}
	index := map[string]int{}
	for day := from.Truncate(24 * time.Hour); !day.After(now.UTC()); day = day.AddDate(0, 0, 1) {
		index[day.Format(time.DateOnly)] = len(out)
		out = append(out, Day{Day: day, Classes: Counts{}})
	}
	for _, r := range rows {
		i, ok := index[r.Day.Time.Format(time.DateOnly)]
		if !ok {
			continue
		}
		c, _, _ := evidence(r.Ours, r.Ptr, r.PtrConfirmed, r.Passed, r.AfluemSigned, r.ReceiverForwarded, false, false)
		out[i].Classes[c] += r.Messages
	}
	return out, nil
}

// Reports lists limit reports received since from, of the domain (any
// when invalid), from offset, the latest first, and whether more follow.
func Reports(ctx context.Context, db store.DBTX, from time.Time, domain pgtype.UUID, offset, limit int) ([]store.ListDMARCReportsRow, bool, error) {
	rows, err := store.New(db).ListDMARCReports(ctx, store.ListDMARCReportsParams{
		RangeFrom: store.Time(from), DomainID: domain, Max: int32(limit + 1), Skip: int32(offset), //nolint:gosec // G115: callers page at most 100 rows from an offset a cursor holds
	})
	if err != nil {
		return nil, false, fmt.Errorf("dmarc: reports: %w", err)
	}
	if len(rows) > limit {
		return rows[:limit], true, nil
	}
	return rows, false, nil
}
