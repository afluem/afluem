package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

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
	managed := IpAddressManagedBy(ip.ManagedBy)
	out := IpAddress{Address: store.Deref(ip.PublicAddress), State: IpState(ip.State), Ptr: ip.Ptr, PtrState: IpPtrStateMissing, ManagedBy: &managed}
	if ip.Ptr != nil {
		out.PtrState = IpPtrStateMismatch
		if ip.Hostname != nil && *ip.Ptr == *ip.Hostname {
			out.PtrState = IpPtrStateMatches
		}
	}
	if ip.State == string(IpStateWarming) && ip.WarmupStartedAt.Valid {
		day := s.instance.Warmup.Day(ip.WarmupStartedAt.Time, time.Now())
		if limit, ok := s.instance.Warmup.Limit(day); ok {
			out.Warmup = &struct {
				DailyLimit int `json:"daily_limit"`
				Day        int `json:"day"`
				Days       int `json:"days"`
			}{DailyLimit: limit, Day: day, Days: len(s.instance.Warmup)}
		}
	}
	out.Node = ip.NodeID
	if ip.PausedAt.Valid {
		out.State = IpStatePaused
		out.PausedAt, out.PauseReason = new(ip.PausedAt.Time.UTC()), ip.PausedReason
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

// ListIpPools answers each pool with its addresses, their warm-up and the
// attempts each made over the last 24 hours, counted by the hour, and
// the sources that sent through it in that time.
func (s Server) ListIpPools(ctx context.Context, _ ListIpPoolsRequestObject) (ListIpPoolsResponseObject, error) {
	pools, err := ips.Pools(ctx, s.pool, time.Now())
	if err != nil {
		return nil, err
	}
	out := ListIpPools200JSONResponse{Data: []IpPool{}}
	for _, p := range pools {
		pool := IpPool{Name: p.Name, Sources: []Source{}, Ips: []IpAddress{}}
		for _, r := range p.Sources {
			pool.Sources = append(pool.Sources, sourceOf(r.SourceType, r.SourceID, r.Name))
		}
		for _, ip := range p.IPs {
			a := s.ipOf(ip.Ip)
			a.Sent24h = ip.Sent
			a.DeferredRate24h = rate(ip.Deferred, ip.Attempts)
			pool.Ips = append(pool.Ips, a)
		}
		out.Data = append(out.Data, pool)
	}
	return out, nil
}

// GetIp answers one address with its pool, the name the instance gives
// in HELO, its warm-up day by day, its attempts over the last 24 hours and
// what each mailbox did with them. What mailboxes did with its mail and
// the blocklists are empty until the instance delivers and checks them.
func (s Server) GetIp(ctx context.Context, req GetIpRequestObject) (GetIpResponseObject, error) {
	ip, err := ips.Get(ctx, s.pool, req.Address, s.instance.Warmup, time.Now())
	if err != nil {
		return nil, ipError(req.Address, err)
	}
	a := s.ipOf(ip.Ip)
	out := GetIp200JSONResponse{
		Address: a.Address, Ptr: a.Ptr, PtrState: a.PtrState, State: a.State, Provisioning: a.Provisioning, Sent24h: int(ip.Sent), Warmup: a.Warmup,
		Helo: helo(ip.Ip, s.instance.Hostname), ManagedBy: (*IpDetailManagedBy)(a.ManagedBy), PausedAt: a.PausedAt, PauseReason: a.PauseReason,
		Node: a.Node, IpPool: ip.Pool,
	}
	out.Mailboxes = empty(out.Mailboxes)
	var deferred, attempts int64
	for _, p := range ip.Mailboxes {
		out.Mailboxes = append(out.Mailboxes, struct {
			Deferred  int            `json:"deferred"`
			Delivered int            `json:"delivered"`
			Mailbox   DimensionValue `json:"mailbox"`
			Returned  int            `json:"returned"`
		}{Deferred: int(p.Deferred), Delivered: int(p.Delivered), Mailbox: mailboxValue(p.Mailbox), Returned: int(p.Returned)})
		deferred += p.Deferred
		attempts += p.Delivered + p.Deferred + p.Returned
	}
	out.DeferredRate24h = rate(deferred, attempts)
	if a.Warmup != nil {
		days := make([]warmupDay, 0, len(ip.WarmupDays))
		for _, d := range ip.WarmupDays {
			days = append(days, warmupDay{DailyLimit: d.Limit, Date: openapi_types.Date{Time: d.Date}, Day: d.Day, Sent: d.Sent})
		}
		out.WarmupDays = &days
	}
	out.Blocklists = empty(out.Blocklists)
	for _, l := range ip.Blocklists {
		out.Blocklists = append(out.Blocklists, struct {
			CheckedAt time.Time `json:"checked_at"`
			Listed    bool      `json:"listed"`
			Zone      string    `json:"zone"`
		}{CheckedAt: l.CheckedAt.Time.UTC(), Listed: l.Listed, Zone: l.Zone})
	}
	return out, nil
}

// warmupDay is one day of IpDetail.WarmupDays.
type warmupDay = struct {
	DailyLimit int                `json:"daily_limit"`
	Date       openapi_types.Date `json:"date"`
	Day        int                `json:"day"`
	Sent       int                `json:"sent"`
}

// ipError answers an error of ips about the address.
func ipError(address string, err error) error {
	if errors.Is(err, ips.ErrNotFound) {
		return notFound("no sending address " + address)
	}
	return err
}

// poolError answers ips.ErrPoolNotFound for the pool name with status:
// 404 for a name in the path, 422 for one in the body.
func poolError(name string, status int, err error) error {
	if errors.Is(err, ips.ErrPoolNotFound) {
		return problem{status, codePoolNotFound, "no IP pool named " + name}
	}
	return err
}

// rate is part over whole, or nil without a whole.
func rate(part, whole int64) *float32 {
	if whole == 0 {
		return nil
	}
	r := float32(float64(part) / float64(whole))
	return &r
}

// AddIp allocates a new address for a pool on Amazon EC2, on the network
// interface of a live delivery node, and leaves it provisioning; the jobs
// role sets its reverse DNS once the hostname's A record names it.
func (s Server) AddIp(ctx context.Context, req AddIpRequestObject) (AddIpResponseObject, error) {
	id, err := s.ipPool(ctx, req.IpPool, "adding")
	if err != nil {
		return nil, err
	}
	ip, err := ips.Allocate(ctx, s.pool, s.instance.IPs, id, time.Now().UTC())
	if errors.Is(err, ips.ErrNoNode) {
		return nil, problem{http.StatusConflict, codeNoLiveNode, ips.ErrNoNode.Error()}
	}
	if err != nil {
		return nil, problem{http.StatusBadGateway, "", err.Error()}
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
		return nil, problem{http.StatusServiceUnavailable, "", "replacing an address needs the instance on Amazon EC2"}
	}
	ip, err := ips.Replace(ctx, s.pool, s.instance.IPs, req.Address, time.Now().UTC())
	switch {
	case errors.Is(err, ips.ErrNotFound):
		return nil, notFound("no sending address " + req.Address)
	case errors.Is(err, ips.ErrHasReverseDNS), errors.Is(err, ips.ErrAdopted):
		return nil, problem{http.StatusConflict, "", err.Error()}
	case errors.Is(err, ips.ErrNoNode):
		return nil, problem{http.StatusConflict, codeNoLiveNode, ips.ErrNoNode.Error()}
	case err != nil:
		return nil, problem{http.StatusBadGateway, "", err.Error()}
	}
	return ReplaceIp201JSONResponse(s.ipOf(ip)), nil
}

// ipPool resolves the pool a path names for an action on Amazon EC2:
// 404 when it does not exist, 503 when the instance does not run there.
func (s Server) ipPool(ctx context.Context, name, action string) (pgtype.UUID, error) {
	id, err := ips.PoolID(ctx, s.pool, name)
	if err != nil {
		return id, poolError(name, http.StatusNotFound, err)
	}
	if s.instance.IPs == nil {
		return id, problem{http.StatusServiceUnavailable, "", action + " an address needs the instance on Amazon EC2"}
	}
	return id, nil
}

// AdoptIp records an Elastic IP tagged afluem=sending that no sending
// address records.
func (s Server) AdoptIp(ctx context.Context, req AdoptIpRequestObject) (AdoptIpResponseObject, error) {
	id, err := s.ipPool(ctx, req.IpPool, "adopting")
	if err != nil {
		return nil, err
	}
	ip, err := ips.Adopt(ctx, s.pool, s.instance.IPs, id, req.Body.AllocationId, req.Body.Warmed != nil && *req.Body.Warmed, time.Now().UTC())
	switch {
	case errors.Is(err, ips.ErrNoAddress):
		return nil, notFound(err.Error())
	case errors.Is(err, ips.ErrUntagged), errors.Is(err, ips.ErrRecorded), errors.Is(err, ips.ErrElsewhere):
		return nil, problem{http.StatusConflict, "", err.Error()}
	case errors.Is(err, ips.ErrNoNode):
		return nil, problem{http.StatusConflict, codeNoLiveNode, ips.ErrNoNode.Error()}
	case err != nil:
		return nil, problem{http.StatusBadGateway, "", err.Error()}
	}
	return AdoptIp201JSONResponse(s.ipOf(ip)), nil
}

// ListDiscoveredIps lists the Elastic IPs of the Region that no sending
// address records.
func (s Server) ListDiscoveredIps(ctx context.Context, _ ListDiscoveredIpsRequestObject) (ListDiscoveredIpsResponseObject, error) {
	if s.instance.IPs == nil {
		return nil, problem{http.StatusServiceUnavailable, "", "discovering addresses needs the instance on Amazon EC2"}
	}
	found, err := ips.Discover(ctx, s.pool, s.instance.IPs)
	if errors.Is(err, ips.ErrNoNode) {
		return nil, problem{http.StatusConflict, codeNoLiveNode, ips.ErrNoNode.Error()}
	}
	if err != nil {
		return nil, problem{http.StatusBadGateway, "", err.Error()}
	}
	out := ListDiscoveredIps200JSONResponse{Data: make([]DiscoveredIp, 0, len(found))}
	for _, d := range found {
		ip := DiscoveredIp{Address: d.Public, AllocationId: d.AllocationID, Tagged: d.Tagged, Adoptable: d.Adoptable}
		if d.Interface != "" {
			ip.NetworkInterfaceId = &d.Interface
		}
		if d.Reason != "" {
			ip.Reason = &d.Reason
		}
		out.Data = append(out.Data, ip)
	}
	return out, nil
}

// CreateIpPool creates an empty pool.
func (s Server) CreateIpPool(ctx context.Context, req CreateIpPoolRequestObject) (CreateIpPoolResponseObject, error) {
	p, err := ips.CreatePool(ctx, s.pool, req.Body.Name)
	switch {
	case errors.Is(err, ips.ErrPoolName):
		return nil, badRequest(err.Error()[len("ips: "):])
	case errors.Is(err, ips.ErrPoolTaken):
		return nil, problem{http.StatusConflict, codePoolNameTaken, "a pool is already named " + req.Body.Name}
	case err != nil:
		return nil, err
	}
	return CreateIpPool201JSONResponse{Name: p.Name, Sources: []Source{}, Ips: []IpAddress{}}, nil
}

// DeleteIpPool deletes a pool with no addresses, other than the default.
func (s Server) DeleteIpPool(ctx context.Context, req DeleteIpPoolRequestObject) (DeleteIpPoolResponseObject, error) {
	err := ips.DeletePool(ctx, s.pool, req.IpPool)
	if errors.Is(err, ips.ErrPoolNotEmpty) {
		return nil, problem{http.StatusConflict, codePoolNotEmpty, err.Error()[len("ips: "):] + "; move its addresses first"}
	}
	if err != nil {
		return nil, poolError(req.IpPool, http.StatusNotFound, err)
	}
	return DeleteIpPool204Response{}, nil
}

// MoveIp moves an address to another pool.
func (s Server) MoveIp(ctx context.Context, req MoveIpRequestObject) (MoveIpResponseObject, error) {
	ip, err := ips.Move(ctx, s.pool, req.Address, req.Body.IpPool)
	if err != nil {
		return nil, ipError(req.Address, poolError(req.Body.IpPool, http.StatusUnprocessableEntity, err))
	}
	return MoveIp200JSONResponse(s.ipOf(ip)), nil
}

// PauseIp stops sending from an address; pausing a paused one keeps when
// it was paused and replaces the reason.
func (s Server) PauseIp(ctx context.Context, req PauseIpRequestObject) (PauseIpResponseObject, error) {
	var reason *string
	if req.Body != nil && req.Body.Reason != nil && *req.Body.Reason != "" {
		reason = req.Body.Reason
	}
	ip, err := ips.Pause(ctx, s.pool, req.Address, reason, time.Now())
	if err != nil {
		return nil, ipError(req.Address, err)
	}
	return PauseIp200JSONResponse(s.ipOf(ip)), nil
}

// ResumeIp sends from a paused address again.
func (s Server) ResumeIp(ctx context.Context, req ResumeIpRequestObject) (ResumeIpResponseObject, error) {
	ip, err := ips.Resume(ctx, s.pool, req.Address)
	if err != nil {
		return nil, ipError(req.Address, err)
	}
	return ResumeIp200JSONResponse(s.ipOf(ip)), nil
}
