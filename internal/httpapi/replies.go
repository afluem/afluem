package httpapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// replyKey is one row of the reply list.
type replyKey struct {
	code               int32
	enhanced, category string
}

type replyRow struct {
	attempts, deferredFirst int64
	lastSeen                time.Time
	byMailbox               map[string]int64
}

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
	codeFrom, codeTo := int32(200), int32(599)
	if p.Class != nil {
		codeFrom, codeTo = 400, 499
		if *p.Class == ListReplyStatsParamsClassReturned {
			codeFrom, codeTo = 500, 599
		}
	}
	mailboxes, domains := []string{}, []string{}
	if p.Provider != nil {
		mailboxes = append(mailboxes, *p.Provider...)
	}
	if p.SendingDomain != nil {
		for _, d := range *p.SendingDomain {
			domains = append(domains, strings.ToLower(d))
		}
	}
	q := store.New(s.pool)
	groups, err := q.ReplyGroups(ctx, store.ReplyGroupsParams{
		RangeFrom: ts(from), RangeTo: ts(to), CodeFrom: codeFrom, CodeTo: codeTo, Mailboxes: mailboxes, SendingDomains: domains,
	})
	if err != nil {
		return nil, fmt.Errorf("list reply stats: %w", err)
	}
	rows := map[replyKey]*replyRow{}
	for _, g := range groups {
		k := replyKey{g.Code, g.Enhanced, g.Category}
		r := rows[k]
		if r == nil {
			r = &replyRow{byMailbox: map[string]int64{}}
			rows[k] = r
		}
		r.attempts += g.Attempts
		r.deferredFirst += g.DeferredFirst
		r.byMailbox[g.Mailbox] += g.Attempts
		if g.LastSeenAt.Time.After(r.lastSeen) {
			r.lastSeen = g.LastSeenAt.Time
		}
	}
	keys := make([]replyKey, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b replyKey) int {
		if rows[a].attempts != rows[b].attempts {
			if rows[a].attempts > rows[b].attempts {
				return -1
			}
			return 1
		}
		if a.code != b.code {
			return int(a.code - b.code)
		}
		return strings.Compare(a.enhanced, b.enhanced)
	})
	limit := 10
	if p.Limit != nil {
		limit = *p.Limit
	}
	samples := 0
	if p.Samples != nil {
		samples = *p.Samples
	}
	for _, k := range keys[:min(limit, len(keys))] {
		r := rows[k]
		last := r.lastSeen.UTC()
		row := ReplyStats{Code: int(k.code), Count: int(r.attempts), LastSeenAt: &last, TopProvider: topMailbox(r.byMailbox)}
		if k.enhanced != "" {
			row.EnhancedCode = strp(k.enhanced)
		}
		if c := ReplyCategory(k.category); k.code >= 400 && c.Valid() {
			row.Category = &c
		}
		if p.Class != nil && *p.Class == ListReplyStatsParamsClassReturned {
			n := int(r.deferredFirst)
			row.DeferredFirst = &n
		}
		if samples > 0 && k.enhanced != "" {
			texts, err := q.ReplySamples(ctx, store.ReplySamplesParams{
				Code: k.code, Enhanced: k.enhanced, RangeFrom: ts(from), RangeTo: ts(to), RowLimit: int32(samples), //nolint:gosec // G115: samples is at most 5
			})
			if err != nil {
				return nil, fmt.Errorf("list reply stats: samples: %w", err)
			}
			list := make([]ReplySampleText, 0, len(texts))
			for _, t := range texts {
				list = append(list, ReplySampleText{Text: t.Text, Count: int(t.Count), LastSeenAt: t.LastSeenAt.Time.UTC()})
			}
			row.Samples = &list
		}
		out.Data = append(out.Data, row)
	}
	return out, nil
}

// topMailbox returns the mailbox provider with the most attempts, the
// first by id on a tie.
func topMailbox(byMailbox map[string]int64) *DimensionValue {
	var top string
	var most int64
	for id, n := range byMailbox {
		if n > most || n == most && id < top {
			top, most = id, n
		}
	}
	if most == 0 {
		return nil
	}
	v := mailboxValue(top)
	return &v
}
