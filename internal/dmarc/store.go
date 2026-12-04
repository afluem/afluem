package dmarc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/store"
)

// Store stores the reports about the instance's domains and returns how
// many it stored. A report belongs to the domain of its published policy
// or, when the instance has no such domain, to the first header From
// domain of its records that it has. A report about none of them, or one
// already stored, is skipped.
func Store(ctx context.Context, pool *pgxpool.Pool, reports []Report, now time.Time) (int, error) {
	stored := 0
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		for _, r := range reports {
			d, err := domainOf(ctx, q, r)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			id, err := q.InsertDMARCReport(ctx, store.InsertDMARCReportParams{
				DomainID: d.ID, OrgName: r.OrgName, OrgEmail: r.Email, ReportID: r.ReportID,
				BeginAt: ts(r.Begin), EndAt: ts(r.End), Policy: r.Policy, ReceivedAt: ts(now),
			})
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return fmt.Errorf("dmarc: store the report: %w", err)
			}
			for _, x := range r.Records {
				signatures, err := json.Marshal(nonNil(x.Signatures))
				if err != nil {
					return err
				}
				reasons, err := json.Marshal(nonNil(x.Reasons))
				if err != nil {
					return err
				}
				err = q.InsertDMARCRecord(ctx, store.InsertDMARCRecordParams{
					ReportID: id, SourceIp: x.SourceIP, Count: int32(min(x.Count, 1<<31-1)), //nolint:gosec // G115: capped to int32 just before
					Disposition: x.Disposition, Dkim: x.DKIM, Spf: x.SPF, HeaderFrom: x.HeaderFrom, EnvelopeFrom: x.EnvelopeFrom,
					DkimDomain: x.DKIMDomain, SpfDomain: x.SPFDomain, DkimResult: x.DKIMResult, SpfResult: x.SPFResult,
					DkimSignatures: signatures, OverrideReasons: reasons, AfluemSigned: x.SignedBy(d.Name, d.DkimSelector), ReceiverForwarded: x.ReceiverForwarded(),
					AlignedSignature: x.AlignedSignature(), GoogleDefaultKey: x.GoogleDefaultKey(),
				})
				if err != nil {
					return fmt.Errorf("dmarc: store a record: %w", err)
				}
			}
			stored++
		}
		return nil
	})
	return stored, err
}

func domainOf(ctx context.Context, q *store.Queries, r Report) (store.Domain, error) {
	names := []string{r.Domain}
	seen := map[string]bool{r.Domain: true}
	for _, x := range r.Records {
		if !seen[x.HeaderFrom] {
			seen[x.HeaderFrom] = true
			names = append(names, x.HeaderFrom)
		}
	}
	for _, n := range names {
		d, err := q.GetDomainByName(ctx, n)
		if err == nil {
			return d, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return store.Domain{}, err
		}
	}
	return store.Domain{}, pgx.ErrNoRows
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
