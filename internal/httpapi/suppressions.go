package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/suppression"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

// page reads the limit and the cursor of a paged list: the offset of its
// first row and the number of rows.
func page(limit *int, cursor *string) (offset, n int, err error) {
	if err := checkLimit(limit); err != nil {
		return 0, 0, err
	}
	if cursor != nil && *cursor != "" {
		b, derr := base64.RawURLEncoding.DecodeString(*cursor)
		v, cerr := strconv.Atoi(string(b))
		if derr != nil || cerr != nil || v < 0 {
			return 0, 0, badRequest("cursor is not a next_cursor of this list")
		}
		offset = v
	}
	n = 25
	if limit != nil {
		n = *limit
	}
	return offset, n, nil
}

func nextCursor(offset int) *string {
	c := base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
	return &c
}

// ListSuppressions answers the active records, the most recent first.
func (s Server) ListSuppressions(ctx context.Context, req ListSuppressionsRequestObject) (ListSuppressionsResponseObject, error) {
	if err := checkEnums(req.Params.Reason, msgReason); err != nil {
		return nil, err
	}
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	reasons := []string{}
	if req.Params.Reason != nil {
		for _, r := range *req.Params.Reason {
			reasons = append(reasons, string(r))
		}
	}
	q := store.New(s.pool)
	search := strings.TrimSpace(deref(req.Params.Q))
	total, err := q.CountActiveSuppressionRecords(ctx, store.CountActiveSuppressionRecordsParams{Tenants: suppressions.Tenants, Q: search, Reasons: reasons})
	if err != nil {
		return nil, fmt.Errorf("count suppressions: %w", err)
	}
	rows, err := q.ListActiveSuppressionRecords(ctx, store.ListActiveSuppressionRecordsParams{
		Tenants: suppressions.Tenants, Q: search, Reasons: reasons,
		RowLimit: int32(limit), RowOffset: int32(min(offset, int(total))), //nolint:gosec // G115: limit is at most 100 and offset at most the count
	})
	if err != nil {
		return nil, fmt.Errorf("list suppressions: %w", err)
	}
	counts, err := suppressionCounts(ctx, q, search)
	if err != nil {
		return nil, err
	}
	out := ListSuppressions200JSONResponse{Total: int(total), Data: []Suppression{}, Counts: counts}
	for _, r := range rows {
		out.Data = append(out.Data, suppressionOf(suppressions.RecordOf(r), r.MessageID))
	}
	if end := offset + len(rows); end < int(total) {
		out.HasMore, out.NextCursor = true, nextCursor(end)
	}
	return out, nil
}

// suppressionCounts counts the active records that match search by
// reason, whatever the reason filter, so each choice of the filter shows
// what it would list.
func suppressionCounts(ctx context.Context, q *store.Queries, search string) (SuppressionCounts, error) {
	rows, err := q.CountActiveSuppressionRecordsByReason(ctx, store.CountActiveSuppressionRecordsByReasonParams{Tenants: suppressions.Tenants, Q: search})
	if err != nil {
		return SuppressionCounts{}, fmt.Errorf("count suppressions by reason: %w", err)
	}
	var out SuppressionCounts
	for _, r := range rows {
		n := int(r.Records)
		out.All += n
		switch SuppressionReason(r.Reason) {
		case SuppressionReasonHardBounce:
			out.HardBounce = n
		case SuppressionReasonSoftBounce:
			out.SoftBounce = n
		case SuppressionReasonComplaint:
			out.Complaint = n
		case SuppressionReasonUnsubscribe:
			out.Unsubscribe = n
		case SuppressionReasonManual:
			out.Manual = n
		}
	}
	return out, nil
}

// GetSuppression answers the active records of an address and whether a
// transactional and a marketing message to it would be sent now.
func (s Server) GetSuppression(ctx context.Context, req GetSuppressionRequestObject) (GetSuppressionResponseObject, error) {
	recipient, err := suppression.Normalize(req.Recipient)
	if err != nil {
		return nil, notFound(req.Recipient + " is not suppressed")
	}
	list := suppressions.New(s.pool)
	rows, err := store.New(s.pool).FindSuppressionRecords(ctx, store.FindSuppressionRecordsParams{Recipient: recipient, Tenants: []string{suppressions.Tenant}})
	if err != nil {
		return nil, fmt.Errorf("get suppression: %w", err)
	}
	if len(rows) == 0 {
		return nil, notFound(recipient + " is not suppressed")
	}
	out := GetSuppression200JSONResponse{Recipient: recipient, Records: []Suppression{}}
	now := time.Now()
	for _, row := range rows {
		if r := suppressions.RecordOf(row); r.Active(now) {
			out.Records = append(out.Records, suppressionOf(r, row.MessageID))
		}
	}
	transactional, err := list.Check(ctx, suppression.Request{Tenant: suppressions.Tenant, Recipient: recipient, Transactional: true})
	if err != nil {
		return nil, fmt.Errorf("check transactional: %w", err)
	}
	marketing, err := list.Check(ctx, suppression.Request{Tenant: suppressions.Tenant, Recipient: recipient})
	if err != nil {
		return nil, fmt.Errorf("check marketing: %w", err)
	}
	out.Transactional = SuppressionDetailTransactional(transactional.Status)
	out.Marketing = SuppressionDetailMarketing(marketing.Status)
	return out, nil
}

// AddSuppression adds a manual record for an address and topic, or
// answers 409 while an active record holds that address and topic.
func (s Server) AddSuppression(ctx context.Context, req AddSuppressionRequestObject) (AddSuppressionResponseObject, error) {
	b := req.Body
	if b == nil || strings.TrimSpace(string(b.Recipient)) == "" {
		return nil, badRequest("recipient and topic are required")
	}
	recipient, err := suppression.Normalize(string(b.Recipient))
	if err != nil {
		return nil, badRequest("recipient must be an email address")
	}
	topic := strings.TrimSpace(b.Topic)
	if topic == "" {
		topic = suppression.AllMail
	}
	list := suppressions.New(s.pool)
	all, err := list.Records(ctx, suppressions.Tenant, recipient)
	if err != nil {
		return nil, fmt.Errorf("add suppression: %w", err)
	}
	now := time.Now()
	for _, r := range all {
		if r.Topic == topic && r.Active(now) {
			return nil, problem{http.StatusConflict, recipient + " already has a record on this topic"}
		}
	}
	r, err := list.Suppress(ctx, suppression.Record{
		Tenant:    suppressions.Tenant,
		Recipient: recipient,
		Topic:     topic,
		Reason:    suppression.ReasonManual,
		Source:    strings.TrimSpace(deref(b.Note)),
	})
	if errors.Is(err, suppression.ErrInvalidRecord) || errors.Is(err, suppression.ErrInvalidScope) {
		return nil, badRequest("topic must be *, *marketing or a topic name, and the note printable text")
	}
	if err != nil {
		return nil, fmt.Errorf("add suppression: %w", err)
	}
	return AddSuppression201JSONResponse(suppressionOf(r, pgtype.UUID{})), nil
}

// RemoveSuppression revokes the active records of an address on a topic.
// The records stay as evidence, so a replayed event older than the
// removal does not suppress the address again.
func (s Server) RemoveSuppression(ctx context.Context, req RemoveSuppressionRequestObject) (RemoveSuppressionResponseObject, error) {
	recipient, err := suppression.Normalize(req.Recipient)
	if err != nil {
		return nil, notFound("no record for " + req.Recipient + " on " + req.Params.Topic)
	}
	list := suppressions.New(s.pool)
	all, err := list.Records(ctx, suppressions.Tenant, recipient)
	if err != nil {
		return nil, fmt.Errorf("remove suppression: %w", err)
	}
	removed := 0
	now := time.Now()
	for _, r := range all {
		if r.Topic != req.Params.Topic || !r.Active(now) {
			continue
		}
		if _, err := list.Revoke(ctx, r.Key()); err != nil {
			return nil, fmt.Errorf("remove suppression: %w", err)
		}
		removed++
	}
	if removed == 0 {
		return nil, notFound("no record for " + recipient + " on " + req.Params.Topic)
	}
	return RemoveSuppression204Response{}, nil
}

func suppressionOf(r suppression.Record, message pgtype.UUID) Suppression {
	out := Suppression{
		Recipient:  r.Recipient,
		Topic:      r.Topic,
		Reason:     SuppressionReason(r.Reason),
		OccurredAt: r.OccurredAt,
		CreatedAt:  r.CreatedAt,
	}
	if r.Source != "" {
		out.Evidence = strp(r.Source)
	}
	if message.Valid {
		out.MessageId = strp(message.String())
	}
	if !r.ExpiresAt.IsZero() {
		e := r.ExpiresAt
		out.ExpiresAt = &e
	}
	return out
}
