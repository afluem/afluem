package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/reports"
	"github.com/afluem/afluem/internal/rollups"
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
	f := metricQuery{}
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
// the most messages sent first, from the delivery counters by source.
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
	rows, err := s.groups(ctx, metricQuery{}, from, to, to.Sub(from), reports.DimensionSource)
	if err != nil {
		return nil, fmt.Errorf("source stats: %w", err)
	}
	names, err := s.reports().Names(ctx, rows)
	if err != nil {
		return nil, fmt.Errorf("source stats: %w", err)
	}
	slices.SortFunc(rows, func(a, b reports.Sum) int {
		return cmp.Or(cmp.Compare(b.Group.Sent, a.Group.Sent), cmp.Compare(b.Group.Delivered, a.Group.Delivered),
			strings.Compare(a.Key.SourceType, b.Key.SourceType), strings.Compare(a.Key.SourceID, b.Key.SourceID))
	})
	out := ListSourceStats200JSONResponse{Window: w, From: from, To: to, Data: []SourceStats{}}
	for _, r := range rows {
		c := r.Group.Counts
		if r.Key.SourceType == "" || c.Sent+c.Delivered+c.Deferred+c.Returned == 0 {
			continue
		}
		if len(out.Data) == limit {
			break
		}
		out.Data = append(out.Data, SourceStats{
			Source: sourceOf(r.Key.SourceType, r.Key.SourceID, names.Source(r.Key.SourceType, r.Key.SourceID)),
			Sent:   int(c.Sent), Delivered: int(c.Delivered), Deferred: int(c.Deferred), Returned: int(c.Returned),
		})
	}
	return out, nil
}
