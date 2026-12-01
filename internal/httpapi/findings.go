package httpapi

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/rollups"
	"github.com/afluem/afluem/internal/store"
)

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
	subjectProvider   = "provider"
	subjectIP         = "ip"
)

// ListFindings answers what needs an operator now, computed from the
// connections, their latest checks and account health, the paused send
// connections and the last hour of rollups. Failing findings come first,
// then warnings, the oldest first within each.
func (s Server) ListFindings(ctx context.Context, _ ListFindingsRequestObject) (ListFindingsResponseObject, error) {
	q := store.New(s.pool)
	now := time.Now().UTC()
	var out []Finding

	setups, err := q.ListConnectedProviderSetups(ctx)
	if err != nil {
		return nil, fmt.Errorf("findings: connections: %w", err)
	}
	ids := make([]pgtype.UUID, 0, len(setups))
	name := map[pgtype.UUID]string{}
	for _, st := range setups {
		ids = append(ids, st.ID)
		name[st.ID] = "Amazon SES " + deref(st.AccountID)
	}
	failing, err := q.FailingChecksSince(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("findings: checks: %w", err)
	}
	for _, f := range failing {
		out = append(out, connectionFinding(f.ConnectionID, "", name[f.ConnectionID], FindingSeverityFail, "connection_access_failed",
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
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], FindingSeverityFail, "account_sending_disabled",
				subject+" has sending disabled",
				"Amazon SES does not send from this account in this region; every message sent through it is refused.", at))
		}
		switch strings.ToUpper(h.EnforcementStatus) {
		case "SHUTDOWN":
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], FindingSeverityFail, "account_enforcement",
				subject+" is shut down by Amazon SES",
				"Amazon SES stopped the account from sending after a review of its bounce or complaint rate.", at))
		case "PROBATION":
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], FindingSeverityWarn, "account_enforcement",
				subject+" is on probation with Amazon SES",
				"Amazon SES is reviewing the account; it can stop its sending if the bounce or complaint rate stays high.", at))
		}
		if b := deref(h.BounceRate); b >= bounceReviewWarn {
			out = append(out, connectionFinding(h.ConnectionID, h.Region+"_bounce", name[h.ConnectionID], FindingSeverityWarn, "account_rate_near_review",
				fmt.Sprintf("%s bounce rate is %.1f%%", subject, b*100),
				"Amazon SES reviews an account at a 5% bounce rate over the last 24 hours.", at))
		}
		if c := deref(h.ComplaintRate); c >= complaintReviewWarn {
			out = append(out, connectionFinding(h.ConnectionID, h.Region+"_complaint", name[h.ConnectionID], FindingSeverityWarn, "account_rate_near_review",
				fmt.Sprintf("%s complaint rate is %.2f%%", subject, c*100),
				"Amazon SES reviews an account at a 0.1% complaint rate over the last 24 hours.", at))
		}
		if !h.Production {
			out = append(out, connectionFinding(h.ConnectionID, h.Region, name[h.ConnectionID], FindingSeverityWarn, "account_sandbox",
				subject+" is in the Amazon SES sandbox",
				"In the sandbox, Amazon SES delivers only to verified addresses and limits the daily volume.", at))
		}
	}

	sending, err := q.ListSendConnections(ctx)
	if err != nil {
		return nil, fmt.Errorf("findings: send connections: %w", err)
	}
	for _, c := range sending {
		if !c.SendPausedAt.Valid {
			continue
		}
		label := cmp.Or(name[c.ID], "SMTP relay "+deref(c.SmtpHost))
		out = append(out, connectionFinding(c.ID, "", label, FindingSeverityFail, "send_paused",
			"Sending through "+label+" is paused",
			cmp.Or(deref(c.SendPausedReason), "The bounce or complaint rate went above its limit.")+" Messages wait in the outbox until a person resumes the connection.",
			c.SendPausedAt.Time))
	}

	drift, err := q.ListIPDrift(ctx)
	if err != nil {
		return nil, fmt.Errorf("findings: addresses: %w", err)
	}
	for _, d := range drift {
		severity, title := FindingSeverityWarn, d.Address+" is an Elastic IP no sending address records"
		switch d.Kind {
		case ips.DriftMissing:
			severity, title = FindingSeverityFail, d.Address+" is gone from Amazon EC2"
		case ips.DriftAssociationLost:
			severity, title = FindingSeverityFail, d.Address+" is not associated with its private address"
		case ips.DriftOrphanPrivate:
			title = d.Address + " is a private address no sending address uses"
		}
		out = append(out, Finding{
			Id: "fnd_ip_" + d.Kind + "_" + d.Address, Severity: severity, Code: "ip_" + d.Kind, Title: title, Detail: d.Detail,
			Subject: FindingSubject{Type: subjectIP, Id: d.Address, Name: d.Address}, Since: d.Since.Time.UTC(),
		})
	}

	deferring, err := s.deferringMailboxes(ctx, q, now)
	if err != nil {
		return nil, err
	}
	out = append(out, deferring...)

	slices.SortStableFunc(out, func(a, b Finding) int {
		if a.Severity != b.Severity {
			if a.Severity == FindingSeverityFail {
				return -1
			}
			return 1
		}
		return cmp.Or(a.Since.Compare(b.Since), strings.Compare(a.Id, b.Id))
	})
	if out == nil {
		out = []Finding{}
	}
	return ListFindings200JSONResponse{Data: out}, nil
}

// deferringMailboxes finds the mailbox providers that deferred at least
// deferringShare of what was sent to them in the last hour.
func (s Server) deferringMailboxes(ctx context.Context, q *store.Queries, now time.Time) ([]Finding, error) {
	from := now.Add(-time.Hour).Truncate(rollups.Bucket)
	rows, err := q.RollupGroups(ctx, store.RollupGroupsParams{
		SlotSeconds: rollups.Bucket.Seconds(), RangeFrom: ts(from), RangeTo: ts(now.Add(time.Second)), Mailboxes: []string{}, SendingDomains: []string{},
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
		mb := mailboxValue(id)
		out = append(out, Finding{
			Id: "fnd_mailbox_" + id, Severity: FindingSeverityWarn, Code: "mailbox_deferring",
			Title:   fmt.Sprintf("%s deferred %.0f%% of the last hour's mail", mb.Label, 100*float64(t.deferred)/float64(t.sent)),
			Detail:  fmt.Sprintf("%d deferrals for %d messages sent to %s in the last hour; its mail waits and is retried. Queues shows the replies.", t.deferred, t.sent, mb.Label),
			Subject: FindingSubject{Type: subjectProvider, Id: id, Name: mb.Label},
			Since:   t.since,
		})
	}
	return out, nil
}

func connectionFinding(id pgtype.UUID, part, name string, severity FindingSeverity, code, title, detail string, since time.Time) Finding {
	return Finding{
		Id: strings.TrimSuffix("fnd_"+code+"_"+id.String()+"_"+part, "_"), Severity: severity, Code: code, Title: title, Detail: detail,
		Subject: FindingSubject{Type: subjectConnection, Id: id.String(), Name: name},
		Since:   since.UTC(),
	}
}
