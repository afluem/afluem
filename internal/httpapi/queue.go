package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/queue"
)

// queueAges are the age buckets of the queue, by waiting time.
var queueAges = []QueueAgeBucket{
	{Label: "5m", MinSeconds: 0, MaxSeconds: new(300)},
	{Label: "10m", MinSeconds: 300, MaxSeconds: new(600)},
	{Label: "20m", MinSeconds: 600, MaxSeconds: new(1200)},
	{Label: "40m", MinSeconds: 1200, MaxSeconds: new(2400)},
	{Label: "80m", MinSeconds: 2400, MaxSeconds: new(4800)},
	{Label: "160m", MinSeconds: 4800, MaxSeconds: new(9600)},
	{Label: "320m", MinSeconds: 9600, MaxSeconds: new(19200)},
	{Label: "640m+", MinSeconds: 19200},
}

// GetStatsQueue answers what waits now: messages a provider connection
// deferred, which the provider retries, and mta_queue rows the instance
// has not delivered yet. Expiring counts only mta_queue, whose lifetime is the
// instance's own; a provider's retry lifetime is its own and not known
// here.
func (s Server) GetStatsQueue(ctx context.Context, req GetStatsQueueRequestObject) (GetStatsQueueResponseObject, error) {
	p := req.Params
	now := time.Now().UTC()
	out := GetStatsQueue200JSONResponse{ComputedAt: now, AgeBuckets: queueAges, Mailboxes: []QueueMailboxRow{}}
	if nonEmpty(p.Source) || nonEmpty(p.IpPool) {
		return out, nil
	}
	bounds := make([]time.Duration, 0, len(queueAges)-1)
	for _, b := range queueAges[1:] {
		bounds = append(bounds, time.Duration(b.MinSeconds)*time.Second)
	}
	domains := []string{}
	if p.SendingDomain != nil {
		for _, d := range *p.SendingDomain {
			domains = append(domains, strings.ToLower(d))
		}
	}
	var mailboxes []string
	if p.Mailbox != nil {
		mailboxes = *p.Mailbox
	}
	w, err := queue.Waiting(ctx, s.pool, queue.WaitQuery{Now: now, AgeBounds: bounds, GiveUpAfter: s.giveUp, SendingDomains: domains, Mailboxes: mailboxes})
	if err != nil {
		return nil, err
	}
	out.Total, out.Expiring24h, out.Retrying, out.NeverAttempted = w.Total, w.Expiring24h, w.Retrying, w.NeverAttempted
	if !w.Oldest.IsZero() {
		out.OldestSeconds = int(now.Sub(w.Oldest).Seconds())
	}
	for _, m := range w.Mailboxes {
		row := QueueMailboxRow{Mailbox: mailboxValue(m.Mailbox), Total: m.Total, Counts: m.Counts, RatePerMinute: float32(m.RatePerMinute)}
		if !m.PausedAt.IsZero() {
			row.PausedAt = &m.PausedAt
		}
		out.Mailboxes = append(out.Mailboxes, row)
	}
	return out, nil
}

// queueMailbox resolves a mailbox of the queue, such as gmail, or other.
func queueMailbox(id string) (DimensionValue, error) {
	if id == delivery.OtherMailbox.ID {
		return mailboxValue(id), nil
	}
	for _, m := range delivery.Mailboxes {
		if m.ID == id {
			return mailboxValue(id), nil
		}
	}
	return DimensionValue{}, notFound("no mailbox " + id)
}

// RetryQueue moves the next attempt of every message the instance
// delivers itself and that waits for the mailbox after a deferral to
// now.
func (s Server) RetryQueue(ctx context.Context, req RetryQueueRequestObject) (RetryQueueResponseObject, error) {
	mailbox, err := queueMailbox(req.Mailbox)
	if err != nil {
		return nil, err
	}
	n, err := queue.Retry(ctx, s.pool, req.Mailbox)
	if errors.Is(err, queue.ErrPaused) {
		return nil, problem{http.StatusConflict, codeQueuePaused, mailbox.Label + " is paused; resume it to retry its mail"}
	}
	if err != nil {
		return nil, err
	}
	return RetryQueue200JSONResponse{Mailbox: mailbox, Retried: int(n)}, nil
}

// PauseQueue holds the instance's delivery to the mailbox; pausing a
// paused one keeps when it was paused.
func (s Server) PauseQueue(ctx context.Context, req PauseQueueRequestObject) (PauseQueueResponseObject, error) {
	mailbox, err := queueMailbox(req.Mailbox)
	if err != nil {
		return nil, err
	}
	at, err := queue.Pause(ctx, s.pool, req.Mailbox, time.Now())
	if err != nil {
		return nil, err
	}
	return PauseQueue200JSONResponse{Mailbox: mailbox, PausedAt: &at}, nil
}

// ResumeQueue delivers to the mailbox again.
func (s Server) ResumeQueue(ctx context.Context, req ResumeQueueRequestObject) (ResumeQueueResponseObject, error) {
	mailbox, err := queueMailbox(req.Mailbox)
	if err != nil {
		return nil, err
	}
	if err := queue.Resume(ctx, s.pool, req.Mailbox); err != nil {
		return nil, err
	}
	return ResumeQueue200JSONResponse{Mailbox: mailbox}, nil
}
