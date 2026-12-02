package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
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
	out := IpAddress{Address: deref(ip.PublicAddress), State: IpState(ip.State), Ptr: ip.Ptr, PtrState: IpPtrStateMissing, ManagedBy: &managed}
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
	if ip.PausedAt.Valid {
		out.State = IpStatePaused
		out.Paused = &struct {
			At     time.Time `json:"at"`
			Reason *string   `json:"reason,omitempty"`
		}{At: ip.PausedAt.Time.UTC(), Reason: ip.PausedReason}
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
	q := store.New(s.pool)
	pools, err := q.ListIPPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("ip pools: %w", err)
	}
	addrs, err := q.ListIPs(ctx)
	if err != nil {
		return nil, fmt.Errorf("ip pools: addresses: %w", err)
	}
	since := ts(time.Now().Add(-24 * time.Hour).Truncate(time.Hour))
	counts, err := q.ListIPSentSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("ip pools: sent: %w", err)
	}
	sent := map[[16]byte]int{}
	for _, c := range counts {
		sent[c.IpID.Bytes] = int(c.Sent)
	}
	outcomes, err := q.ListIPOutcomesSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("ip pools: outcomes: %w", err)
	}
	rates := map[[16]byte]*float32{}
	for _, o := range outcomes {
		rates[o.IpID.Bytes] = rate(o.Deferred, o.Attempts)
	}
	rows, err := q.ListPoolSources(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("ip pools: sources: %w", err)
	}
	sources := map[[16]byte][]Source{}
	for _, r := range rows {
		sources[r.PoolID.Bytes] = append(sources[r.PoolID.Bytes], sourceOf(r.SourceType, r.SourceID, r.Name))
	}
	out := ListIpPools200JSONResponse{Data: []IpPool{}}
	for _, p := range pools {
		pool := IpPool{Id: p.ID.String(), Name: p.Name, Sources: []Source{}, Ips: []IpAddress{}}
		if found := sources[p.ID.Bytes]; found != nil {
			pool.Sources = found
		}
		for _, ip := range addrs {
			if ip.PoolID == p.ID {
				a := s.ipOf(ip)
				a.Sent24h = sent[ip.ID.Bytes]
				a.DeferredRate24h = rates[ip.ID.Bytes]
				pool.Ips = append(pool.Ips, a)
			}
		}
		out.Data = append(out.Data, pool)
	}
	return out, nil
}

// GetIp answers one address with its pool, the name the instance gives
// in HELO, its warm-up day by day, its attempts over the last 24 hours and
// what each mailbox provider did with them. What providers did with its mail and the blocklists are empty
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
	now := time.Now()
	since := ts(now.Add(-24 * time.Hour).Truncate(time.Hour))
	sent, err := q.IPSentSince(ctx, store.IPSentSinceParams{IpID: ip.ID, Since: since})
	if err != nil {
		return nil, fmt.Errorf("ip: sent: %w", err)
	}
	out := GetIp200JSONResponse{
		Address: a.Address, Ptr: a.Ptr, PtrState: a.PtrState, State: a.State, Provisioning: a.Provisioning, Sent24h: int(sent), Warmup: a.Warmup,
		Helo: helo(ip, s.instance.Hostname), ManagedBy: (*IpDetailManagedBy)(a.ManagedBy), Paused: a.Paused,
	}
	out.Pool.Id, out.Pool.Name = pool.ID.String(), pool.Name
	out.Providers = empty(out.Providers)
	providers, err := q.ListIPProviders(ctx, store.ListIPProvidersParams{IpID: ip.ID, Since: since})
	if err != nil {
		return nil, fmt.Errorf("ip: providers: %w", err)
	}
	var deferred, attempts int64
	for _, p := range providers {
		out.Providers = append(out.Providers, struct {
			Deferred  int            `json:"deferred"`
			Delivered int            `json:"delivered"`
			Provider  DimensionValue `json:"provider"`
			Returned  int            `json:"returned"`
		}{Deferred: int(p.Deferred), Delivered: int(p.Delivered), Provider: mailboxValue(p.Mailbox), Returned: int(p.Returned)})
		deferred += p.Deferred
		attempts += p.Delivered + p.Deferred + p.Returned
	}
	out.DeferredRate24h = rate(deferred, attempts)
	if a.Warmup != nil {
		if out.WarmupDays, err = s.warmupDays(ctx, q, ip, a.Warmup.Day); err != nil {
			return nil, err
		}
	}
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

// warmupDay is one day of IpDetail.WarmupDays.
type warmupDay = struct {
	DailyLimit int                `json:"daily_limit"`
	Date       openapi_types.Date `json:"date"`
	Day        int                `json:"day"`
	Sent       int                `json:"sent"`
}

// warmupDays answers the last 7 days of a warm-up up to day, with what
// the address sent on each.
func (s Server) warmupDays(ctx context.Context, q *store.Queries, ip store.Ip, day int) (*[]warmupDay, error) {
	first := max(1, day-6)
	start := ips.DayStart(ip.WarmupStartedAt.Time)
	rows, err := q.ListIPDailySent(ctx, store.ListIPDailySentParams{IpID: ip.ID, Since: ts(start.AddDate(0, 0, first-1))})
	if err != nil {
		return nil, fmt.Errorf("ip: warm-up days: %w", err)
	}
	sent := map[string]int{}
	for _, r := range rows {
		sent[r.Day.Time.Format(time.DateOnly)] = int(r.Sent)
	}
	out := make([]warmupDay, 0, day-first+1)
	for d := first; d <= day; d++ {
		date := start.AddDate(0, 0, d-1)
		limit, _ := s.instance.Warmup.Limit(d)
		out = append(out, warmupDay{DailyLimit: limit, Date: openapi_types.Date{Time: date}, Day: d, Sent: sent[date.Format(time.DateOnly)]})
	}
	return &out, nil
}

// rate is part over whole, or nil without a whole.
func rate(part, whole int64) *float32 {
	if whole == 0 {
		return nil
	}
	r := float32(float64(part) / float64(whole))
	return &r
}

// AddIp allocates a new address for a pool on Amazon EC2 and leaves it
// provisioning; the worker sets its reverse DNS once the hostname's A
// record names it.
func (s Server) AddIp(ctx context.Context, req AddIpRequestObject) (AddIpResponseObject, error) {
	id, err := s.ipPool(ctx, req.Id, "adding")
	if err != nil {
		return nil, err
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
	case errors.Is(err, ips.ErrHasReverseDNS), errors.Is(err, ips.ErrAdopted):
		return nil, problem{http.StatusConflict, err.Error()}
	case err != nil:
		return nil, problem{http.StatusBadGateway, err.Error()}
	}
	return ReplaceIp201JSONResponse(s.ipOf(ip)), nil
}

// ipPool resolves a pool for an action on Amazon EC2: 404 when it does
// not exist, 503 when the instance does not run there.
func (s Server) ipPool(ctx context.Context, raw, action string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		return id, notFound("no IP pool " + raw)
	}
	if _, err := store.New(s.pool).GetIPPool(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return id, notFound("no IP pool " + raw)
	} else if err != nil {
		return id, fmt.Errorf("ip pool: %w", err)
	}
	if s.instance.IPs == nil {
		return id, problem{http.StatusServiceUnavailable, action + " an address needs the instance on Amazon EC2"}
	}
	return id, nil
}

// AdoptIp records an Elastic IP tagged afluem=sending that no sending
// address records.
func (s Server) AdoptIp(ctx context.Context, req AdoptIpRequestObject) (AdoptIpResponseObject, error) {
	id, err := s.ipPool(ctx, req.Id, "adopting")
	if err != nil {
		return nil, err
	}
	ip, err := ips.Adopt(ctx, s.pool, s.instance.IPs, id, req.Body.AllocationId, req.Body.Warmed != nil && *req.Body.Warmed, time.Now().UTC())
	switch {
	case errors.Is(err, ips.ErrNoAddress):
		return nil, notFound(err.Error())
	case errors.Is(err, ips.ErrUntagged), errors.Is(err, ips.ErrRecorded), errors.Is(err, ips.ErrElsewhere):
		return nil, problem{http.StatusConflict, err.Error()}
	case err != nil:
		return nil, problem{http.StatusBadGateway, err.Error()}
	}
	return AdoptIp201JSONResponse(s.ipOf(ip)), nil
}

// ListDiscoveredIps lists the Elastic IPs of the Region that no sending
// address records.
func (s Server) ListDiscoveredIps(ctx context.Context, _ ListDiscoveredIpsRequestObject) (ListDiscoveredIpsResponseObject, error) {
	if s.instance.IPs == nil {
		return nil, problem{http.StatusServiceUnavailable, "discovering addresses needs the instance on Amazon EC2"}
	}
	found, err := ips.Discover(ctx, s.pool, s.instance.IPs)
	if err != nil {
		return nil, problem{http.StatusBadGateway, err.Error()}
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

var poolName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// CreateIpPool creates an empty pool.
func (s Server) CreateIpPool(ctx context.Context, req CreateIpPoolRequestObject) (CreateIpPoolResponseObject, error) {
	if !poolName.MatchString(req.Body.Name) {
		return nil, badRequest("a pool name is lowercase letters, digits and hyphens, at most 63, starting with a letter or digit")
	}
	p, err := store.New(s.pool).InsertIPPool(ctx, req.Body.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, conflict("a pool is already named " + req.Body.Name)
	}
	if err != nil {
		return nil, fmt.Errorf("create ip pool: %w", err)
	}
	return CreateIpPool201JSONResponse{Id: p.ID.String(), Name: p.Name, Sources: []Source{}, Ips: []IpAddress{}}, nil
}

// DeleteIpPool deletes a pool with no addresses, other than the default.
func (s Server) DeleteIpPool(ctx context.Context, req DeleteIpPoolRequestObject) (DeleteIpPoolResponseObject, error) {
	var id pgtype.UUID
	if err := id.Scan(req.Id); err != nil {
		return nil, notFound("no IP pool " + req.Id)
	}
	q := store.New(s.pool)
	if _, err := q.GetIPPool(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no IP pool " + req.Id)
	} else if err != nil {
		return nil, fmt.Errorf("delete ip pool: %w", err)
	}
	n, err := q.DeleteEmptyIPPool(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("delete ip pool: %w", err)
	}
	if n == 0 {
		return nil, conflict("the pool has addresses or mail waiting in its queue, or is the default pool; move its addresses first")
	}
	return DeleteIpPool204Response{}, nil
}

// MoveIp moves an address to another pool.
func (s Server) MoveIp(ctx context.Context, req MoveIpRequestObject) (MoveIpResponseObject, error) {
	var id pgtype.UUID
	if err := id.Scan(req.Body.PoolId); err != nil {
		return nil, notFound("no IP pool " + req.Body.PoolId)
	}
	q := store.New(s.pool)
	if _, err := q.GetIPPool(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no IP pool " + req.Body.PoolId)
	} else if err != nil {
		return nil, fmt.Errorf("move ip: %w", err)
	}
	ip, err := q.MoveIP(ctx, store.MoveIPParams{PoolID: id, Address: &req.Address})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no sending address " + req.Address)
	}
	if err != nil {
		return nil, fmt.Errorf("move ip: %w", err)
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
	ip, err := store.New(s.pool).PauseIP(ctx, store.PauseIPParams{
		At: pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}, Reason: reason, Address: &req.Address,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no sending address " + req.Address)
	}
	if err != nil {
		return nil, fmt.Errorf("pause ip: %w", err)
	}
	return PauseIp200JSONResponse(s.ipOf(ip)), nil
}

// ResumeIp sends from a paused address again.
func (s Server) ResumeIp(ctx context.Context, req ResumeIpRequestObject) (ResumeIpResponseObject, error) {
	ip, err := store.New(s.pool).ResumeIP(ctx, &req.Address)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("no sending address " + req.Address)
	}
	if err != nil {
		return nil, fmt.Errorf("resume ip: %w", err)
	}
	return ResumeIp200JSONResponse(s.ipOf(ip)), nil
}
