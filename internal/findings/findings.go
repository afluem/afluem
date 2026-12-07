// Package findings computes what needs an operator now, for
// GET /v1/findings and the list_findings MCP tool.
package findings

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/nodes"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

// Severity is how urgent a finding is.
type Severity string

// The severities, the most urgent first.
const (
	Fail Severity = "fail"
	Warn Severity = "warn"
)

// Subject is what a finding is about.
type Subject struct {
	Type, ID, Name string
}

// Finding is one thing that needs an operator.
type Finding struct {
	ID          string
	Severity    Severity
	Code        string
	Title       string
	Detail      string
	Subject     Subject
	FirstSeenAt time.Time
}

func mailbox(id string) delivery.Mailbox {
	for _, m := range delivery.Mailboxes {
		if m.ID == id {
			return m
		}
	}
	return delivery.OtherMailbox
}

// Thresholds of the findings. The account rates warn at 80% of the
// levels at which Amazon SES reviews an account (5% bounces, 0.1%
// complaints); a mailbox provider warns when it defers a tenth of what
// was sent to it in the last hour, from 100 messages.
const (
	bounceReviewWarn    = 0.04
	complaintReviewWarn = 0.0008
	deferringShare      = 0.10
	deferringMinSent    = 100
)

// Subject types of the findings the server makes; the contract keeps the
// list open.
const (
	subjectConnection = "connection"
	subjectMailbox    = "mailbox"
	subjectIP         = "ip"
	subjectPool       = "pool"
)

// List answers what needs an operator at now, computed from the
// connections, their latest checks and account health, the sending
// addresses, the pools and the last hour of rollups. Failing findings
// come first, then warnings, the oldest first within each.
func List(ctx context.Context, db store.DBTX, now time.Time) ([]Finding, error) {
	q := store.New(db)
	now = now.UTC()
	var out []Finding

	setups, err := q.ListConnectedProviderSetups(ctx)
	if err != nil {
		return nil, fmt.Errorf("findings: connections: %w", err)
	}
	ids := make([]pgtype.UUID, 0, len(setups))
	name := map[pgtype.UUID]string{}
	for _, st := range setups {
		ids = append(ids, st.ID)
		name[st.ID] = "Amazon SES " + store.Deref(st.AccountID)
	}
	failing, err := q.FailingChecksSince(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("findings: checks: %w", err)
	}
	for _, f := range failing {
		out = append(out, connectionFinding(f.ConnectionID, "", name[f.ConnectionID], Fail, "connection_access_failed",
			name[f.ConnectionID]+" access check fails",
			"The latest permission check of the connection failed; events or account health it needs may not be read. Verify now shows which check.",
			f.Since.Time))
	}
	health, err := q.ListProviderRegionHealth(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("findings: health: %w", err)
	}
	for _, h := range health {
		subject := name[h.ConnectionID] + " " + h.Region
		at := h.CheckedAt.Time
		if !h.SendingEnabled {
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], Fail, "account_sending_disabled",
				subject+" has sending disabled",
				"Amazon SES does not send from this account in this region; every message sent through it is refused.", at))
		}
		switch strings.ToUpper(h.EnforcementStatus) {
		case "SHUTDOWN":
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], Fail, "account_enforcement",
				subject+" is shut down by Amazon SES",
				"Amazon SES stopped the account from sending after a review of its bounce or complaint rate.", at))
		case "PROBATION":
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], Warn, "account_enforcement",
				subject+" is on probation with Amazon SES",
				"Amazon SES is reviewing the account; it can stop its sending if the bounce or complaint rate stays high.", at))
		}
		if b := store.Deref(h.BounceRate); b >= bounceReviewWarn {
			out = append(out, connectionFinding(h.ConnectionID, h.Region+"_bounce", name[h.ConnectionID], Warn, "account_rate_near_review",
				fmt.Sprintf("%s bounce rate is %.1f%%", subject, b*100),
				"Amazon SES reviews an account at a 5% bounce rate over the last 24 hours.", at))
		}
		if c := store.Deref(h.ComplaintRate); c >= complaintReviewWarn {
			out = append(out, connectionFinding(h.ConnectionID, h.Region+"_complaint", name[h.ConnectionID], Warn, "account_rate_near_review",
				fmt.Sprintf("%s complaint rate is %.2f%%", subject, c*100),
				"Amazon SES reviews an account at a 0.1% complaint rate over the last 24 hours.", at))
		}
		if !h.Production {
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], Warn, "account_sandbox",
				subject+" is in the Amazon SES sandbox",
				"In the sandbox, Amazon SES delivers only to verified addresses and limits the daily volume.", at))
		}
	}

	drift, err := q.ListIPDrift(ctx)
	if err != nil {
		return nil, fmt.Errorf("findings: addresses: %w", err)
	}
	for _, d := range drift {
		severity, title := Warn, d.Address+" is an Elastic IP no sending address records"
		switch d.Kind {
		case ips.DriftMissing:
			severity, title = Fail, d.Address+" is gone from Amazon EC2"
		case ips.DriftAssociationLost:
			severity, title = Fail, d.Address+" is not associated with its private address"
		case ips.DriftOrphanPrivate:
			title = d.Address + " is a private address no sending address uses"
		}
		out = append(out, Finding{
			ID: "fnd_ip_" + d.Kind + "_" + d.Address, Severity: severity, Code: "ip_" + d.Kind, Title: title, Detail: d.Detail,
			Subject: Subject{Type: subjectIP, ID: d.Address, Name: d.Address}, FirstSeenAt: d.Since.Time.UTC(),
		})
	}

	orphans, err := q.PoolsWithoutSender(ctx, nodes.Stale.Seconds())
	if err != nil {
		return nil, fmt.Errorf("findings: pools: %w", err)
	}
	for _, p := range orphans {
		since := now
		if p.LastSeen.Valid {
			since = p.LastSeen.Time.UTC()
		}
		out = append(out, Finding{
			ID: "fnd_pool_without_sender_" + p.Name, Severity: Fail, Code: "pool_without_sender",
			Title:   "No delivery node sends for the pool " + p.Name,
			Detail:  "Messages wait in the queue of " + p.Name + " and no live delivery node owns one of its ready addresses; they are returned once they are older than AFLUEM_SEND_GIVE_UP_AFTER. Start the delivery node of its addresses, or move a ready address into the pool.",
			Subject: Subject{Type: subjectPool, ID: p.Name, Name: p.Name}, FirstSeenAt: since,
		})
	}

	deferring, err := deferringMailboxes(ctx, q, now)
	if err != nil {
		return nil, err
	}
	out = append(out, deferring...)

	slices.SortStableFunc(out, func(a, b Finding) int {
		if a.Severity != b.Severity {
			if a.Severity == Fail {
				return -1
			}
			return 1
		}
		return cmp.Or(a.FirstSeenAt.Compare(b.FirstSeenAt), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

// deferringMailboxes finds the mailbox providers that deferred at least
// deferringShare of what was sent to them in the last hour.
func deferringMailboxes(ctx context.Context, q *store.Queries, now time.Time) ([]Finding, error) {
	from := now.Add(-time.Hour).Truncate(rollups.Bucket)
	rows, err := q.RollupGroups(ctx, store.RollupGroupsParams{
		SlotSeconds: rollups.Bucket.Seconds(), RangeFrom: store.Time(from), RangeTo: store.Time(now.Add(time.Second)), Mailboxes: []string{}, SendingDomains: []string{},
	})
	if err != nil {
		return nil, fmt.Errorf("findings: deferrals: %w", err)
	}
	type tally struct {
		sent, deferred int64
		since          time.Time
	}
	by := map[string]*tally{}
	for _, r := range rows {
		t := by[r.Mailbox]
		if t == nil {
			t = &tally{}
			by[r.Mailbox] = t
		}
		t.sent += r.Sent
		t.deferred += r.Deferred
		if r.Deferred > 0 && (t.since.IsZero() || r.Slot.Time.Before(t.since)) {
			t.since = r.Slot.Time
		}
	}
	var out []Finding
	for id, t := range by {
		if t.sent < deferringMinSent || float64(t.deferred) < deferringShare*float64(t.sent) {
			continue
		}
		mb := mailbox(id)
		out = append(out, Finding{
			ID: "fnd_mailbox_" + id, Severity: Warn, Code: "mailbox_deferring",
			Title:       fmt.Sprintf("%s deferred %.0f%% of the last hour's mail", mb.Label, 100*float64(t.deferred)/float64(t.sent)),
			Detail:      fmt.Sprintf("%d deferrals for %d messages sent to %s in the last hour; its mail waits and is retried. Queues shows the replies.", t.deferred, t.sent, mb.Label),
			Subject:     Subject{Type: subjectMailbox, ID: id, Name: mb.Label},
			FirstSeenAt: t.since,
		})
	}
	return out, nil
}

func connectionFinding(id pgtype.UUID, part, name string, severity Severity, code, title, detail string, since time.Time) Finding {
	return Finding{
		ID: strings.TrimSuffix("fnd_"+code+"_"+id.String()+"_"+part, "_"), Severity: severity, Code: code, Title: title, Detail: detail,
		Subject:     Subject{Type: subjectConnection, ID: id.String(), Name: name},
		FirstSeenAt: since.UTC(),
	}
}
