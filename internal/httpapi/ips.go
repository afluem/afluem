package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/store"
)

// provisioningSteps are the steps of a new address, in order.
var provisioningSteps = []IpProvisioningStepStep{
	IpProvisioningStepStepAllocate, IpProvisioningStepStepBlocklists, IpProvisioningStepStepReverseDns,
	IpProvisioningStepStepSpf, IpProvisioningStepStepWarmup,
}

func empty[S ~[]E, E any](S) S { return make(S, 0) }

// ipOf answers a stored address. Its PTR matches when it is the address's
// own name, which the reverse DNS step records only once DNS answers both
// ways.
func (s Server) ipOf(ip store.Ip) IpAddress {
	out := IpAddress{Address: deref(ip.PublicAddress), State: IpState(ip.State), Ptr: ip.Ptr, PtrState: IpPtrStateMissing}
	if ip.Ptr != nil {
		out.PtrState = IpPtrStateMismatch
		if ip.Hostname != nil && *ip.Ptr == *ip.Hostname {
			out.PtrState = IpPtrStateMatches
		}
	}
	if ip.State != string(IpStateProvisioning) {
		return out
	}
	done := map[IpProvisioningStepStep]pgtype.Timestamptz{
		IpProvisioningStepStepAllocate: ip.AllocatedAt, IpProvisioningStepStepReverseDns: ip.ReverseDnsAt,
		IpProvisioningStepStepSpf: ip.SpfAt, IpProvisioningStepStepBlocklists: ip.BlocklistsAt,
		IpProvisioningStepStepWarmup: ip.WarmupStartedAt,
	}
	steps := []IpProvisioningStep{}
	running := false
	for _, step := range provisioningSteps {
		row := IpProvisioningStep{Step: step, State: IpProvisioningStepStatePending}
		switch at := done[step]; {
		case at.Valid:
			t := at.Time.UTC()
			row.State, row.FinishedAt = IpProvisioningStepStateDone, &t
		case !running:
			row.State, running, row.Detail = IpProvisioningStepStateRunning, true, ip.LastError
		}
		steps = append(steps, row)
	}
	out.Provisioning = &steps
	return out
}

// ListIpPools answers each pool with its addresses. Sources and the mail
// of the last 24 hours are empty until the instance delivers itself.
func (s Server) ListIpPools(ctx context.Context, _ ListIpPoolsRequestObject) (ListIpPoolsResponseObject, error) {
	q := store.New(s.pool)
	pools, err := q.ListIPPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("ip pools: %w", err)
	}
	addrs, err := q.ListIPs(ctx)
	if err != nil {
		return nil, fmt.Errorf("ip pools: addresses: %w", err)
	}
	out := ListIpPools200JSONResponse{Data: []IpPool{}}
	for _, p := range pools {
		pool := IpPool{Id: p.ID.String(), Name: p.Name, Sources: []Source{}, Ips: []IpAddress{}}
		for _, ip := range addrs {
			if ip.PoolID == p.ID {
				pool.Ips = append(pool.Ips, s.ipOf(ip))
			}
		}
		out.Data = append(out.Data, pool)
	}
	return out, nil
}

// GetIp answers one address with its pool and the name the instance gives
// in HELO. What providers did with its mail and the blocklists are empty
// until the instance delivers and checks them.
func (s Server) GetIp(ctx context.Context, req GetIpRequestObject) (GetIpResponseObject, error) {
	q := store.New(s.pool)
	ip, err := q.GetIPByAddress(ctx, &req.Address)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no sending address " + req.Address)
	}
	if err != nil {
		return nil, fmt.Errorf("ip: %w", err)
	}
	pool, err := q.GetIPPool(ctx, ip.PoolID)
	if err != nil {
		return nil, fmt.Errorf("ip: pool: %w", err)
	}
	a := s.ipOf(ip)
	out := GetIp200JSONResponse{
		Address: a.Address, Ptr: a.Ptr, PtrState: a.PtrState, State: a.State, Provisioning: a.Provisioning, Sent24h: a.Sent24h,
		Helo: helo(ip, s.instance.Hostname),
	}
	out.Pool.Id, out.Pool.Name = pool.ID.String(), pool.Name
	out.Providers = empty(out.Providers)
	out.Blocklists = empty(out.Blocklists)
	lists, err := q.ListIPBlocklists(ctx, ip.ID)
	if err != nil {
		return nil, fmt.Errorf("ip: blocklists: %w", err)
	}
	for _, l := range lists {
		out.Blocklists = append(out.Blocklists, struct {
			CheckedAt time.Time `json:"checked_at"`
			Listed    bool      `json:"listed"`
			Zone      string    `json:"zone"`
		}{CheckedAt: l.CheckedAt.Time.UTC(), Listed: l.Listed, Zone: l.Zone})
	}
	return out, nil
}

// AddIp allocates a new address for a pool on Amazon EC2 and leaves it
// provisioning; the worker sets its reverse DNS once the hostname's A
// record names it.
func (s Server) AddIp(ctx context.Context, req AddIpRequestObject) (AddIpResponseObject, error) {
	var id pgtype.UUID
	if err := id.Scan(req.Id); err != nil {
		return nil, notFound("no IP pool " + req.Id)
	}
	if _, err := store.New(s.pool).GetIPPool(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no IP pool " + req.Id)
	} else if err != nil {
		return nil, fmt.Errorf("add ip: %w", err)
	}
	if s.instance.IPs == nil {
		return nil, problem{http.StatusServiceUnavailable, "adding an address needs the instance on Amazon EC2"}
	}
	ip, err := ips.Allocate(ctx, s.pool, s.instance.IPs, id, time.Now().UTC())
	if err != nil {
		return nil, problem{http.StatusBadGateway, err.Error()}
	}
	return AddIp201JSONResponse(s.ipOf(ip)), nil
}

// helo is the name an address gives in HELO: its own name, or the
// instance's hostname before it has one.
func helo(ip store.Ip, instance string) string {
	if ip.Hostname != nil {
		return *ip.Hostname
	}
	return instance
}

// ReplaceIp releases an address whose reverse DNS was not requested and
// allocates a new one in its pool.
func (s Server) ReplaceIp(ctx context.Context, req ReplaceIpRequestObject) (ReplaceIpResponseObject, error) {
	if s.instance.IPs == nil {
		return nil, problem{http.StatusServiceUnavailable, "replacing an address needs the instance on Amazon EC2"}
	}
	ip, err := ips.Replace(ctx, s.pool, s.instance.IPs, req.Address, time.Now().UTC())
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, notFound("no sending address " + req.Address)
	case errors.Is(err, ips.ErrHasReverseDNS):
		return nil, problem{http.StatusConflict, err.Error()}
	case err != nil:
		return nil, problem{http.StatusBadGateway, err.Error()}
	}
	return ReplaceIp201JSONResponse(s.ipOf(ip)), nil
}
