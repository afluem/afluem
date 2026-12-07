package stats

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/store"
)

// Classes of replies.
const (
	Deferred = "deferred"
	Returned = "returned"
)

// ReplyFilter selects the replies of a list: given in [From, To), of a
// class (any when empty), to one of Mailboxes and of one of
// SendingDomains (any when empty).
type ReplyFilter struct {
	From, To       time.Time
	Class          string
	Mailboxes      []string
	SendingDomains []string
}

// Reply is one reply receiving servers gave: its code, enhanced code and
// category, how often, how often a returned message was deferred first,
// when it was last seen and the mailbox that gave it most.
type Reply struct {
	Code               int32
	Enhanced, Category string
	Attempts           int64
	DeferredFirst      int64
	LastSeen           time.Time
	TopMailbox         string
	Samples            []store.ReplySamplesRow
}

type replyKey struct {
	code               int32
	enhanced, category string
}

// Replies answers the limit most frequent replies that match f, from the
// reply rollups, each with up to samples texts when it has an enhanced
// code.
func Replies(ctx context.Context, db store.DBTX, f ReplyFilter, limit, samples int) ([]Reply, error) {
	codeFrom, codeTo := int32(200), int32(599)
	switch f.Class {
	case Deferred:
		codeFrom, codeTo = 400, 499
	case Returned:
		codeFrom, codeTo = 500, 599
	}
	q := store.New(db)
	groups, err := q.ReplyGroups(ctx, store.ReplyGroupsParams{
		RangeFrom: store.Time(f.From), RangeTo: store.Time(f.To), CodeFrom: codeFrom, CodeTo: codeTo, Mailboxes: f.Mailboxes, SendingDomains: f.SendingDomains,
	})
	if err != nil {
		return nil, fmt.Errorf("stats: replies: %w", err)
	}
	rows := map[replyKey]*Reply{}
	byMailbox := map[replyKey]map[string]int64{}
	for _, g := range groups {
		k := replyKey{g.Code, g.Enhanced, g.Category}
		r := rows[k]
		if r == nil {
			r = &Reply{Code: g.Code, Enhanced: g.Enhanced, Category: g.Category}
			rows[k] = r
			byMailbox[k] = map[string]int64{}
		}
		r.Attempts += g.Attempts
		r.DeferredFirst += g.DeferredFirst
		byMailbox[k][g.Mailbox] += g.Attempts
		if g.LastSeenAt.Time.After(r.LastSeen) {
			r.LastSeen = g.LastSeenAt.Time
		}
	}
	keys := make([]replyKey, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b replyKey) int {
		return cmp.Or(cmp.Compare(rows[b].Attempts, rows[a].Attempts), cmp.Compare(a.code, b.code), strings.Compare(a.enhanced, b.enhanced))
	})
	out := make([]Reply, 0, min(limit, len(keys)))
	for _, k := range keys[:min(limit, len(keys))] {
		r := rows[k]
		r.TopMailbox = top(byMailbox[k])
		if samples > 0 && k.enhanced != "" {
			if r.Samples, err = q.ReplySamples(ctx, store.ReplySamplesParams{
				Code: k.code, Enhanced: k.enhanced, RangeFrom: store.Time(f.From), RangeTo: store.Time(f.To), RowLimit: int32(samples), //nolint:gosec // G115: callers ask at most 5 samples
			}); err != nil {
				return nil, fmt.Errorf("stats: reply samples: %w", err)
			}
		}
		out = append(out, *r)
	}
	return out, nil
}

// top returns the mailbox with the most attempts, the first by id on a
// tie, or "" without attempts.
func top(byMailbox map[string]int64) string {
	var id string
	var most int64
	for m, n := range byMailbox {
		if n > most || n == most && m < id {
			id, most = m, n
		}
	}
	return id
}
