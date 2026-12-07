package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

var checkGroups = []struct {
	id    ProviderCheckGroupId
	title string
}{
	{ProviderCheckGroupIdRole, "Role"},
	{ProviderCheckGroupIdAccount, "Amazon SES"},
	{ProviderCheckGroupIdEventStream, "Event stream"},
}

// providerError answers an error of connection about the connection id.
func providerError(id string, err error) error {
	if aws, ok := errors.AsType[connection.AWSError](err); ok {
		if aws.Set != "" {
			return problem{http.StatusBadGateway, "", fmt.Sprintf("Amazon SES answered %s to %s for %s in %s.", errCode(aws.Err), aws.Action, aws.Set, aws.Region)}
		}
		return problem{http.StatusBadGateway, "", fmt.Sprintf("Amazon SES answered %s to %s in %s.", errCode(aws.Err), aws.Action, aws.Region)}
	}
	if taken, ok := errors.AsType[connection.AccountTakenError](err); ok {
		return conflict("Account " + taken.Account + " is already connected.")
	}
	if none, ok := errors.AsType[connection.NoSetError](err); ok {
		return unprocessable("No configuration set " + none.Set + " in " + strings.Join(none.Regions, ", ") + ".")
	}
	if q, ok := errors.AsType[connection.QueueError](err); ok {
		return unprocessable("Afluem cannot read the queue: Amazon SQS answered " + errCode(q.Err) +
			". Check that it exists and that the role may call sqs:GetQueueAttributes, sqs:ReceiveMessage and sqs:DeleteMessage on it.")
	}
	switch {
	case errors.Is(err, connection.ErrNotFound):
		return notFound("No provider connection " + id + ".")
	case errors.Is(err, connection.ErrNotVerified):
		return conflict("Verify the access of this connection first.")
	case errors.Is(err, connection.ErrConnected):
		return conflict(id + " is already connected.")
	case errors.Is(err, connection.ErrNotConnected):
		return conflict(id + " is not connected yet.")
	case errors.Is(err, connection.ErrHasStream):
		return conflict(id + " already has an event stream.")
	case errors.Is(err, connection.ErrNoStream):
		return notFound(id + " has no event stream.")
	case errors.Is(err, connection.ErrWrongAccount):
		return unprocessable(err.Error()[len("connection: "):])
	case errors.Is(err, connection.ErrNoPrincipal):
		return problem{http.StatusServiceUnavailable, "", connection.ErrNoPrincipal.Error()}
	}
	return err
}

func base(st store.ProviderSetup, principal string) ProviderConnection {
	c := ProviderConnection{
		Id:           st.ID.String(),
		Provider:     ProviderKindAmazonSes,
		Mode:         ProviderMode(st.Mode),
		Status:       ProviderConnectionStatusPending,
		ExternalId:   st.ExternalID,
		PrincipalArn: principal,
		CreatedAt:    st.CreatedAt.Time,
		AccountId:    st.AccountID,
		RoleArn:      st.RoleArn,
		CreatedBy:    st.CreatedBy,
	}
	if connection.Connected(st) {
		c.Status = ProviderConnectionStatusConnected
	}
	if st.Credentials != nil {
		cr := ProviderCredentials(*st.Credentials)
		c.Credentials = &cr
	}
	return c
}

// ListProviderConnections lists one row per region of each connected
// connection, from the database and the cached account health.
func (s Server) ListProviderConnections(ctx context.Context, req ListProviderConnectionsRequestObject) (ListProviderConnectionsResponseObject, error) {
	offset, limit, err := page(req.Params.Limit, req.Params.Cursor)
	if err != nil {
		return nil, err
	}
	setups, err := s.checker.ConnectedSetups(ctx)
	if err != nil {
		return nil, err
	}
	regions, err := s.regionRows(ctx, setups)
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
			out.HasMore, out.NextCursor = true, nextCursor(end)
		}
	}
	return out, nil
}

// regionRows returns the region rows of each connection.
func (s Server) regionRows(ctx context.Context, setups []store.ProviderSetup) (map[pgtype.UUID][]ProviderRegion, error) {
	regions, err := s.checker.Regions(ctx, setups)
	if err != nil {
		return nil, err
	}
	out := map[pgtype.UUID][]ProviderRegion{}
	for _, st := range setups {
		for _, r := range regions[st.ID] {
			row := ProviderRegion{
				ConnectionId:      st.ID.String(),
				Provider:          ProviderKindAmazonSes,
				AccountId:         store.Deref(st.AccountID),
				Region:            r.Region,
				Mode:              ProviderMode(st.Mode),
				EnforcementStatus: ProviderEnforcementHealthy,
				Health:            CheckStatusWarn,
				QueueLagSeconds:   r.Lag,
			}
			if r.Checked {
				row.Health = CheckStatusFail
				if r.OK {
					row.Health = CheckStatusOk
				}
			}
			if h := r.Health; h != nil {
				row.Production = h.Production
				row.SendingEnabled = h.SendingEnabled
				row.EnforcementStatus = ProviderEnforcement(h.EnforcementStatus)
				row.SentLast24h = int(h.SentLast24h)
				row.Max24hSend = int(h.Max24hSend)
				row.MaxSendRate = float32(h.MaxSendRate)
				row.BounceRate = float32p(h.BounceRate)
				row.ComplaintRate = float32p(h.ComplaintRate)
			}
			if r.LastEventAt.Valid {
				row.LastEventAt = &r.LastEventAt.Time
			}
			out[st.ID] = append(out[st.ID], row)
		}
	}
	return out, nil
}

// CreateProviderConnection stores a pending connection with a new
// external ID.
func (s Server) CreateProviderConnection(ctx context.Context, req CreateProviderConnectionRequestObject) (CreateProviderConnectionResponseObject, error) {
	b := req.Body
	if b == nil {
		return nil, badRequest("a body is required")
	}
	for _, err := range []error{
		check(b.Provider.Valid(), "provider must be amazon_ses"),
		check(b.Mode.Valid(), "mode must be observe"),
	} {
		if err != nil {
			return nil, err
		}
	}
	st, err := s.checker.Create(ctx)
	if err != nil {
		return nil, providerError("", err)
	}
	return CreateProviderConnection201JSONResponse(base(st, s.checker.PrincipalARN(ctx))), nil
}

// GetProviderConnection answers the connection with its regions, stream,
// check history and capabilities.
func (s Server) GetProviderConnection(ctx context.Context, req GetProviderConnectionRequestObject) (GetProviderConnectionResponseObject, error) {
	st, err := s.checker.Setup(ctx, req.Id)
	if err != nil {
		return nil, providerError(req.Id, err)
	}
	d, err := s.detail(ctx, st)
	if err != nil {
		return nil, err
	}
	return GetProviderConnection200JSONResponse(d), nil
}

func (s Server) detail(ctx context.Context, st store.ProviderSetup) (ProviderConnectionDetail, error) {
	b := base(st, s.checker.PrincipalARN(ctx))
	d := ProviderConnectionDetail{
		Id: b.Id, Provider: b.Provider, Mode: b.Mode, Status: b.Status, AccountId: b.AccountId,
		Credentials: b.Credentials, RoleArn: b.RoleArn, ExternalId: b.ExternalId,
		PrincipalArn: b.PrincipalArn, CreatedAt: b.CreatedAt, CreatedBy: b.CreatedBy,
		Regions: []ProviderRegion{}, Checks: []ProviderCheckRun{},
	}
	regions, err := s.regionRows(ctx, []store.ProviderSetup{st})
	if err != nil {
		return d, err
	}
	if r := regions[st.ID]; r != nil {
		d.Regions = r
	}
	if st.QueueUrl != nil {
		stream, err := s.stream(ctx, st, int(store.Deref(st.MessagesInQueue)), st.QueuePolledAt.Time)
		if err != nil {
			return d, err
		}
		d.EventStream = &stream
	}
	runs, err := s.checker.History(ctx, st.ID)
	if err != nil {
		return d, err
	}
	d.Checks = history(runs)
	var latest *connection.Run
	if len(runs) > 0 {
		latest = &runs[len(runs)-1]
	}
	d.Capabilities = capabilities(st, latest)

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
	run, account, err := s.checker.Verify(ctx, req.Id, string(b.Credentials), store.Deref(b.RoleArn), b.Regions)
	if err != nil {
		return nil, providerError(req.Id, err)
	}
	out := ProviderAccessCheck{Passed: run.Passed, CheckedAt: run.At, Groups: groups(run.Checks)}
	if account != "" {
		out.AccountId = &account
	}
	if b.Credentials == ProviderCredentialsRole {
		out.RoleArn = b.RoleArn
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
			group.Checks = append(group.Checks, ProviderCheck{Id: c.ID, Status: CheckStatus(c.Status), Title: c.Title, Detail: store.Text(c.Detail), Value: store.Text(c.Value)})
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
	st, found, err := s.checker.Discover(ctx, req.Id)
	if err != nil {
		return nil, providerError(req.Id, err)
	}
	out := ProviderDiscovery{Identities: []ProviderIdentity{}, ConfigurationSets: []ProviderConfigurationSet{}}
	for _, region := range found.Regions {
		for _, ident := range found.Identities[region] {
			out.Identities = append(out.Identities, ProviderIdentity{Name: ident.Name, Kind: ProviderIdentityKind(ident.Kind), Region: region,
				Status: ProviderIdentityStatus(ident.Status), DefaultConfigurationSet: store.Text(ident.ConfigurationSet)})
		}
	}
	for _, set := range found.ConfigurationSets {
		row := ProviderConfigurationSet{Name: set.Name, Region: set.Region, EventDestinations: []string{}, DefaultFor: set.DefaultFor}
		for _, d := range set.Destinations {
			row.EventDestinations = append(row.EventDestinations, d.Label())
		}
		out.ConfigurationSets = append(out.ConfigurationSets, row)
	}
	regions, err := s.regionRows(ctx, []store.ProviderSetup{st})
	if err != nil {
		return nil, err
	}
	out.Regions = regions[st.ID]
	if out.Regions == nil {
		out.Regions = []ProviderRegion{}
	}
	return GetProviderDiscovery200JSONResponse(out), nil
}

// PutProviderEventStream reads where each configuration set publishes and
// the queue's message count, then stores the stream and the connection
// the jobs role reads.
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
	st, depth, err := s.checker.SetEventStream(ctx, req.Id, string(b.Route), queue, b.ConfigurationSets)
	if err != nil {
		return nil, providerError(req.Id, err)
	}
	out, err := s.stream(ctx, st, depth, st.QueuePolledAt.Time)
	if err != nil {
		return nil, err
	}
	return PutProviderEventStream200JSONResponse(out), nil
}

// GetProviderEventStream reads the queue's message count from SQS, or the
// last count read when that fails, and the rest from the stored events.
func (s Server) GetProviderEventStream(ctx context.Context, req GetProviderEventStreamRequestObject) (GetProviderEventStreamResponseObject, error) {
	st, depth, polled, err := s.checker.PollStream(ctx, req.Id, time.Now())
	if err != nil {
		return nil, providerError(req.Id, err)
	}
	out, err := s.stream(ctx, st, depth, polled)
	if err != nil {
		return nil, err
	}
	return GetProviderEventStream200JSONResponse(out), nil
}

func (s Server) stream(ctx context.Context, st store.ProviderSetup, depth int, polled time.Time) (ProviderEventStream, error) {
	queue := store.Deref(st.QueueUrl)
	out := ProviderEventStream{
		Route:             ProviderEventRoute(store.Deref(st.EventRoute)),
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
	read, err := s.checker.ReadStream(ctx, st, time.Now())
	if err != nil {
		return out, err
	}
	types := map[string]bool{}
	for _, p := range read.Publishing {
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
	stats := read.Stats
	out.Events24h = int(stats.Events24h)
	if stats.FirstEventAt.Valid {
		out.FirstEventAt = &stats.FirstEventAt.Time
	}
	latest := read.Latest
	if len(latest) > 0 {
		out.LagSeconds = connection.Lag(latest[0])
	}
	for _, e := range latest {
		out.Events = append(out.Events, eventOf(e))
	}
	counts := read.Outcomes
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
		OccurredAt:       e.OccurredAt.Time,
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
	st, err := s.checker.CheckNow(ctx, req.Id)
	if err != nil {
		return nil, providerError(req.Id, err)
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
	if err := s.checker.Disconnect(ctx, req.Id, b.AccountId); err != nil {
		return nil, providerError(req.Id, err)
	}
	return DisconnectProviderConnection204Response{}, nil
}

func errCode(err error) string {
	if code := ses.ErrorCode(err); code != "" {
		return code
	}
	return "an error"
}

func float32p(f *float64) *float32 {
	if f == nil {
		return nil
	}
	v := float32(*f)
	return &v
}
