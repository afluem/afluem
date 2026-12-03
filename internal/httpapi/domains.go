package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// severityOf: a missing DMARC record, a missing or wrong report
// authorization, or a missing or wrong MTA-STS or TLS-RPT record costs
// deliverability, reports or the TLS of mail to the return path; any
// other missing or wrong record stops mail or bounces it.
func severityOf(kind, state string) CheckStatus {
	switch {
	case state == domains.Verified || state == "pending":
		return CheckStatusOk
	case kind == domains.KindDMARC && state == domains.Missing, kind == domains.KindDMARCReport,
		kind == domains.KindMTASTS, kind == domains.KindMTASTSHost, kind == domains.KindTLSRPT:
		return CheckStatusWarn
	}
	return CheckStatusFail
}

var statusOrder = map[DomainStatus]int{DomainStatusFailing: 0, DomainStatusAttention: 1, DomainStatusPending: 2, DomainStatusVerified: 3}

func (s Server) domainDetail(d store.Domain, recs []store.DomainRecord) (DomainDetail, error) {
	byKind := map[string]store.DomainRecord{}
	for _, r := range recs {
		byKind[r.Kind] = r
	}
	out := DomainDetail{Id: d.ID.String(), Name: d.Name, CreatedAt: d.CreatedAt.Time.UTC(), Status: DomainStatusVerified}
	if d.CheckedAt.Valid {
		t := d.CheckedAt.Time.UTC()
		out.CheckedAt = &t
	}
	for _, e := range domains.Expected(d, s.instance.Hostname) {
		state := "pending"
		var found *string
		if r, ok := byKind[e.Kind]; ok && d.CheckedAt.Valid {
			state, found = r.State, r.Found
		}
		sev := severityOf(e.Kind, state)
		out.DnsRecords = append(out.DnsRecords, DnsRecordCheck{
			Kind: RecordKind(e.Kind), State: RecordState(state), Severity: sev,
			Type: DnsRecordCheckType(e.Type), Host: e.Host, Expected: e.Value, Found: found,
		})
		out.Records = append(out.Records, DnsRecordSummary{Kind: RecordKind(e.Kind), State: RecordState(state), Severity: sev})
		switch {
		case state == "pending":
			out.Status = DomainStatusPending
		case sev == CheckStatusFail && out.Status != DomainStatusPending:
			out.Status = DomainStatusFailing
		case sev == CheckStatusWarn && out.Status == DomainStatusVerified:
			out.Status = DomainStatusAttention
		}
	}
	if len(d.LastCheck) > 0 {
		var last domains.LastCheck
		if err := json.Unmarshal(d.LastCheck, &last); err != nil {
			return out, fmt.Errorf("domain %s: last check: %w", d.Name, err)
		}
		out.LastCheck = &struct {
			Queries  []DnsQuery `json:"queries"`
			Resolver string     `json:"resolver"`
		}{Resolver: last.Resolver, Queries: make([]DnsQuery, 0, len(last.Queries))}
		for _, q := range last.Queries {
			out.LastCheck.Queries = append(out.LastCheck.Queries, DnsQuery{Kind: RecordKind(q.Kind), Question: q.Question, Answer: q.Answer, Ms: float32(q.MS)})
		}
	}
	return out, nil
}

func (s Server) loadDomain(ctx context.Context, raw string) (store.Domain, []store.DomainRecord, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return store.Domain{}, nil, notFound("no domain " + raw)
	}
	q := store.New(s.pool)
	d, err := q.GetDomain(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, nil, notFound("no domain " + raw)
	}
	if err != nil {
		return d, nil, fmt.Errorf("domain: %w", err)
	}
	recs, err := q.ListDomainRecords(ctx, []pgtype.UUID{d.ID})
	return d, recs, err
}

func (s Server) resolver() domains.Resolver {
	if s.instance.DNS != nil {
		return s.instance.DNS
	}
	return net.DefaultResolver
}

// ListDomains answers the domains, failing first, then needing attention,
// pending and verified, each by name.
func (s Server) ListDomains(ctx context.Context, _ ListDomainsRequestObject) (ListDomainsResponseObject, error) {
	q := store.New(s.pool)
	ds, err := q.ListDomains(ctx)
	if err != nil {
		return nil, fmt.Errorf("domains: %w", err)
	}
	ids := make([]pgtype.UUID, len(ds))
	for i, d := range ds {
		ids[i] = d.ID
	}
	recs, err := q.ListDomainRecords(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("domains: records: %w", err)
	}
	out := ListDomains200JSONResponse{Data: make([]Domain, 0, len(ds))}
	for _, d := range ds {
		mine := slices.DeleteFunc(slices.Clone(recs), func(r store.DomainRecord) bool { return r.DomainID != d.ID })
		det, err := s.domainDetail(d, mine)
		if err != nil {
			return nil, err
		}
		out.Data = append(out.Data, Domain{Id: det.Id, Name: det.Name, Status: det.Status, Records: det.Records, CheckedAt: det.CheckedAt, CreatedAt: det.CreatedAt})
	}
	slices.SortStableFunc(out.Data, func(a, b Domain) int {
		if c := statusOrder[a.Status] - statusOrder[b.Status]; c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

// GetDomain answers one domain with its records and its last check.
func (s Server) GetDomain(ctx context.Context, req GetDomainRequestObject) (GetDomainResponseObject, error) {
	d, recs, err := s.loadDomain(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	det, err := s.domainDetail(d, recs)
	if err != nil {
		return nil, err
	}
	return GetDomain200JSONResponse(det), nil
}

// AddDomain generates the domain's DKIM key and answers its records to
// publish, pending until the first check.
func (s Server) AddDomain(ctx context.Context, req AddDomainRequestObject) (AddDomainResponseObject, error) {
	d, err := domains.Add(ctx, s.pool, s.instance.Secrets, req.Body.Name, s.instance.Hostname)
	switch {
	case errors.Is(err, domains.ErrName):
		return nil, badRequest(err.Error())
	case errors.Is(err, domains.ErrExists):
		return nil, conflict(strings.TrimSpace(req.Body.Name) + " is already on this instance")
	case errors.Is(err, domains.ErrNoHostname), errors.Is(err, secrets.ErrNoKey):
		return nil, problem{http.StatusServiceUnavailable, err.Error()}
	case err != nil:
		return nil, fmt.Errorf("add domain: %w", err)
	}
	det, err := s.domainDetail(d, nil)
	if err != nil {
		return nil, err
	}
	return AddDomain201JSONResponse(det), nil
}

// CheckDomain checks the domain's records now.
func (s Server) CheckDomain(ctx context.Context, req CheckDomainRequestObject) (CheckDomainResponseObject, error) {
	if s.instance.Hostname == "" {
		return nil, problem{http.StatusServiceUnavailable, domains.ErrNoHostname.Error()}
	}
	d, _, err := s.loadDomain(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	d, err = domains.Check(ctx, s.pool, s.resolver(), d, s.instance.Hostname, time.Now().UTC())
	if err != nil {
		return nil, fmt.Errorf("check domain: %w", err)
	}
	recs, err := store.New(s.pool).ListDomainRecords(ctx, []pgtype.UUID{d.ID})
	if err != nil {
		return nil, err
	}
	det, err := s.domainDetail(d, recs)
	if err != nil {
		return nil, err
	}
	return CheckDomain200JSONResponse(det), nil
}
