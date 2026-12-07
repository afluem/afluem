package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/secrets"
)

// domainDetail answers a domain's view.
func domainDetail(v domains.View) DomainDetail {
	out := DomainDetail{
		Id: v.ID.String(), Name: v.Name, CreatedAt: v.CreatedAt.Time.UTC(), Status: DomainStatus(v.Status),
		Tracking: DomainTracking{
			Opens: v.OpenTracking, Clicks: v.ClickTracking, Subdomain: v.TrackingSubdomain,
			Host: domains.TrackingHost(v.Domain), State: DomainTrackingState(v.Tracking),
		},
	}
	if v.CheckedAt.Valid {
		t := v.CheckedAt.Time.UTC()
		out.CheckedAt = &t
	}
	for _, c := range v.Records {
		out.DnsRecords = append(out.DnsRecords, DnsRecordCheck{
			Kind: RecordKind(c.Kind), State: RecordState(c.State), Severity: CheckStatus(c.Severity),
			Type: DnsRecordCheckType(c.Type), Host: c.Host, Expected: c.Value, Found: c.Found,
		})
		out.Records = append(out.Records, DnsRecordSummary{Kind: RecordKind(c.Kind), State: RecordState(c.State), Severity: CheckStatus(c.Severity)})
	}
	if last := v.LastCheck; last != nil {
		out.LastCheck = &struct {
			Queries  []DnsQuery `json:"queries"`
			Resolver string     `json:"resolver"`
		}{Resolver: last.Resolver, Queries: make([]DnsQuery, 0, len(last.Queries))}
		for _, q := range last.Queries {
			out.LastCheck.Queries = append(out.LastCheck.Queries, DnsQuery{Kind: RecordKind(q.Kind), Question: q.Question, Answer: q.Answer, Ms: float32(q.MS)})
		}
	}
	return out
}

// domainError answers an error of domains about the domain id.
func domainError(id string, err error) error {
	switch {
	case errors.Is(err, domains.ErrNotFound):
		return notFound("no domain " + id)
	case errors.Is(err, domains.ErrSubdomain):
		return badRequest(err.Error())
	case errors.Is(err, domains.ErrNoHostname):
		return problem{http.StatusServiceUnavailable, "", err.Error()}
	}
	return err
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
	views, err := domains.List(ctx, s.pool, s.instance.Hostname)
	if err != nil {
		return nil, err
	}
	out := ListDomains200JSONResponse{Data: make([]Domain, 0, len(views))}
	for _, v := range views {
		det := domainDetail(v)
		out.Data = append(out.Data, Domain{Id: det.Id, Name: det.Name, Status: det.Status, Tracking: det.Tracking, Records: det.Records, CheckedAt: det.CheckedAt, CreatedAt: det.CreatedAt})
	}
	return out, nil
}

// GetDomain answers one domain with its records and its last check.
func (s Server) GetDomain(ctx context.Context, req GetDomainRequestObject) (GetDomainResponseObject, error) {
	v, err := domains.Get(ctx, s.pool, req.Id, s.instance.Hostname)
	if err != nil {
		return nil, domainError(req.Id, err)
	}
	return GetDomain200JSONResponse(domainDetail(v)), nil
}

// AddDomain generates the domain's DKIM key and answers its records to
// publish, pending until the first check.
func (s Server) AddDomain(ctx context.Context, req AddDomainRequestObject) (AddDomainResponseObject, error) {
	d, err := domains.Add(ctx, s.pool, s.instance.Secrets, req.Body.Name, s.instance.Hostname)
	switch {
	case errors.Is(err, domains.ErrName):
		return nil, badRequest(err.Error())
	case errors.Is(err, domains.ErrExists):
		return nil, problem{http.StatusConflict, codeDomainExists, strings.TrimSpace(req.Body.Name) + " is already on this instance"}
	case errors.Is(err, domains.ErrNoHostname), errors.Is(err, secrets.ErrNoKey):
		return nil, problem{http.StatusServiceUnavailable, "", err.Error()}
	case err != nil:
		return nil, fmt.Errorf("add domain: %w", err)
	}
	v, err := domains.ViewOf(d, nil, s.instance.Hostname)
	if err != nil {
		return nil, err
	}
	return AddDomain201JSONResponse(domainDetail(v)), nil
}

// CheckDomain checks the domain's records now.
func (s Server) CheckDomain(ctx context.Context, req CheckDomainRequestObject) (CheckDomainResponseObject, error) {
	v, err := domains.Recheck(ctx, s.pool, s.resolver(), req.Id, s.instance.Hostname, time.Now().UTC())
	if err != nil {
		return nil, domainError(req.Id, err)
	}
	return CheckDomain200JSONResponse(domainDetail(v)), nil
}

// UpdateDomain turns open and click tracking on or off and sets the
// tracking subdomain; a new subdomain forgets the old record's state.
// With a hostname, it checks the records at once, so the answer says
// whether tracking is active.
func (s Server) UpdateDomain(ctx context.Context, req UpdateDomainRequestObject) (UpdateDomainResponseObject, error) {
	t := req.Body.Tracking
	v, err := domains.SetTracking(ctx, s.pool, s.resolver(), req.Id, t.Opens, t.Clicks, t.Subdomain, s.instance.Hostname, time.Now().UTC())
	if err != nil {
		return nil, domainError(req.Id, err)
	}
	return UpdateDomain200JSONResponse(domainDetail(v)), nil
}
