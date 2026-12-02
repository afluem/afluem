package httpapi

import (
	"context"
	"fmt"
	"time"

	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

func outcomeOf(c rollups.Counts) OutcomeCounts {
	return OutcomeCounts{Sent: int(c.Sent), Delivered: int(c.Delivered), Deferred: int(c.Deferred), Returned: int(c.Returned)}
}

// GetDeliveryStats answers the delivery events of a window, of the window
// before it and of each bucket, from the rollups.
func (s Server) GetDeliveryStats(ctx context.Context, req GetDeliveryStatsRequestObject) (GetDeliveryStatsResponseObject, error) {
	if err := checkWindow(req.Params.Window); err != nil {
		return nil, err
	}
	w, from, to := bounds(req.Params.Window, nil, nil, time.Now())
	res := bucketOf[w]
	f := rollupFilter{mailboxes: []string{}, domains: []string{}}
	slots, err := s.slots(ctx, f, from, to, res)
	if err != nil {
		return nil, err
	}
	previous, err := s.total(ctx, f, from.Add(-spanOf[w]), from)
	if err != nil {
		return nil, err
	}
	out := GetDeliveryStats200JSONResponse{Window: w, From: from, To: to, BucketSeconds: int(res.Seconds()), Previous: outcomeOf(previous.Counts), Buckets: []DeliveryBucket{}}
	var total rollups.Counts
	for i, g := range slots {
		total.Add(g.Counts)
		out.Buckets = append(out.Buckets, DeliveryBucket{
			Start: from.Add(res * time.Duration(i)), Sent: int(g.Sent), Delivered: int(g.Delivered), Deferred: int(g.Deferred), Returned: int(g.Returned),
		})
	}
	out.Totals = outcomeOf(total)
	return out, nil
}

// ListSourceStats answers the sources with delivery events in a window,
// the most messages sent first.
func (s Server) ListSourceStats(ctx context.Context, req ListSourceStatsRequestObject) (ListSourceStatsResponseObject, error) {
	if err := checkWindow(req.Params.Window); err != nil {
		return nil, err
	}
	if err := checkLimit(req.Params.Limit); err != nil {
		return nil, err
	}
	limit := 10
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	w, from, to := bounds(req.Params.Window, nil, nil, time.Now())
	rows, err := store.New(s.pool).SourceTotals(ctx, store.SourceTotalsParams{RangeFrom: ts(from), RangeTo: ts(to), Max: int32(limit)}) //nolint:gosec // G115: limit is at most 100
	if err != nil {
		return nil, fmt.Errorf("source stats: %w", err)
	}
	out := ListSourceStats200JSONResponse{Window: w, From: from, To: to, Data: []SourceStats{}}
	for _, r := range rows {
		out.Data = append(out.Data, SourceStats{
			Source: sourceOf(r.SourceType, r.SourceID, r.Name),
			Sent:   int(r.Sent), Delivered: int(r.Delivered), Deferred: int(r.Deferred), Returned: int(r.Returned),
		})
	}
	return out, nil
}
