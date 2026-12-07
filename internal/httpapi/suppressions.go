package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/afluem/suppression"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/suppressions"
)

// maxOffset is the largest offset a cursor holds, so an offset plus a
// page fits an int32.
const maxOffset = 1 << 30

// page reads the limit and the cursor of a paged list: the offset of its
// first row and the number of rows.
func page(limit *int, cursor *string) (offset, n int, err error) {
	if err := checkLimit(limit); err != nil {
		return 0, 0, err
	}
	if cursor != nil && *cursor != "" {
		b, derr := base64.RawURLEncoding.DecodeString(*cursor)
		v, cerr := strconv.Atoi(string(b))
		if derr != nil || cerr != nil || v < 0 || v > maxOffset {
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
	p, err := suppressions.List(ctx, s.pool, store.Deref(req.Params.Q), reasons, offset, limit)
	if err != nil {
		return nil, err
	}
	out := ListSuppressions200JSONResponse{Total: p.Total, Data: []Suppression{}, Counts: SuppressionCounts{
		HardBounce: p.ByReason[string(SuppressionReasonHardBounce)],
		Complaint:  p.ByReason[string(SuppressionReasonComplaint)],
		Manual:     p.ByReason[string(SuppressionReasonManual)],
	}}
	for _, n := range p.ByReason {
		out.Counts.All += n
	}
	for _, r := range p.Records {
		out.Data = append(out.Data, suppressionOf(r.Record, r.MessageID))
	}
	if end := offset + len(p.Records); end < p.Total {
		out.HasMore, out.NextCursor = true, nextCursor(end)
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
	l, err := suppressions.Get(ctx, s.pool, recipient, time.Now())
	if errors.Is(err, suppressions.ErrNotSuppressed) {
		return nil, notFound(recipient + " is not suppressed")
	}
	if err != nil {
		return nil, err
	}
	out := GetSuppression200JSONResponse{
		Recipient: recipient, Records: []Suppression{},
		Transactional: SuppressionDetailTransactional(l.Transactional), Marketing: SuppressionDetailMarketing(l.Marketing),
	}
	for _, r := range l.Records {
		out.Records = append(out.Records, suppressionOf(r.Record, r.MessageID))
	}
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
	r, err := suppressions.Add(ctx, s.pool, recipient, b.Topic, store.Deref(b.Note), time.Now())
	switch {
	case errors.Is(err, suppressions.ErrAlreadySuppressed):
		return nil, problem{http.StatusConflict, codeAlreadySuppressed, recipient + " already has a record on this topic"}
	case errors.Is(err, suppressions.ErrInvalid):
		return nil, badRequest(err.Error()[len("suppressions: "):])
	case err != nil:
		return nil, err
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
	err = suppressions.Remove(ctx, s.pool, recipient, req.Params.Topic, time.Now())
	if errors.Is(err, suppressions.ErrNoRecord) {
		return nil, notFound("no record for " + recipient + " on " + req.Params.Topic)
	}
	if err != nil {
		return nil, err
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
		out.Evidence = store.Text(r.Source)
	}
	if message.Valid {
		out.MessageId = store.Text(message.String())
	}
	if !r.ExpiresAt.IsZero() {
		e := r.ExpiresAt
		out.ExpiresAt = &e
	}
	return out
}
