package httpapi

import (
	"context"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/stats"
	"github.com/afluem/afluem/internal/store"
)

// ListReplyStats answers the replies receiving servers gave in a window,
// from the 5-minute reply rollups, the most frequent first.
func (s Server) ListReplyStats(ctx context.Context, req ListReplyStatsRequestObject) (ListReplyStatsResponseObject, error) {
	p := req.Params
	for _, err := range []error{
		checkWindow(p.Window),
		checkLimit(p.Limit),
		checkRange(p.Window, p.Start, p.End),
		checkEnum(p.Class, "class must be deferred or returned"),
		check(p.Samples == nil || (*p.Samples >= 0 && *p.Samples <= 5), "samples must be between 0 and 5"),
	} {
		if err != nil {
			return nil, err
		}
	}
	window, from, to := bounds(p.Window, p.Start, p.End, time.Now())
	from = from.Truncate(rollups.Bucket)
	if t := to.Truncate(rollups.Bucket); t.Before(to) {
		to = t.Add(rollups.Bucket)
	}
	out := ListReplyStats200JSONResponse{Window: window, From: from, To: to, Data: []ReplyStats{}}
	if nonEmpty(p.Source) || nonEmpty(p.IpPool) {
		return out, nil
	}
	f := stats.ReplyFilter{From: from, To: to, Mailboxes: []string{}, SendingDomains: []string{}}
	if p.Class != nil {
		f.Class = string(*p.Class)
	}
	if p.Mailbox != nil {
		f.Mailboxes = append(f.Mailboxes, *p.Mailbox...)
	}
	if p.SendingDomain != nil {
		for _, d := range *p.SendingDomain {
			f.SendingDomains = append(f.SendingDomains, strings.ToLower(d))
		}
	}
	limit := 10
	if p.Limit != nil {
		limit = *p.Limit
	}
	samples := 0
	if p.Samples != nil {
		samples = *p.Samples
	}
	replies, err := stats.Replies(ctx, s.pool, f, limit, samples)
	if err != nil {
		return nil, err
	}
	for _, r := range replies {
		last := r.LastSeen.UTC()
		row := ReplyStats{Code: int(r.Code), Count: int(r.Attempts), LastSeenAt: &last}
		if r.TopMailbox != "" {
			v := mailboxValue(r.TopMailbox)
			row.TopMailbox = &v
		}
		if r.Enhanced != "" {
			row.EnhancedCode = store.Text(r.Enhanced)
		}
		if c := ReplyCategory(r.Category); r.Code >= 400 && c.Valid() {
			row.Category = &c
		}
		if f.Class == stats.Returned {
			n := int(r.DeferredFirst)
			row.DeferredFirst = &n
		}
		if samples > 0 && r.Enhanced != "" {
			list := make([]ReplySampleText, 0, len(r.Samples))
			for _, t := range r.Samples {
				list = append(list, ReplySampleText{Text: t.Text, Count: int(t.Count), LastSeenAt: t.LastSeenAt.Time.UTC()})
			}
			row.Samples = &list
		}
		out.Data = append(out.Data, row)
	}
	return out, nil
}
