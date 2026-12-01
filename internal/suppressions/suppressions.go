// Package suppressions keeps the suppression records of the instance in
// PostgreSQL behind the github.com/afluem/suppression List.
package suppressions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/afluem/suppression"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/store"
)

// Tenant is the tenant of every record the instance writes.
const Tenant = "default"

// Tenants are the tenants a check of the instance reads.
var Tenants = []string{Tenant, suppression.Global}

// New returns a List over db, which may be a transaction, so a record is
// written in the same transaction as the event that caused it.
func New(db store.DBTX) *suppression.List {
	l, err := suppression.New(suppression.Config{Store: Store{q: store.New(db)}})
	if err != nil {
		panic(err)
	}
	return l
}

// Store is a suppression.Store over the suppression_records table.
type Store struct {
	q *store.Queries
}

// NewStore returns a Store over db.
func NewStore(db store.DBTX) Store {
	return Store{q: store.New(db)}
}

// Find returns every record of recipient in tenants.
func (s Store) Find(ctx context.Context, recipient string, tenants []string) ([]suppression.Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rows, err := s.q.FindSuppressionRecords(ctx, store.FindSuppressionRecordsParams{Recipient: recipient, Tenants: tenants})
	if err != nil {
		return nil, fmt.Errorf("suppressions: find: %w", err)
	}
	out := make([]suppression.Record, 0, len(rows))
	for _, r := range rows {
		out = append(out, RecordOf(r))
	}
	return out, nil
}

// Get returns the record with key, or an error wrapping
// suppression.ErrNotFound.
func (s Store) Get(ctx context.Context, key suppression.Key) (suppression.Record, error) {
	if err := ctx.Err(); err != nil {
		return suppression.Record{}, err
	}
	r, err := s.q.GetSuppressionRecord(ctx, store.GetSuppressionRecordParams{Tenant: key.Tenant, Recipient: key.Recipient, Topic: key.Topic, Reason: string(key.Reason)})
	if errors.Is(err, pgx.ErrNoRows) {
		return suppression.Record{}, suppression.ErrNotFound
	}
	if err != nil {
		return suppression.Record{}, fmt.Errorf("suppressions: get: %w", err)
	}
	return RecordOf(r), nil
}

// Put stores r if the stored version equals version, 0 meaning absent.
func (s Store) Put(ctx context.Context, r suppression.Record, version uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var n int64
	var err error
	if version == 0 {
		n, err = s.q.InsertSuppressionRecord(ctx, store.InsertSuppressionRecordParams{
			Tenant: r.Tenant, Recipient: r.Recipient, Topic: r.Topic, Reason: string(r.Reason),
			OccurredAt: at(r.OccurredAt), ExpiresAt: at(r.ExpiresAt), RevokedAt: at(r.RevokedAt),
			Source: r.Source, CreatedAt: at(r.CreatedAt), UpdatedAt: at(r.UpdatedAt),
		})
	} else {
		n, err = s.q.UpdateSuppressionRecord(ctx, store.UpdateSuppressionRecordParams{
			Tenant: r.Tenant, Recipient: r.Recipient, Topic: r.Topic, Reason: string(r.Reason),
			OccurredAt: at(r.OccurredAt), ExpiresAt: at(r.ExpiresAt), RevokedAt: at(r.RevokedAt),
			Source: r.Source, CreatedAt: at(r.CreatedAt), UpdatedAt: at(r.UpdatedAt),
			Version: int64(version), //nolint:gosec // G115: versions start at 1 and grow by one per write
		})
	}
	if err != nil {
		return fmt.Errorf("suppressions: put: %w", err)
	}
	if n == 0 {
		return suppression.ErrConflict
	}
	return nil
}

// Delete removes every record of recipient in tenant.
func (s Store) Delete(ctx context.Context, tenant, recipient string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	n, err := s.q.DeleteSuppressionRecords(ctx, store.DeleteSuppressionRecordsParams{Tenant: tenant, Recipient: recipient})
	if err != nil {
		return 0, fmt.Errorf("suppressions: delete: %w", err)
	}
	return int(n), nil
}

func at(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t.UTC().Truncate(time.Millisecond), Valid: !t.IsZero()}
}

func back(t pgtype.Timestamptz) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time.UTC()
}

// RecordOf converts a stored row.
func RecordOf(r store.SuppressionRecord) suppression.Record {
	return suppression.Record{
		Tenant:     r.Tenant,
		Recipient:  r.Recipient,
		Topic:      r.Topic,
		Reason:     suppression.Reason(r.Reason),
		OccurredAt: back(r.OccurredAt),
		ExpiresAt:  back(r.ExpiresAt),
		RevokedAt:  back(r.RevokedAt),
		Source:     r.Source,
		CreatedAt:  back(r.CreatedAt),
		UpdatedAt:  back(r.UpdatedAt),
		Version:    uint64(r.Version), //nolint:gosec // G115: the table checks version > 0
	}
}
