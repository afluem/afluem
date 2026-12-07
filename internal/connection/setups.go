package connection

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/store"
)

// HistoryRuns bounds the check runs a connection's page reads.
const HistoryRuns = 500

// MaxIdentityReads bounds the ses:GetEmailIdentity calls of one region in
// discovery; identities past it show without their default set.
const MaxIdentityReads = 100

var (
	// ErrNotFound means no connection has the id.
	ErrNotFound = errors.New("connection: no such provider connection")
	// ErrNotVerified means the access of the connection is not verified.
	ErrNotVerified = errors.New("connection: verify the access of this connection first")
	// ErrConnected means the connection is already connected.
	ErrConnected = errors.New("connection: already connected")
	// ErrNotConnected means the connection is not connected yet.
	ErrNotConnected = errors.New("connection: not connected yet")
	// ErrHasStream means the connection already has an event stream.
	ErrHasStream = errors.New("connection: already has an event stream")
	// ErrNoStream means the connection has no event stream.
	ErrNoStream = errors.New("connection: no event stream")
	// ErrWrongAccount means the account ID is not the connection's.
	ErrWrongAccount = errors.New("connection: account_id must be the account ID of the connection")
)

// AccountTakenError means another connection reads the account.
type AccountTakenError struct{ Account string }

func (e AccountTakenError) Error() string {
	return "connection: account " + e.Account + " is already connected"
}

// AWSError is an error AWS answered to Action, in Region, about Set when
// one is named.
type AWSError struct {
	Action, Region, Set string
	Err                 error
}

func (e AWSError) Error() string {
	return fmt.Sprintf("connection: %s in %s: %v", e.Action, e.Region, e.Err)
}

func (e AWSError) Unwrap() error { return e.Err }

// NoSetError means no region of the connection has the configuration set.
type NoSetError struct {
	Set     string
	Regions []string
}

func (e NoSetError) Error() string { return "connection: no configuration set " + e.Set }

// QueueError means the event queue cannot be read.
type QueueError struct{ Err error }

func (e QueueError) Error() string { return fmt.Sprintf("connection: read queue: %v", e.Err) }

func (e QueueError) Unwrap() error { return e.Err }

// Verified reports whether the access of s is verified.
func Verified(s store.ProviderSetup) bool { return s.VerifiedAt.Valid }

// Connected reports whether s is verified and has an event stream.
func Connected(s store.ProviderSetup) bool { return Verified(s) && s.QueueUrl != nil }

// Access answers the access of s in its first region.
func Access(s store.ProviderSetup) ses.Access {
	a := ses.Access{ExternalID: s.ExternalID}
	if len(s.Regions) > 0 {
		a.Region = s.Regions[0]
	}
	if s.RoleArn != nil {
		a.RoleARN = *s.RoleArn
	}
	return a
}

// PrincipalARN answers the AWS principal of the instance, "" when it is
// unknown.
func (c *Checker) PrincipalARN(ctx context.Context) string {
	if c.Principal == nil {
		return ""
	}
	arn, _ := c.Principal.Get(ctx)
	return arn
}

// Setup reads the connection id.
func (c *Checker) Setup(ctx context.Context, id string) (store.ProviderSetup, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return store.ProviderSetup{}, ErrNotFound
	}
	row, err := store.New(c.Pool).GetProviderSetup(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.ProviderSetup{}, ErrNotFound
	}
	if err != nil {
		return store.ProviderSetup{}, fmt.Errorf("connection: load: %w", err)
	}
	return row, nil
}

// Create stores a pending Amazon SES connection with a new external ID;
// it needs the AWS principal of the instance.
func (c *Checker) Create(ctx context.Context) (store.ProviderSetup, error) {
	if c.PrincipalARN(ctx) == "" {
		return store.ProviderSetup{}, ErrNoPrincipal
	}
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return store.ProviderSetup{}, fmt.Errorf("connection: external id: %w", err)
	}
	st, err := store.New(c.Pool).CreateProviderSetup(ctx, store.CreateProviderSetupParams{Provider: ses.Name, ExternalID: "afl-ext-" + hex.EncodeToString(b)})
	if err != nil {
		return store.ProviderSetup{}, fmt.Errorf("connection: create: %w", err)
	}
	return st, nil
}

// ConnectedSetups lists the connected connections.
func (c *Checker) ConnectedSetups(ctx context.Context) ([]store.ProviderSetup, error) {
	setups, err := store.New(c.Pool).ListConnectedProviderSetups(ctx)
	if err != nil {
		return nil, fmt.Errorf("connection: list: %w", err)
	}
	return setups, nil
}

// Region is one region of a connection: whether a check ran and passed
// in it, its cached account health, how late its latest event arrived
// and when the last one occurred, once it has an event stream.
type Region struct {
	Region      string
	Checked, OK bool
	Health      *store.ProviderRegionHealth
	Lag         *int
	LastEventAt pgtype.Timestamptz
}

// Regions answers the regions of each of setups, from its cached health,
// its latest check run and its stored events.
func (c *Checker) Regions(ctx context.Context, setups []store.ProviderSetup) (map[pgtype.UUID][]Region, error) {
	q := store.New(c.Pool)
	ids := make([]pgtype.UUID, len(setups))
	for i, st := range setups {
		ids[i] = st.ID
	}
	healthRows, err := q.ListProviderRegionHealth(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("connection: region health: %w", err)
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
		return nil, fmt.Errorf("connection: latest check runs: %w", err)
	}
	runs := map[pgtype.UUID]Run{}
	for _, r := range runRows {
		run, err := RunOf(r)
		if err != nil {
			return nil, err
		}
		runs[r.ConnectionID] = run
	}
	out := map[pgtype.UUID][]Region{}
	for _, st := range setups {
		var lag *int
		if st.QueueUrl != nil {
			latest, err := q.LatestDeliveryEvents(ctx, store.LatestDeliveryEventsParams{ConnectionID: st.ID, Limit: 1})
			if err != nil {
				return nil, fmt.Errorf("connection: latest event: %w", err)
			}
			l := 0
			if len(latest) > 0 {
				l = Lag(latest[0])
			}
			lag = &l
		}
		run, hasRun := runs[st.ID]
		for _, region := range st.Regions {
			row := Region{Region: region, Checked: hasRun, OK: hasRun && run.RegionOK(region), Lag: lag}
			if h, ok := health[st.ID][region]; ok {
				row.Health = &h
			}
			if st.QueueUrl != nil {
				if row.LastEventAt, err = q.LastProviderEventAt(ctx, store.LastProviderEventAtParams{ConnectionID: st.ID, Region: &region}); err != nil {
					return nil, fmt.Errorf("connection: last event: %w", err)
				}
			}
			out[st.ID] = append(out[st.ID], row)
		}
	}
	return out, nil
}

// Lag is how late e arrived after it occurred, in seconds.
func Lag(e store.DeliveryEvent) int {
	return int(max(e.ReceivedAt.Time.Sub(e.OccurredAt.Time), 0).Seconds())
}

// History reads the latest HistoryRuns check runs of the connection id,
// oldest first.
func (c *Checker) History(ctx context.Context, id pgtype.UUID) ([]Run, error) {
	rows, err := store.New(c.Pool).ListProviderCheckRuns(ctx, store.ListProviderCheckRunsParams{ConnectionID: id, Limit: HistoryRuns})
	if err != nil {
		return nil, fmt.Errorf("connection: check runs: %w", err)
	}
	slices.Reverse(rows)
	runs := make([]Run, 0, len(rows))
	for _, r := range rows {
		run, err := RunOf(r)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// Verify runs every check of the connection id against the access of
// credentials, roleARN when they are role credentials, in regions, and
// stores the role, the account and the regions only when all pass. It
// answers the run and the account the checks found.
func (c *Checker) Verify(ctx context.Context, id, credentials, roleARN string, regions []string) (Run, string, error) {
	st, err := c.Setup(ctx, id)
	if err != nil {
		return Run{}, "", err
	}
	if Connected(st) {
		return Run{}, "", ErrConnected
	}
	var unique []string
	for _, r := range regions {
		if !slices.Contains(unique, r) {
			unique = append(unique, r)
		}
	}
	t := Target{Credentials: credentials, ExternalID: st.ExternalID, Principal: c.PrincipalARN(ctx), Regions: unique}
	if credentials == CredentialsRole {
		t.RoleARN = roleARN
	}
	res := Probe(ctx, c.AWS, t)
	if res.Passed() {
		q := store.New(c.Pool)
		n, err := q.CountAccountConnections(ctx, store.CountAccountConnectionsParams{AccountID: &res.AccountID, ID: st.ID})
		if err != nil {
			return Run{}, "", fmt.Errorf("connection: count account connections: %w", err)
		}
		if n > 0 {
			return Run{}, "", AccountTakenError{res.AccountID}
		}
		params := store.VerifyProviderSetupParams{ID: st.ID, Credentials: &credentials, AccountID: &res.AccountID, Regions: unique, EverySeconds: Every.Seconds()}
		if t.RoleARN != "" {
			params.RoleArn = &t.RoleARN
		}
		if err := q.VerifyProviderSetup(ctx, params); err != nil {
			return Run{}, "", fmt.Errorf("connection: store access: %w", err)
		}
	}
	run, err := c.Record(ctx, st.ID, TriggerConnect, res, res.Passed(), unique)
	return run, res.AccountID, err
}

// ConfigurationSet is a configuration set of one region: where it
// publishes and how many identities use it by default.
type ConfigurationSet struct {
	Name, Region string
	Destinations []ses.EventDestination
	DefaultFor   int
}

// Discovery is what each region of a connection holds now.
type Discovery struct {
	Regions           []string
	Identities        map[string][]ses.Identity
	ConfigurationSets []ConfigurationSet
}

// Discover reads each region's account, identities and configuration
// sets from Amazon SES now, and refreshes the cached health.
func (c *Checker) Discover(ctx context.Context, id string) (store.ProviderSetup, Discovery, error) {
	st, err := c.Setup(ctx, id)
	if err != nil {
		return st, Discovery{}, err
	}
	if !Verified(st) {
		return st, Discovery{}, ErrNotVerified
	}
	type found struct {
		account    ses.Account
		identities []ses.Identity
		sets       []ConfigurationSet
		err        error
	}
	results := make([]found, len(st.Regions))
	var wg sync.WaitGroup
	for i, region := range st.Regions {
		wg.Go(func() {
			f := &results[i]
			fail := func(action string, err error) { f.err = AWSError{Action: action, Region: region, Err: err} }
			r, err := c.AWS.Reader(ctx, Access(st), region)
			if err != nil {
				fail(ActionGetAccount, err)
				return
			}
			if f.account, err = r.Account(ctx); err != nil {
				fail(ActionGetAccount, err)
				return
			}
			if f.identities, err = r.Identities(ctx); err != nil {
				fail(ActionListIdentities, err)
				return
			}
			for k := range f.identities {
				if k >= MaxIdentityReads {
					break
				}
				if set, err := r.IdentityConfigurationSet(ctx, f.identities[k].Name); err == nil {
					f.identities[k].ConfigurationSet = set
				}
			}
			names, err := r.ConfigurationSets(ctx)
			if err != nil {
				fail(ActionListSets, err)
				return
			}
			for _, name := range names {
				ds, err := r.EventDestinations(ctx, name)
				if err != nil {
					fail(ActionEventDestinations, err)
					return
				}
				set := ConfigurationSet{Name: name, Region: region, Destinations: ds}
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
	out := Discovery{Regions: st.Regions, Identities: map[string][]ses.Identity{}}
	res := Result{Accounts: map[string]ses.Account{}, Identities: out.Identities}
	for i, f := range results {
		if f.err != nil {
			return st, Discovery{}, f.err
		}
		region := st.Regions[i]
		res.Accounts[region] = f.account
		out.Identities[region] = f.identities
		out.ConfigurationSets = append(out.ConfigurationSets, f.sets...)
	}
	q := store.New(c.Pool)
	for region, a := range res.Accounts {
		ids, err := json.Marshal(res.Identities[region])
		if err != nil {
			return st, Discovery{}, fmt.Errorf("connection: encode identities: %w", err)
		}
		if err := q.UpsertProviderRegionHealth(ctx, store.UpsertProviderRegionHealthParams{
			ConnectionID: st.ID, Region: region, Production: a.Production, SendingEnabled: a.SendingEnabled,
			EnforcementStatus: Enforcement(a.EnforcementStatus),
			SentLast24h:       int64(max(a.SentLast24Hours, 0)), Max24hSend: int64(max(a.Max24HourSend, 0)),
			MaxSendRate: max(a.MaxSendRate, 0), Identities: ids,
		}); err != nil {
			return st, Discovery{}, fmt.Errorf("connection: store health: %w", err)
		}
	}
	return st, out, nil
}

// Publishing is one configuration set of one region as stored in
// provider_setups.event_destinations.
type Publishing struct {
	ConfigurationSet string                 `json:"configuration_set"`
	Region           string                 `json:"region"`
	Destinations     []ses.EventDestination `json:"destinations"`
}

// SetEventStream reads where each of sets publishes in the regions of the
// connection id and the message count of queue, then stores the stream
// and the connection the jobs role reads. It answers the stored
// connection and the queue's message count.
func (c *Checker) SetEventStream(ctx context.Context, id, route, queue string, sets []string) (store.ProviderSetup, int, error) {
	st, err := c.Setup(ctx, id)
	if err != nil {
		return st, 0, err
	}
	if !Verified(st) {
		return st, 0, ErrNotVerified
	}
	if st.QueueUrl != nil {
		return st, 0, ErrHasStream
	}
	var names []string
	for _, n := range sets {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	var pubs []Publishing
	for _, name := range names {
		seen := false
		for _, region := range st.Regions {
			r, err := c.AWS.Reader(ctx, Access(st), region)
			if err != nil {
				return st, 0, fmt.Errorf("connection: reader: %w", err)
			}
			ds, err := r.EventDestinations(ctx, name)
			if ses.IsNotFound(err) {
				continue
			}
			if err != nil {
				return st, 0, AWSError{Action: ActionEventDestinations, Region: region, Set: name, Err: err}
			}
			seen = true
			pubs = append(pubs, Publishing{ConfigurationSet: name, Region: region, Destinations: ds})
		}
		if !seen {
			return st, 0, NoSetError{Set: name, Regions: st.Regions}
		}
	}
	queueRegion := QueueRegion(queue)
	r, err := c.AWS.Reader(ctx, Access(st), queueRegion)
	if err != nil {
		return st, 0, fmt.Errorf("connection: reader: %w", err)
	}
	depth, err := r.QueueDepth(ctx, queue)
	if err != nil {
		return st, 0, QueueError{err}
	}
	stored, err := json.Marshal(pubs)
	if err != nil {
		return st, 0, fmt.Errorf("connection: encode destinations: %w", err)
	}
	if err := pgx.BeginFunc(ctx, c.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.SetProviderEventStream(ctx, store.SetProviderEventStreamParams{
			ID: st.ID, EventRoute: &route, QueueUrl: &queue, ConfigurationSets: names, EventDestinations: stored, MessagesInQueue: int32p(depth),
		}); err != nil {
			return fmt.Errorf("connection: store event stream: %w", err)
		}
		if err := q.InsertProviderConnection(ctx, store.InsertProviderConnectionParams{
			ID: st.ID, Provider: st.Provider, AccountID: st.AccountID, Region: &queueRegion,
			RoleArn: st.RoleArn, ExternalID: &st.ExternalID, QueueUrl: &queue,
		}); err != nil {
			return fmt.Errorf("connection: store connection: %w", err)
		}
		return nil
	}); err != nil {
		return st, 0, err
	}
	st, err = c.Setup(ctx, id)
	return st, depth, err
}

// PollStream reads the message count of the event queue of the
// connection id from Amazon SQS and stores it, or answers the last count
// read when that fails, with when it was read.
func (c *Checker) PollStream(ctx context.Context, id string, now time.Time) (store.ProviderSetup, int, time.Time, error) {
	st, err := c.Setup(ctx, id)
	if err != nil {
		return st, 0, time.Time{}, err
	}
	if st.QueueUrl == nil {
		return st, 0, time.Time{}, ErrNoStream
	}
	depth, polled := int(store.Deref(st.MessagesInQueue)), st.QueuePolledAt.Time
	if r, err := c.AWS.Reader(ctx, Access(st), QueueRegion(*st.QueueUrl)); err == nil {
		if n, err := r.QueueDepth(ctx, *st.QueueUrl); err == nil {
			if err := store.New(c.Pool).SetProviderQueueDepth(ctx, store.SetProviderQueueDepthParams{ID: st.ID, MessagesInQueue: int32p(n)}); err != nil {
				return st, 0, time.Time{}, fmt.Errorf("connection: store queue depth: %w", err)
			}
			depth, polled = n, now.UTC()
		}
	}
	return st, depth, polled, nil
}

// Stream is what the event stream of a connection publishes and read:
// its publishing, the events of the last day and since when it has
// events, its latest events, the latest first, and the outcomes of the
// messages its events told of.
type Stream struct {
	Publishing []Publishing
	Stats      store.ProviderStreamStatsRow
	Latest     []store.DeliveryEvent
	Outcomes   store.ProviderMessageOutcomesRow
}

// ReadStream reads the event stream of st as of now.
func (c *Checker) ReadStream(ctx context.Context, st store.ProviderSetup, now time.Time) (Stream, error) {
	var out Stream
	if err := json.Unmarshal(st.EventDestinations, &out.Publishing); err != nil {
		return out, fmt.Errorf("connection: decode destinations: %w", err)
	}
	q := store.New(c.Pool)
	var err error
	if out.Stats, err = q.ProviderStreamStats(ctx, store.ProviderStreamStatsParams{ConnectionID: st.ID, Since: store.Time(now.Add(-24 * time.Hour))}); err != nil {
		return out, fmt.Errorf("connection: stream stats: %w", err)
	}
	if out.Latest, err = q.LatestDeliveryEvents(ctx, store.LatestDeliveryEventsParams{ConnectionID: st.ID, Limit: 10}); err != nil {
		return out, fmt.Errorf("connection: latest events: %w", err)
	}
	if out.Outcomes, err = q.ProviderMessageOutcomes(ctx, st.ID); err != nil {
		return out, fmt.Errorf("connection: message outcomes: %w", err)
	}
	return out, nil
}

// CheckNow reruns the checks of the connected connection id and answers
// it as stored after the run.
func (c *Checker) CheckNow(ctx context.Context, id string) (store.ProviderSetup, error) {
	st, err := c.Setup(ctx, id)
	if err != nil {
		return st, err
	}
	if !Connected(st) {
		return st, ErrNotConnected
	}
	if _, err := c.Recheck(ctx, st, TriggerVerifyNow); err != nil {
		return st, err
	}
	return c.Setup(ctx, id)
}

// Disconnect stops reading the connection id of account; nothing changes
// in AWS.
func (c *Checker) Disconnect(ctx context.Context, id, account string) error {
	st, err := c.Setup(ctx, id)
	if err != nil {
		return err
	}
	if st.AccountID == nil || *st.AccountID != account {
		return ErrWrongAccount
	}
	return pgx.BeginFunc(ctx, c.Pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.DisconnectProviderSetup(ctx, st.ID); err != nil {
			return fmt.Errorf("connection: disconnect: %w", err)
		}
		if err := q.DisconnectProviderConnection(ctx, st.ID); err != nil {
			return fmt.Errorf("connection: disconnect: %w", err)
		}
		return nil
	})
}
