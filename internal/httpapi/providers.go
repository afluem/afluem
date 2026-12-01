package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/store"
)

var (
	accountID = regexp.MustCompile(`^[0-9]{12}$`)
	roleARN   = regexp.MustCompile(`^arn:aws:iam::[0-9]{12}:role/[\w+=,.@/-]{1,512}$`)
	awsRegion = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)
	queueURL  = regexp.MustCompile(`^https://sqs\.[a-z0-9-]+\.amazonaws\.com/[0-9]{12}/[\w-]{1,80}$`)
)

// historyRuns bounds the check runs a connection's page reads.
const historyRuns = 500

// maxIdentityReads bounds the ses:GetEmailIdentity calls of one region in
// discovery; identities past it show without their default set.
const maxIdentityReads = 100

var checkGroups = []struct {
	id    ProviderCheckGroupId
	title string
}{
	{ProviderCheckGroupIdRole, "Role"},
	{ProviderCheckGroupIdAccount, "Amazon SES"},
	{ProviderCheckGroupIdEventStream, "Event stream"},
}

// publishing is one configuration set of one region as stored in
// provider_setups.event_destinations.
type publishing struct {
	ConfigurationSet string                 `json:"configuration_set"`
	Region           string                 `json:"region"`
	Destinations     []ses.EventDestination `json:"destinations"`
}

func (s Server) setup(ctx context.Context, id string) (store.ProviderSetup, pgtype.UUID, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return store.ProviderSetup{}, uid, notFound("No provider connection " + id + ".")
	}
	row, err := store.New(s.pool).GetProviderSetup(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProviderSetup{}, uid, notFound("No provider connection " + id + ".")
	}
	if err != nil {
		return store.ProviderSetup{}, uid, fmt.Errorf("load provider connection: %w", err)
	}
	return row, uid, nil
}

func verified(s store.ProviderSetup) bool  { return s.VerifiedAt.Valid }
func connected(s store.ProviderSetup) bool { return verified(s) && s.QueueUrl != nil }

func access(s store.ProviderSetup) ses.Access {
	a := ses.Access{ExternalID: s.ExternalID}
	if len(s.Regions) > 0 {
		a.Region = s.Regions[0]
	}
	if s.RoleArn != nil {
		a.RoleARN = *s.RoleArn
	}
	return a
}

func kindOf(provider string) ProviderKind {
	if provider == ses.Name {
		return ProviderKindAmazonSes
	}
	return ProviderKindSmtp
}

func (s Server) principalARN(ctx context.Context) string {
	if s.principal == nil {
		return ""
	}
	arn, _ := s.principal.Get(ctx)
	return arn
}

func base(st store.ProviderSetup, principal string) ProviderConnection {
	c := ProviderConnection{
		Id:           st.ID.String(),
		Provider:     kindOf(st.Provider),
		Mode:         ProviderMode(st.Mode),
		Status:       ProviderConnectionStatusPending,
		ExternalId:   st.ExternalID,
		PrincipalArn: principal,
		CreatedAt:    st.CreatedAt.Time,
		AccountId:    st.AccountID,
		RoleArn:      st.RoleArn,
		CreatedBy:    st.CreatedBy,
	}
	if connected(st) {
		c.Status = ProviderConnectionStatusConnected
	}
	if st.Credentials != nil {
		cr := ProviderCredentials(*st.Credentials)
		c.Credentials = &cr
	}
	return c
}

func externalID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("external id: %w", err)
	}
	return "afl-ext-" + hex.EncodeToString(b), nil
}

// ListProviderConnections lists one row per region of each connected
// connection, from the database and the cached account health.
func (s Server) ListProviderConnections(ctx context.Context, req ListProviderConnectionsRequestObject) (ListProviderConnectionsResponseObject, error) {
	if err := checkLimit(req.Params.Limit); err != nil {
		return nil, err
	}
	offset := 0
	if c := req.Params.Cursor; c != nil && *c != "" {
		b, err := base64.RawURLEncoding.DecodeString(*c)
		n, convErr := strconv.Atoi(string(b))
		if err != nil || convErr != nil || n < 0 {
			return nil, badRequest("cursor is not a next_cursor of this list")
		}
		offset = n
	}
	limit := 25
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	q := store.New(s.pool)
	setups, err := q.ListConnectedProviderSetups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list provider connections: %w", err)
	}
	regions, err := s.regionRows(ctx, q, setups)
	if err != nil {
		return nil, err
	}
	var rows []ProviderRegion
	for _, st := range setups {
		rows = append(rows, regions[st.ID]...)
	}
	out := ListProviderConnections200JSONResponse{Total: len(rows), Data: []ProviderRegion{}}
	if offset < len(rows) {
		end := min(offset+limit, len(rows))
		out.Data = rows[offset:end]
		if end < len(rows) {
			out.HasMore = true
			next := base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
			out.NextCursor = &next
		}
	}
	return out, nil
}

// regionRows returns the region rows of each connection, from its cached
// health, its latest check run and its stored events.
func (s Server) regionRows(ctx context.Context, q *store.Queries, setups []store.ProviderSetup) (map[pgtype.UUID][]ProviderRegion, error) {
	ids := make([]pgtype.UUID, len(setups))
	for i, st := range setups {
		ids[i] = st.ID
	}
	healthRows, err := q.ListProviderRegionHealth(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list region health: %w", err)
	}
	health := map[pgtype.UUID]map[string]store.ProviderRegionHealth{}
	for _, h := range healthRows {
		if health[h.ConnectionID] == nil {
			health[h.ConnectionID] = map[string]store.ProviderRegionHealth{}
		}
		health[h.ConnectionID][h.Region] = h
	}
	runRows, err := q.LatestProviderCheckRuns(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("latest check runs: %w", err)
	}
	runs := map[pgtype.UUID]connection.Run{}
	for _, r := range runRows {
		run, err := connection.RunOf(r)
		if err != nil {
			return nil, err
		}
		runs[r.ConnectionID] = run
	}
	out := map[pgtype.UUID][]ProviderRegion{}
	for _, st := range setups {
		var lag *int
		if st.QueueUrl != nil {
			l, err := latestLag(ctx, q, st.ID)
			if err != nil {
				return nil, err
			}
			lag = &l
		}
		run, hasRun := runs[st.ID]
		for _, region := range st.Regions {
			row := ProviderRegion{
				ConnectionId:      st.ID.String(),
				Provider:          kindOf(st.Provider),
				AccountId:         deref(st.AccountID),
				Region:            region,
				Mode:              ProviderMode(st.Mode),
				EnforcementStatus: ProviderEnforcementHealthy,
				Health:            CheckStatusWarn,
				QueueLagSeconds:   lag,
			}
			if hasRun {
				row.Health = CheckStatusFail
				if run.RegionOK(region) {
					row.Health = CheckStatusOk
				}
			}
			if h, ok := health[st.ID][region]; ok {
				row.Production = h.Production
				row.SendingEnabled = h.SendingEnabled
				row.EnforcementStatus = ProviderEnforcement(h.EnforcementStatus)
				row.SentLast24h = int(h.SentLast24h)
				row.Max24hSend = int(h.Max24hSend)
				row.MaxSendRate = float32(h.MaxSendRate)
				row.BounceRate = float32p(h.BounceRate)
				row.ComplaintRate = float32p(h.ComplaintRate)
			}
			if st.QueueUrl != nil {
				last, err := q.LastProviderEventAt(ctx, store.LastProviderEventAtParams{ConnectionID: st.ID, Region: &region})
				if err != nil {
					return nil, fmt.Errorf("last event: %w", err)
				}
				if last.Valid {
					row.LastEventAt = &last.Time
				}
			}
			out[st.ID] = append(out[st.ID], row)
		}
	}
	return out, nil
}

func latestLag(ctx context.Context, q *store.Queries, id pgtype.UUID) (int, error) {
	latest, err := q.LatestDeliveryEvents(ctx, store.LatestDeliveryEventsParams{ConnectionID: id, Limit: 1})
	if err != nil {
		return 0, fmt.Errorf("latest event: %w", err)
	}
	if len(latest) == 0 {
		return 0, nil
	}
	return lagOf(latest[0]), nil
}

func lagOf(e store.DeliveryEvent) int {
	return int(max(e.ReceivedAt.Time.Sub(e.OccurredAt.Time), 0).Seconds())
}

// CreateProviderConnection stores a pending connection with a new
// external ID.
func (s Server) CreateProviderConnection(ctx context.Context, req CreateProviderConnectionRequestObject) (CreateProviderConnectionResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("a body is required")
	}
	for _, err := range []error{
		check(b.Provider.Valid(), "provider must be amazon_ses or smtp"),
		check(b.Mode == ProviderModeObserve, "a new connection is observe"),
		check(b.Provider == ProviderKindAmazonSes, "smtp has no observe mode"),
	} {
		if err != nil {
			return nil, err
		}
	}
	principal := s.principalARN(ctx)
	if principal == "" {
		return nil, problem{http.StatusServiceUnavailable, connection.ErrNoPrincipal.Error()}
	}
	ext, err := externalID()
	if err != nil {
		return nil, err
	}
	st, err := store.New(s.pool).CreateProviderSetup(ctx, store.CreateProviderSetupParams{Provider: ses.Name, ExternalID: ext})
	if err != nil {
		return nil, fmt.Errorf("create provider connection: %w", err)
	}
	return CreateProviderConnection201JSONResponse(base(st, principal)), nil
}

// GetProviderConnection answers the connection with its regions, stream,
// check history, capabilities and what sending would need.
func (s Server) GetProviderConnection(ctx context.Context, req GetProviderConnectionRequestObject) (GetProviderConnectionResponseObject, error) {
	st, _, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	d, err := s.detail(ctx, st)
	if err != nil {
		return nil, err
	}
	return GetProviderConnection200JSONResponse(d), nil
}

func (s Server) detail(ctx context.Context, st store.ProviderSetup) (ProviderConnectionDetail, error) {
	q := store.New(s.pool)
	b := base(st, s.principalARN(ctx))
	d := ProviderConnectionDetail{
		Id: b.Id, Provider: b.Provider, Mode: b.Mode, Status: b.Status, AccountId: b.AccountId,
		Credentials: b.Credentials, RoleArn: b.RoleArn, ExternalId: b.ExternalId,
		PrincipalArn: b.PrincipalArn, CreatedAt: b.CreatedAt, CreatedBy: b.CreatedBy,
		Regions: []ProviderRegion{}, Checks: []ProviderCheckRun{},
	}
	regions, err := s.regionRows(ctx, q, []store.ProviderSetup{st})
	if err != nil {
		return d, err
	}
	if r := regions[st.ID]; r != nil {
		d.Regions = r
	}
	if st.QueueUrl != nil {
		stream, err := s.stream(ctx, q, st, int(deref(st.MessagesInQueue)), st.QueuePolledAt.Time)
		if err != nil {
			return d, err
		}
		d.EventStream = &stream
	}
	rows, err := q.ListProviderCheckRuns(ctx, store.ListProviderCheckRunsParams{ConnectionID: st.ID, Limit: historyRuns})
	if err != nil {
		return d, fmt.Errorf("list check runs: %w", err)
	}
	slices.Reverse(rows)
	runs := make([]connection.Run, 0, len(rows))
	for _, r := range rows {
		run, err := connection.RunOf(r)
		if err != nil {
			return d, err
		}
		runs = append(runs, run)
	}
	d.Checks = history(runs)
	var latest *connection.Run
	if len(runs) > 0 {
		latest = &runs[len(runs)-1]
	}
	d.Capabilities = capabilities(st, latest)

	health, err := q.ListProviderRegionHealth(ctx, []pgtype.UUID{st.ID})
	if err != nil {
		return d, fmt.Errorf("list region health: %w", err)
	}
	d.Send.State = ProviderCapabilityStateNotSetUp
	d.Send.Identities = []struct {
		Name   string `json:"name"`
		Region string `json:"region"`
	}{}
	sandbox := false
	for _, h := range health {
		var ids []ses.Identity
		if err := json.Unmarshal(h.Identities, &ids); err != nil {
			return d, fmt.Errorf("decode identities: %w", err)
		}
		for _, i := range ids {
			if i.Status != "verified" {
				continue
			}
			d.Send.Identities = append(d.Send.Identities, struct {
				Name   string `json:"name"`
				Region string `json:"region"`
			}{i.Name, h.Region})
			if !h.Production {
				sandbox = true
			}
		}
	}
	switch {
	case latest != nil && !latest.Passed:
		v := ProviderConnectionDetailSendBlockedByChecksFailing
		d.Send.BlockedBy = &v
	case sandbox:
		v := ProviderConnectionDetailSendBlockedBySandbox
		d.Send.BlockedBy = &v
	}
	return d, nil
}

// history keeps the runs a connection's page shows: the first, those of
// Verify access and Verify now, those whose failures differ from the run
// before, and the latest.
func history(runs []connection.Run) []ProviderCheckRun {
	out := []ProviderCheckRun{}
	for i, r := range runs {
		keep := i == 0 || i == len(runs)-1 || r.Trigger != connection.TriggerSchedule ||
			failureKey(r) != failureKey(runs[i-1])
		if !keep {
			continue
		}
		run := ProviderCheckRun{Id: r.ID, CheckedAt: r.At, Trigger: ProviderCheckRunTrigger(r.Trigger), Total: len(r.Checks)}
		run.Failures = []struct {
			Action string `json:"action"`
			Detail string `json:"detail"`
		}{}
		for _, c := range r.Failures() {
			run.Failures = append(run.Failures, struct {
				Action string `json:"action"`
				Detail string `json:"detail"`
			}{c.Action, c.Effect})
		}
		run.Passed = run.Total - len(run.Failures)
		out = append(out, run)
	}
	return out
}

func failureKey(r connection.Run) string {
	var ids []string
	for _, c := range r.Failures() {
		ids = append(ids, c.Group+"/"+c.ID+"/"+strings.Join(c.Regions, ","))
	}
	return strings.Join(ids, "|")
}

func capabilities(st store.ProviderSetup, latest *connection.Run) []ProviderCapability {
	failing := map[string]bool{}
	roleFailing := false
	if latest != nil {
		for _, c := range latest.Failures() {
			failing[c.Action] = true
			if c.Group == connection.GroupRole {
				roleFailing = true
			}
		}
	}
	state := func(actions ...string) ProviderCapabilityState {
		if roleFailing {
			return ProviderCapabilityStateNotGranted
		}
		for _, a := range actions {
			if failing[a] {
				return ProviderCapabilityStateNotGranted
			}
		}
		return ProviderCapabilityStateOn
	}
	events := ProviderCapabilityStateNotSetUp
	if st.QueueUrl != nil {
		events = state(connection.ActionQueueAttributes)
	}
	return []ProviderCapability{
		{Id: ProviderCapabilityIdEvents, State: events},
		{Id: ProviderCapabilityIdAccountHealth, State: state(connection.ActionGetAccount)},
		{Id: ProviderCapabilityIdIdentities, State: state(connection.ActionListIdentities)},
		{Id: ProviderCapabilityIdReputation, State: ProviderCapabilityStateNotSetUp},
		{Id: ProviderCapabilityIdDnsAutomation, State: ProviderCapabilityStateNotSetUp},
		{Id: ProviderCapabilityIdSend, State: ProviderCapabilityStateNotSetUp},
		{Id: ProviderCapabilityIdDedicatedIps, State: ProviderCapabilityStateNotSetUp},
	}
}

// VerifyProviderAccess runs every check against the access in the body
// and stores the role, the account and the regions only when all pass.
func (s Server) VerifyProviderAccess(ctx context.Context, req VerifyProviderAccessRequestObject) (VerifyProviderAccessResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("a body is required")
	}
	regionsErr := check(len(b.Regions) >= 1 && len(b.Regions) <= 30, "regions must name between 1 and 30 regions")
	for _, r := range b.Regions {
		if regionsErr == nil && !awsRegion.MatchString(r) {
			regionsErr = badRequest("regions has an unknown region: " + r)
		}
	}
	for _, err := range []error{
		check(b.Credentials.Valid(), "credentials must be role or instance"),
		check(b.Credentials != ProviderCredentialsRole || (b.RoleArn != nil && roleARN.MatchString(*b.RoleArn)),
			"role credentials need role_arn, as arn:aws:iam::<account>:role/<name>"),
		regionsErr,
	} {
		if err != nil {
			return nil, err
		}
	}
	st, id, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if connected(st) {
		return nil, conflict(req.Id + " is already connected.")
	}
	var regions []string
	for _, r := range b.Regions {
		if !slices.Contains(regions, r) {
			regions = append(regions, r)
		}
	}
	t := connection.Target{Credentials: string(b.Credentials), ExternalID: st.ExternalID, Principal: s.principalARN(ctx), Regions: regions}
	if b.Credentials == ProviderCredentialsRole {
		t.RoleARN = *b.RoleArn
	}
	res := connection.Probe(ctx, s.aws, t)
	q := store.New(s.pool)
	if res.Passed() {
		n, err := q.CountAccountConnections(ctx, store.CountAccountConnectionsParams{AccountID: &res.AccountID, ID: id})
		if err != nil {
			return nil, fmt.Errorf("count account connections: %w", err)
		}
		if n > 0 {
			return nil, conflict("Account " + res.AccountID + " is already connected.")
		}
		cr := string(b.Credentials)
		params := store.VerifyProviderSetupParams{ID: id, Credentials: &cr, AccountID: &res.AccountID, Regions: regions, EverySeconds: connection.Every.Seconds()}
		if t.RoleARN != "" {
			params.RoleArn = &t.RoleARN
		}
		if err := q.VerifyProviderSetup(ctx, params); err != nil {
			return nil, fmt.Errorf("store access: %w", err)
		}
	}
	run, err := s.checker.Record(ctx, id, connection.TriggerConnect, res, res.Passed(), regions)
	if err != nil {
		return nil, err
	}
	out := ProviderAccessCheck{Passed: run.Passed, CheckedAt: run.At, Groups: groups(run.Checks)}
	if res.AccountID != "" {
		out.AccountId = &res.AccountID
	}
	if t.RoleARN != "" {
		out.RoleArn = &t.RoleARN
	}
	return VerifyProviderAccess200JSONResponse(out), nil
}

func groups(checks []connection.Check) []ProviderCheckGroup {
	var out []ProviderCheckGroup
	for _, g := range checkGroups {
		group := ProviderCheckGroup{Id: g.id, Title: g.title}
		for _, c := range checks {
			if c.Group != string(g.id) {
				continue
			}
			group.Checks = append(group.Checks, ProviderCheck{Id: c.ID, Status: CheckStatus(c.Status), Title: c.Title, Detail: strp(c.Detail), Value: strp(c.Value)})
		}
		if len(group.Checks) > 0 {
			out = append(out, group)
		}
	}
	return out
}

// GetProviderDiscovery reads each region's account, identities and
// configuration sets from SES now, and refreshes the cached health.
func (s Server) GetProviderDiscovery(ctx context.Context, req GetProviderDiscoveryRequestObject) (GetProviderDiscoveryResponseObject, error) {
	st, id, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if !verified(st) {
		return nil, conflict("Verify the access of this connection first.")
	}
	type found struct {
		account    ses.Account
		identities []ses.Identity
		sets       []ProviderConfigurationSet
		err        error
	}
	results := make([]found, len(st.Regions))
	var wg sync.WaitGroup
	for i, region := range st.Regions {
		wg.Go(func() {
			f := &results[i]
			fail := func(action string, err error) {
				f.err = problem{http.StatusBadGateway, fmt.Sprintf("Amazon SES answered %s to %s in %s.", errCode(err), action, region)}
			}
			r, err := s.aws.Reader(ctx, access(st), region)
			if err != nil {
				fail(connection.ActionGetAccount, err)
				return
			}
			if f.account, err = r.Account(ctx); err != nil {
				fail(connection.ActionGetAccount, err)
				return
			}
			if f.identities, err = r.Identities(ctx); err != nil {
				fail(connection.ActionListIdentities, err)
				return
			}
			for k := range f.identities {
				if k >= maxIdentityReads {
					break
				}
				if set, err := r.IdentityConfigurationSet(ctx, f.identities[k].Name); err == nil {
					f.identities[k].ConfigurationSet = set
				}
			}
			names, err := r.ConfigurationSets(ctx)
			if err != nil {
				fail(connection.ActionListSets, err)
				return
			}
			for _, name := range names {
				ds, err := r.EventDestinations(ctx, name)
				if err != nil {
					fail(connection.ActionEventDestinations, err)
					return
				}
				set := ProviderConfigurationSet{Name: name, Region: region, EventDestinations: []string{}}
				for _, d := range ds {
					set.EventDestinations = append(set.EventDestinations, d.Label())
				}
				for _, ident := range f.identities {
					if ident.ConfigurationSet == name {
						set.DefaultFor++
					}
				}
				f.sets = append(f.sets, set)
			}
		})
	}
	wg.Wait()
	out := ProviderDiscovery{Identities: []ProviderIdentity{}, ConfigurationSets: []ProviderConfigurationSet{}}
	res := connection.Result{Accounts: map[string]ses.Account{}, Identities: map[string][]ses.Identity{}}
	for i, f := range results {
		if f.err != nil {
			return nil, f.err
		}
		region := st.Regions[i]
		res.Accounts[region] = f.account
		res.Identities[region] = f.identities
		for _, ident := range f.identities {
			out.Identities = append(out.Identities, ProviderIdentity{Name: ident.Name, Kind: ProviderIdentityKind(ident.Kind), Region: region,
				Status: ProviderIdentityStatus(ident.Status), DefaultConfigurationSet: strp(ident.ConfigurationSet)})
		}
		out.ConfigurationSets = append(out.ConfigurationSets, f.sets...)
	}
	if err := s.storeHealth(ctx, id, res); err != nil {
		return nil, err
	}
	regions, err := s.regionRows(ctx, store.New(s.pool), []store.ProviderSetup{st})
	if err != nil {
		return nil, err
	}
	out.Regions = regions[id]
	if out.Regions == nil {
		out.Regions = []ProviderRegion{}
	}
	return GetProviderDiscovery200JSONResponse(out), nil
}

func (s Server) storeHealth(ctx context.Context, id pgtype.UUID, res connection.Result) error {
	q := store.New(s.pool)
	for region, a := range res.Accounts {
		ids, err := json.Marshal(res.Identities[region])
		if err != nil {
			return fmt.Errorf("encode identities: %w", err)
		}
		if err := q.UpsertProviderRegionHealth(ctx, store.UpsertProviderRegionHealthParams{
			ConnectionID: id, Region: region, Production: a.Production, SendingEnabled: a.SendingEnabled,
			EnforcementStatus: connection.Enforcement(a.EnforcementStatus),
			SentLast24h:       int64(max(a.SentLast24Hours, 0)), Max24hSend: int64(max(a.Max24HourSend, 0)),
			MaxSendRate: max(a.MaxSendRate, 0), Identities: ids,
		}); err != nil {
			return fmt.Errorf("store health: %w", err)
		}
	}
	return nil
}

// PutProviderEventStream reads where each configuration set publishes and
// the queue's message count, then stores the stream and the connection
// the worker reads.
func (s Server) PutProviderEventStream(ctx context.Context, req PutProviderEventStreamRequestObject) (PutProviderEventStreamResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("a body is required")
	}
	sets := check(len(b.ConfigurationSets) >= 1 && len(b.ConfigurationSets) <= 100, "configuration_sets must name between 1 and 100 sets")
	for _, set := range b.ConfigurationSets {
		if sets == nil && (set == "" || len(set) > 64) {
			sets = badRequest("each configuration set name is 1 to 64 characters")
		}
	}
	queue := strings.TrimSpace(b.QueueUrl)
	for _, err := range []error{
		checkEnum(&b.Route, "route must be sns or eventbridge"),
		check(queueURL.MatchString(queue), "queue_url must be an SQS queue URL"),
		sets,
	} {
		if err != nil {
			return nil, err
		}
	}
	st, id, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if !verified(st) {
		return nil, conflict("Verify the access of this connection first.")
	}
	if st.QueueUrl != nil {
		return nil, conflict(req.Id + " already has an event stream.")
	}
	var names []string
	for _, n := range b.ConfigurationSets {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	var pubs []publishing
	for _, name := range names {
		seen := false
		for _, region := range st.Regions {
			r, err := s.aws.Reader(ctx, access(st), region)
			if err != nil {
				return nil, fmt.Errorf("reader: %w", err)
			}
			ds, err := r.EventDestinations(ctx, name)
			if ses.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, problem{http.StatusBadGateway, fmt.Sprintf("Amazon SES answered %s to %s for %s in %s.", errCode(err), connection.ActionEventDestinations, name, region)}
			}
			seen = true
			pubs = append(pubs, publishing{ConfigurationSet: name, Region: region, Destinations: ds})
		}
		if !seen {
			return nil, unprocessable("No configuration set " + name + " in " + strings.Join(st.Regions, ", ") + ".")
		}
	}
	queueRegion := connection.QueueRegion(queue)
	r, err := s.aws.Reader(ctx, access(st), queueRegion)
	if err != nil {
		return nil, fmt.Errorf("reader: %w", err)
	}
	depth, err := r.QueueDepth(ctx, queue)
	if err != nil {
		return nil, unprocessable("Afluem cannot read the queue: Amazon SQS answered " + errCode(err) +
			". Check that it exists and that the role may call sqs:GetQueueAttributes, sqs:ReceiveMessage and sqs:DeleteMessage on it.")
	}
	stored, err := json.Marshal(pubs)
	if err != nil {
		return nil, fmt.Errorf("encode destinations: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	route := string(b.Route)
	if err := q.SetProviderEventStream(ctx, store.SetProviderEventStreamParams{
		ID: id, EventRoute: &route, QueueUrl: &queue, ConfigurationSets: names, EventDestinations: stored, MessagesInQueue: int32p(depth),
	}); err != nil {
		return nil, fmt.Errorf("store event stream: %w", err)
	}
	if err := q.InsertProviderConnection(ctx, store.InsertProviderConnectionParams{
		ID: id, Provider: st.Provider, AccountID: deref(st.AccountID), Region: queueRegion,
		RoleArn: st.RoleArn, ExternalID: st.ExternalID, QueueUrl: queue,
	}); err != nil {
		return nil, fmt.Errorf("store connection: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	st, _, err = s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out, err := s.stream(ctx, store.New(s.pool), st, depth, st.QueuePolledAt.Time)
	if err != nil {
		return nil, err
	}
	return PutProviderEventStream200JSONResponse(out), nil
}

// GetProviderEventStream reads the queue's message count from SQS, or the
// last count read when that fails, and the rest from the stored events.
func (s Server) GetProviderEventStream(ctx context.Context, req GetProviderEventStreamRequestObject) (GetProviderEventStreamResponseObject, error) {
	st, id, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if st.QueueUrl == nil {
		return nil, notFound(req.Id + " has no event stream.")
	}
	q := store.New(s.pool)
	depth, polled := int(deref(st.MessagesInQueue)), st.QueuePolledAt.Time
	if r, err := s.aws.Reader(ctx, access(st), connection.QueueRegion(*st.QueueUrl)); err == nil {
		if n, err := r.QueueDepth(ctx, *st.QueueUrl); err == nil {
			if err := q.SetProviderQueueDepth(ctx, store.SetProviderQueueDepthParams{ID: id, MessagesInQueue: int32p(n)}); err != nil {
				return nil, fmt.Errorf("store queue depth: %w", err)
			}
			depth, polled = n, time.Now().UTC()
		}
	}
	out, err := s.stream(ctx, q, st, depth, polled)
	if err != nil {
		return nil, err
	}
	return GetProviderEventStream200JSONResponse(out), nil
}

func (s Server) stream(ctx context.Context, q *store.Queries, st store.ProviderSetup, depth int, polled time.Time) (ProviderEventStream, error) {
	queue := deref(st.QueueUrl)
	out := ProviderEventStream{
		Route:             ProviderEventRoute(deref(st.EventRoute)),
		QueueUrl:          queue,
		QueueName:         queue[strings.LastIndex(queue, "/")+1:],
		ConfigurationSets: st.ConfigurationSets,
		EventTypes:        []ProviderEventType{},
		MessagesInQueue:   depth,
		PolledAt:          polled,
		Events:            []ProviderEvent{},
		Publishing:        []ProviderEventPublishing{},
	}
	if out.ConfigurationSets == nil {
		out.ConfigurationSets = []string{}
	}
	var pubs []publishing
	if err := json.Unmarshal(st.EventDestinations, &pubs); err != nil {
		return out, fmt.Errorf("decode destinations: %w", err)
	}
	types := map[string]bool{}
	for _, p := range pubs {
		row := ProviderEventPublishing{ConfigurationSet: p.ConfigurationSet, Region: p.Region, Routes: []ProviderEventRoute{}, EventDestinations: []string{}}
		for _, d := range p.Destinations {
			row.EventDestinations = append(row.EventDestinations, d.Label())
			route := ProviderEventRoute(d.Kind)
			if !route.Valid() {
				continue
			}
			if !slices.Contains(row.Routes, route) {
				row.Routes = append(row.Routes, route)
			}
			for _, t := range d.EventTypes {
				types[t] = true
			}
		}
		out.Publishing = append(out.Publishing, row)
	}
	for _, t := range []ProviderEventType{ProviderEventTypeSEND, ProviderEventTypeREJECT, ProviderEventTypeBOUNCE, ProviderEventTypeCOMPLAINT,
		ProviderEventTypeDELIVERY, ProviderEventTypeOPEN, ProviderEventTypeCLICK, ProviderEventTypeRENDERINGFAILURE,
		ProviderEventTypeDELIVERYDELAY, ProviderEventTypeSUBSCRIPTION} {
		if types[string(t)] {
			out.EventTypes = append(out.EventTypes, t)
		}
	}
	stats, err := q.ProviderStreamStats(ctx, store.ProviderStreamStatsParams{ConnectionID: st.ID, Since: pgtype.Timestamptz{Time: time.Now().Add(-24 * time.Hour), Valid: true}})
	if err != nil {
		return out, fmt.Errorf("stream stats: %w", err)
	}
	out.Events24h = int(stats.Events24h)
	if stats.FirstEventAt.Valid {
		out.FirstEventAt = &stats.FirstEventAt.Time
	}
	latest, err := q.LatestDeliveryEvents(ctx, store.LatestDeliveryEventsParams{ConnectionID: st.ID, Limit: 10})
	if err != nil {
		return out, fmt.Errorf("latest events: %w", err)
	}
	if len(latest) > 0 {
		out.LagSeconds = lagOf(latest[0])
	}
	for _, e := range latest {
		out.Events = append(out.Events, eventOf(e))
	}
	counts, err := q.ProviderMessageOutcomes(ctx, st.ID)
	if err != nil {
		return out, fmt.Errorf("message outcomes: %w", err)
	}
	out.SinceFirstEvent = OutcomeCounts{
		Delivered: int(counts.Delivered), Deferred: int(counts.Deferred), Returned: int(counts.Returned),
		Sent: int(counts.Delivered + counts.Deferred + counts.Returned),
	}
	return out, nil
}

var eventTypes = map[delivery.Type]ProviderEventType{
	delivery.TypeAccepted:     ProviderEventTypeSEND,
	delivery.TypeDelivered:    ProviderEventTypeDELIVERY,
	delivery.TypeDeferred:     ProviderEventTypeDELIVERYDELAY,
	delivery.TypeBounced:      ProviderEventTypeBOUNCE,
	delivery.TypeComplained:   ProviderEventTypeCOMPLAINT,
	delivery.TypeRejected:     ProviderEventTypeREJECT,
	delivery.TypeUnsubscribed: ProviderEventTypeSUBSCRIPTION,
}

var eventStatuses = map[delivery.Type]MessageStatus{
	delivery.TypeDelivered: MessageStatusDelivered,
	delivery.TypeDeferred:  MessageStatusDeferred,
	delivery.TypeBounced:   MessageStatusReturned,
	delivery.TypeRejected:  MessageStatusReturned,
}

func eventOf(e store.DeliveryEvent) ProviderEvent {
	out := ProviderEvent{
		Id:               strconv.FormatInt(e.ID, 10),
		Type:             eventTypes[delivery.Type(e.Type)],
		At:               e.OccurredAt.Time,
		Recipient:        mask(e.Recipient),
		Identity:         e.Identity,
		ConfigurationSet: e.ConfigurationSet,
	}
	if status, ok := eventStatuses[delivery.Type(e.Type)]; ok {
		out.Status = &status
	}
	return out
}

// mask keeps the first letter of the local part and the domain.
func mask(addr string) string {
	local, domain, ok := strings.Cut(addr, "@")
	if !ok || local == "" {
		return "***"
	}
	r, _ := utf8.DecodeRuneInString(local)
	return string(r) + "***@" + domain
}

// CheckProviderConnection reruns the checks of a connected connection.
func (s Server) CheckProviderConnection(ctx context.Context, req CheckProviderConnectionRequestObject) (CheckProviderConnectionResponseObject, error) {
	st, _, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if !connected(st) {
		return nil, conflict(req.Id + " is not connected yet.")
	}
	if _, err := s.checker.Recheck(ctx, st, connection.TriggerVerifyNow); err != nil {
		return nil, err
	}
	if st, _, err = s.setup(ctx, req.Id); err != nil {
		return nil, err
	}
	d, err := s.detail(ctx, st)
	if err != nil {
		return nil, err
	}
	return CheckProviderConnection200JSONResponse(d), nil
}

// DisconnectProviderConnection stops reading the connection; nothing
// changes in AWS.
func (s Server) DisconnectProviderConnection(ctx context.Context, req DisconnectProviderConnectionRequestObject) (DisconnectProviderConnectionResponseObject, error) {
	b := req.Body
	if b == nil || !accountID.MatchString(b.AccountId) {
		return nil, badRequest("account_id must be the 12-digit account ID of the connection")
	}
	st, id, err := s.setup(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if st.AccountID == nil || *st.AccountID != b.AccountId {
		return nil, unprocessable("account_id must be the account ID of the connection")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if _, err := q.DisconnectProviderSetup(ctx, id); err != nil {
		return nil, fmt.Errorf("disconnect: %w", err)
	}
	if err := q.DisconnectProviderConnection(ctx, id); err != nil {
		return nil, fmt.Errorf("disconnect: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return DisconnectProviderConnection204Response{}, nil
}

func errCode(err error) string {
	if code := ses.ErrorCode(err); code != "" {
		return code
	}
	return "an error"
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func strp(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func float32p(f *float64) *float32 {
	if f == nil {
		return nil
	}
	v := float32(*f)
	return &v
}

func int32p(n int) *int32 {
	v := int32(min(max(n, 0), 1<<31-1))
	return &v
}
