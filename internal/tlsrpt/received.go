package tlsrpt

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

// ReceivedPolicy is one policy of a received report with its failures.
type ReceivedPolicy struct {
	store.TlsrptReceivedPolicy
	Failures []Failure
}

// Received is a report received about the instance's inbound.
type Received struct {
	store.TlsrptReceived
	Policies []ReceivedPolicy
}

// ListReceived lists limit reports received since from, from offset, the
// latest first, each with its policies, and whether more follow.
func ListReceived(ctx context.Context, db store.DBTX, from time.Time, offset, limit int) ([]Received, bool, error) {
	q := store.New(db)
	rows, err := q.ListReceivedTLSReports(ctx, store.ListReceivedTLSReportsParams{
		RangeFrom: store.Time(from), Max: int32(limit + 1), Skip: int32(offset), //nolint:gosec // G115: callers page at most 100 rows from an offset a cursor holds
	})
	if err != nil {
		return nil, false, fmt.Errorf("tlsrpt: received: %w", err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	policies, err := q.ListReceivedTLSPolicies(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("tlsrpt: received policies: %w", err)
	}
	byReport := map[pgtype.UUID][]ReceivedPolicy{}
	for _, p := range policies {
		out := ReceivedPolicy{TlsrptReceivedPolicy: p}
		if err := json.Unmarshal(p.Failures, &out.Failures); err != nil {
			return nil, false, fmt.Errorf("tlsrpt: received failures: %w", err)
		}
		byReport[p.ReportID] = append(byReport[p.ReportID], out)
	}
	out := make([]Received, 0, len(rows))
	for _, r := range rows {
		out = append(out, Received{TlsrptReceived: r, Policies: byReport[r.ID]})
	}
	return out, more, nil
}
