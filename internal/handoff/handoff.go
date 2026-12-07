// Package handoff is port.Inbound over PostgreSQL: it finds the message
// a return path names and stores what the inbound listener of a delivery
// node takes, the asynchronous bounces and complaints about the
// instance's mail through the ingest path, and the DMARC and TLS reports.
package handoff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/dmarc"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/port"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/tlsrpt"
)

// Store stores what the inbound listener takes.
type Store struct {
	Pool *pgxpool.Pool
	// Hostname is AFLUEM_HOSTNAME, whose inbound the TLS reports are
	// about.
	Hostname string
	Now      func() time.Time
}

var _ port.Inbound = (*Store)(nil)

// Sent is the message the instance sent from domain with queue id id.
func (s *Store) Sent(ctx context.Context, id uuid.UUID, domain string) (port.Sent, bool, error) {
	q := store.New(s.Pool)
	var m store.Message
	var err error
	if id.Version() == 7 {
		m, err = q.GetLocalMessageByID(ctx, pgtype.UUID{Bytes: id, Valid: true})
	} else {
		m, err = q.GetLocalMessage(ctx, id.String())
	}
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !strings.EqualFold(store.Deref(m.SendingDomain), domain)) {
		return port.Sent{}, false, nil
	}
	if err != nil {
		return port.Sent{}, false, fmt.Errorf("handoff: message: %w", err)
	}
	return port.Sent{
		ConnectionID: m.ConnectionID.Bytes, ProviderMessageID: m.ProviderMessageID, Recipient: m.Recipient,
		SendingDomain: store.Deref(m.SendingDomain), From: store.Deref(m.FromAddress),
	}, true, nil
}

func (s *Store) event(ctx context.Context, e delivery.Event) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		_, err := ingest.StoreIn(ctx, tx, e)
		return err
	})
}

// Bounce stores an asynchronous bounce of m.
func (s *Store) Bounce(ctx context.Context, m port.Sent, reply delivery.Reply, class delivery.Classification) error {
	id := m.ProviderMessageID
	return s.event(ctx, delivery.Event{
		Key: "dsn:" + id, Source: queue.Source, ConnectionID: m.ConnectionID.String(), At: s.Now(),
		ProviderMessageID: id, MessageID: id, Recipient: m.Recipient, Type: delivery.TypeBounced,
		Reply: reply, Classification: class, Identity: m.SendingDomain,
		Mail: delivery.Mail{From: m.From},
	})
}

// Complaint stores a feedback loop complaint about m.
func (s *Store) Complaint(ctx context.Context, m port.Sent, feedbackType string) error {
	id := m.ProviderMessageID
	return s.event(ctx, delivery.Event{
		Key: "fbl:" + id, Source: queue.Source, ConnectionID: m.ConnectionID.String(), At: s.Now(),
		ProviderMessageID: id, MessageID: id, Recipient: m.Recipient, Type: delivery.TypeComplained,
		FeedbackType: feedbackType, Identity: m.SendingDomain,
		Mail: delivery.Mail{From: m.From},
	})
}

// DMARCReports stores the DMARC reports in raw about the instance's
// domains.
func (s *Store) DMARCReports(ctx context.Context, raw []byte) (int, int, error) {
	reports, err := dmarc.Parse(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %w", port.ErrUnreadable, err)
	}
	n, err := dmarc.Store(ctx, s.Pool, reports, s.Now())
	return n, len(reports), err
}

// TLSReports stores the TLS reports in raw about the instance's inbound.
func (s *Store) TLSReports(ctx context.Context, raw []byte) (int, int, error) {
	reports, err := tlsrpt.Parse(bytes.NewReader(raw))
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %w", port.ErrUnreadable, err)
	}
	n, err := tlsrpt.Store(ctx, s.Pool, s.Hostname, domains.Known(s.Pool), reports, s.Now())
	return n, len(reports), err
}
