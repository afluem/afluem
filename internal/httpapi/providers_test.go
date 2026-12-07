package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/auth"
	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/store"
)

const (
	testPrincipal = "arn:aws:iam::111122223333:role/afluem"
	testQueue     = "https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events"
)

type api struct {
	t      *testing.T
	h      http.Handler
	aws    *connectiontest.AWS
	pool   *pgxpool.Pool
	cookie *http.Cookie
}

// signIn creates the first admin, or logs in as it when another handler
// of the test already did, and keeps the session cookie.
func (a *api) signIn() {
	a.t.Helper()
	for _, path := range []string{"/v1/auth/signup", "/v1/auth/login"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"email":"ana@example.com","password":"correct horse battery"}`))
		req.Header.Set("Content-Type", "application/json")
		a.h.ServeHTTP(rec, req)
		for _, c := range rec.Result().Cookies() {
			if c.Name == auth.CookieName && c.Value != "" {
				a.cookie = c
				return
			}
		}
		if rec.Code != http.StatusForbidden {
			a.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	a.t.Fatal("neither sign up nor log in gave a session")
}

func newAPI(t *testing.T, pool *pgxpool.Pool) *api {
	fake := connectiontest.New()
	return &api{t: t, aws: fake, pool: pool, h: New(Deps{
		Pool: pool, AWS: fake, Principal: &connection.Principal{ARN: testPrincipal},
	})}
}

func (a *api) do(method, path, body string, want int, out any) {
	a.t.Helper()
	rec := httptest.NewRecorder()
	if a.cookie == nil {
		a.signIn()
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://"+req.Host)
	if a.cookie != nil {
		req.AddCookie(a.cookie)
	}
	a.h.ServeHTTP(rec, req)
	if rec.Code != want {
		a.t.Fatalf("%s %s: %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	if want >= 400 && rec.Header().Get("Content-Type") != "application/problem+json" {
		a.t.Fatalf("%s %s: %d without problem details", method, path, rec.Code)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			a.t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
		}
	}
}

func (a *api) create() ProviderConnection {
	a.t.Helper()
	var c ProviderConnection
	a.do(http.MethodPost, "/v1/providers", `{"provider":"amazon_ses","mode":"observe"}`, http.StatusCreated, &c)
	return c
}

func (a *api) verify(id, account string, want int) ProviderAccessCheck {
	a.t.Helper()
	var out ProviderAccessCheck
	a.do(http.MethodPost, "/v1/providers/"+id+"/verify",
		`{"credentials":"role","role_arn":"arn:aws:iam::`+account+`:role/afluem-observe","regions":["us-east-1","eu-west-1","us-east-1"]}`, want, &out)
	return out
}

func (a *api) putStream(id string, want int) ProviderEventStream {
	a.t.Helper()
	var out ProviderEventStream
	a.do(http.MethodPut, "/v1/providers/"+id+"/event-stream",
		`{"route":"sns","queue_url":"`+testQueue+`","configuration_sets":["prod-transactional","prod-marketing"]}`, want, &out)
	return out
}

func (a *api) connect(account string) ProviderConnection {
	a.t.Helper()
	c := a.create()
	a.verify(c.Id, account, http.StatusOK)
	a.putStream(c.Id, http.StatusOK)
	return c
}

func checkOf(groups []ProviderCheckGroup, id string) *ProviderCheck {
	for _, g := range groups {
		for _, c := range g.Checks {
			if c.Id == id {
				return &c
			}
		}
	}
	return nil
}

func TestProviders(t *testing.T) {
	pool := connectiontest.Database(t)

	t.Run("create", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.create()
		other := a.create()
		if c.Status != ProviderConnectionStatusPending || c.Mode != ProviderModeObserve || c.Provider != ProviderKindAmazonSes ||
			c.PrincipalArn != testPrincipal || c.AccountId != nil || c.RoleArn != nil {
			t.Errorf("connection %+v", c)
		}
		if !strings.HasPrefix(c.ExternalId, "afl-ext-") || len(c.ExternalId) != len("afl-ext-")+24 || c.ExternalId == other.ExternalId {
			t.Errorf("external IDs %q and %q", c.ExternalId, other.ExternalId)
		}

		noPrincipal := &api{t: t, h: New(Deps{Pool: pool, AWS: a.aws, Principal: &connection.Principal{}})}
		noPrincipal.do(http.MethodPost, "/v1/providers", `{"provider":"amazon_ses","mode":"observe"}`, http.StatusServiceUnavailable, nil)
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/event-stream", "", http.StatusNotFound, nil)
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/discovery", "", http.StatusConflict, nil)
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/check", "", http.StatusConflict, nil)
		a.do(http.MethodGet, "/v1/providers/prv_01", "", http.StatusNotFound, nil)
		a.do(http.MethodGet, "/v1/providers/0193a4c2-7d3e-7000-8000-000000000000", "", http.StatusNotFound, nil)
	})

	t.Run("verify passing", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.create()
		res := a.verify(c.Id, "210000000001", http.StatusOK)
		if !res.Passed || res.AccountId == nil || *res.AccountId != "210000000001" || res.RoleArn == nil {
			t.Fatalf("result %+v", res)
		}
		assume, refused := checkOf(res.Groups, "assume"), checkOf(res.Groups, "refused")
		if assume == nil || assume.Status != CheckStatusOk || refused == nil || refused.Status != CheckStatusOk || *refused.Value != "AccessDenied" {
			t.Errorf("role checks %+v %+v", assume, refused)
		}
		for _, action := range []string{"ses:GetAccount", "ses:ListEmailIdentities", "ses:GetEmailIdentity", "ses:ListConfigurationSets", "ses:GetConfigurationSetEventDestinations"} {
			if c := checkOf(res.Groups, action); c == nil || c.Status != CheckStatusOk {
				t.Errorf("%s: %+v", action, c)
			}
		}
		if v := checkOf(res.Groups, "ses:GetAccount").Value; v == nil || *v != "us-east-1, eu-west-1" {
			t.Errorf("GetAccount regions %v", v)
		}
		if a.aws.Count("ses:GetAccount") != 2 {
			t.Errorf("duplicate region called twice: %v", a.aws.Calls)
		}

		var d ProviderConnectionDetail
		a.do(http.MethodGet, "/v1/providers/"+c.Id, "", http.StatusOK, &d)
		if d.Status != ProviderConnectionStatusPending || d.RoleArn == nil || len(d.Regions) != 2 || len(d.Checks) != 1 ||
			d.Checks[0].Trigger != ProviderCheckRunTriggerConnect || d.Checks[0].Passed != d.Checks[0].Total {
			t.Fatalf("detail %+v", d)
		}
		us := d.Regions[0]
		if us.Region != "us-east-1" || !us.Production || us.SentLast24h != 16432 || us.Max24hSend != 100000 || us.MaxSendRate != 50 ||
			us.Health != CheckStatusOk || us.BounceRate == nil || *us.BounceRate != 0 || us.QueueLagSeconds != nil {
			t.Errorf("us-east-1 %+v", us)
		}
		if eu := d.Regions[1]; eu.Production || eu.Max24hSend != 200 {
			t.Errorf("eu-west-1 %+v", eu)
		}

		again := a.create()
		a.verify(again.Id, "210000000001", http.StatusConflict)
	})

	t.Run("verify refused without the external ID", func(t *testing.T) {
		a := newAPI(t, pool)
		a.aws.AcceptsWithoutExternalID = true
		c := a.create()
		res := a.verify(c.Id, "210000000002", http.StatusOK)
		refused := checkOf(res.Groups, "refused")
		if res.Passed || refused == nil || refused.Status != CheckStatusFail || !strings.Contains(*refused.Detail, c.ExternalId) {
			t.Fatalf("result %+v, refused %+v", res, refused)
		}
		var d ProviderConnectionDetail
		a.do(http.MethodGet, "/v1/providers/"+c.Id, "", http.StatusOK, &d)
		if d.RoleArn != nil || d.AccountId != nil || len(d.Regions) != 0 || len(d.Checks) != 1 || d.Checks[0].Passed == d.Checks[0].Total {
			t.Errorf("a role that accepts calls without the external ID was stored: %+v", d)
		}
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/discovery", "", http.StatusConflict, nil)

		a.aws.AcceptsWithoutExternalID = false
		if res := a.verify(c.Id, "210000000002", http.StatusOK); !res.Passed {
			t.Errorf("verify again: %+v", res)
		}
	})

	t.Run("verify with a missing permission", func(t *testing.T) {
		a := newAPI(t, pool)
		a.aws.Denied["ses:GetAccount"] = true
		c := a.create()
		res := a.verify(c.Id, "210000000003", http.StatusOK)
		failed := checkOf(res.Groups, "ses:GetAccount")
		if res.Passed || failed == nil || failed.Status != CheckStatusFail || failed.Title != "ses:GetAccount is denied in us-east-1, eu-west-1" ||
			!strings.Contains(*failed.Detail, "Add ses:GetAccount to the policy of afluem-observe") || *failed.Value != "AccessDenied" {
			t.Fatalf("result %+v, check %+v", res, failed)
		}
		if ok := checkOf(res.Groups, "ses:ListEmailIdentities"); ok == nil || ok.Status != CheckStatusOk {
			t.Errorf("other actions %+v", ok)
		}
		var d ProviderConnectionDetail
		a.do(http.MethodGet, "/v1/providers/"+c.Id, "", http.StatusOK, &d)
		if len(d.Checks) != 1 || len(d.Checks[0].Failures) != 1 || d.Checks[0].Failures[0].Action != "ses:GetAccount" ||
			d.Checks[0].Failures[0].Detail != "The quota, the max send rate and production access will not show." {
			t.Errorf("checks %+v", d.Checks)
		}
	})

	t.Run("instance credentials", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.create()
		var res ProviderAccessCheck
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/verify", `{"credentials":"instance","regions":["us-east-1"]}`, http.StatusOK, &res)
		instance := checkOf(res.Groups, "instance")
		if !res.Passed || res.RoleArn != nil || *res.AccountId != connectiontest.Account || instance == nil ||
			instance.Title != "Called as arn:aws:iam::123456789012:role/afluem-instance" {
			t.Errorf("result %+v %+v", res, instance)
		}
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/disconnect", `{"account_id":"123456789012"}`, http.StatusNoContent, nil)
	})

	t.Run("discovery", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.create()
		a.verify(c.Id, "210000000004", http.StatusOK)
		var d ProviderDiscovery
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/discovery", "", http.StatusOK, &d)
		if len(d.Regions) != 2 || len(d.Identities) != 3 || len(d.ConfigurationSets) != 2 {
			t.Fatalf("discovery %+v", d)
		}
		id := d.Identities[0]
		if id.Name != "example.net" || id.Region != "us-east-1" || id.Status != ProviderIdentityStatusVerified || id.DefaultConfigurationSet == nil || *id.DefaultConfigurationSet != "prod-transactional" {
			t.Errorf("identity %+v", id)
		}
		if d.Identities[2].Region != "eu-west-1" || d.Identities[2].Status != ProviderIdentityStatusPending {
			t.Errorf("eu identity %+v", d.Identities[2])
		}
		set := d.ConfigurationSets[0]
		if set.Name != "prod-transactional" || set.DefaultFor != 1 || !slices.Equal(set.EventDestinations, []string{"SNS ses-events"}) {
			t.Errorf("set %+v", set)
		}
		if marketing := d.ConfigurationSets[1]; marketing.DefaultFor != 0 || len(marketing.EventDestinations) != 0 {
			t.Errorf("set %+v", marketing)
		}

		a.aws.Denied["ses:ListConfigurationSets"] = true
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/discovery", "", http.StatusBadGateway, nil)
	})

	t.Run("event stream", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.create()
		a.putStream(c.Id, http.StatusConflict)
		a.verify(c.Id, "210000000005", http.StatusOK)
		a.do(http.MethodPut, "/v1/providers/"+c.Id+"/event-stream",
			`{"route":"sns","queue_url":"`+testQueue+`","configuration_sets":["staging"]}`, http.StatusUnprocessableEntity, nil)
		a.do(http.MethodPut, "/v1/providers/"+c.Id+"/event-stream",
			`{"route":"sns","queue_url":"https://sqs.us-east-1.amazonaws.com/123456789012/missing","configuration_sets":["prod-transactional"]}`, http.StatusUnprocessableEntity, nil)

		s := a.putStream(c.Id, http.StatusOK)
		if s.QueueName != "afluem-ses-events" || s.MessagesInQueue != 12 || s.Route != ProviderEventRouteSns || s.Events24h != 0 || s.FirstEventAt != nil ||
			!slices.Equal(s.EventTypes, []ProviderEventType{"SEND", "BOUNCE", "COMPLAINT", "DELIVERY"}) || len(s.Publishing) != 2 {
			t.Fatalf("stream %+v", s)
		}
		if p := s.Publishing[0]; p.ConfigurationSet != "prod-transactional" || !slices.Equal(p.Routes, []ProviderEventRoute{"sns"}) {
			t.Errorf("publishing %+v", p)
		}
		if p := s.Publishing[1]; p.ConfigurationSet != "prod-marketing" || len(p.Routes) != 0 {
			t.Errorf("publishing %+v", p)
		}
		a.putStream(c.Id, http.StatusConflict)

		q := store.New(pool)
		var id pgtype.UUID
		_ = id.Scan(c.Id)
		conns, err := q.ListActiveProviderConnections(t.Context())
		if err != nil || !slices.ContainsFunc(conns, func(pc store.ProviderConnection) bool {
			return pc.ID == id && store.Deref(pc.QueueUrl) == testQueue && store.Deref(pc.Region) == "us-east-1"
		}) {
			t.Fatalf("the worker does not read it: %v %+v", err, conns)
		}

		now := time.Now()
		region, set, identity := "us-east-1", "prod-transactional", "example.net"
		messages := map[string]pgtype.UUID{}
		for i, e := range []struct{ typ, rcpt string }{{"accepted", "lena@example.org"}, {"delivered", "lena@example.org"}, {"bounced", "nobody@example.org"}} {
			at := pgtype.Timestamptz{Time: now.Add(time.Duration(i-5) * time.Second), Valid: true}
			message, ok := messages[e.rcpt]
			if !ok {
				message = pgtype.UUID{Bytes: partitions.NewUUIDv7(now), Valid: true}
				messages[e.rcpt] = message
			}
			if _, err := q.InsertDeliveryEvent(t.Context(), store.InsertDeliveryEventParams{
				MessageID: message, ConnectionID: id, Key: e.typ + e.rcpt, Source: "ses", Type: e.typ, ProviderMessageID: "m-" + e.rcpt, Recipient: e.rcpt, OccurredAt: at,
				Region: &region, ConfigurationSet: &set, Identity: &identity,
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := q.InsertMessage(t.Context(), store.InsertMessageParams{ID: message, ConnectionID: id, ProviderMessageID: "m-" + e.rcpt, Recipient: e.rcpt,
				State: e.typ, External: true, EventAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		_, _ = pool.Exec(t.Context(), `UPDATE messages SET state = 'delivered' WHERE recipient = 'lena@example.org' AND connection_id = $1`, id)

		a.aws.Queues[testQueue] = 3
		var got ProviderEventStream
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/event-stream", "", http.StatusOK, &got)
		if got.MessagesInQueue != 3 || got.Events24h != 3 || got.FirstEventAt == nil || len(got.Events) != 3 || got.LagSeconds < 2 ||
			got.SinceFirstEvent != (OutcomeCounts{Sent: 2, Delivered: 1, Returned: 1}) {
			t.Fatalf("stream %+v", got)
		}
		latest := got.Events[0]
		if latest.Type != ProviderEventTypeBOUNCE || latest.Status == nil || *latest.Status != MessageStatusReturned || latest.Recipient != "n***@example.org" ||
			*latest.ConfigurationSet != "prod-transactional" || *latest.Identity != "example.net" {
			t.Errorf("latest event %+v", latest)
		}
		if got.Events[2].Type != ProviderEventTypeSEND || got.Events[2].Status != nil {
			t.Errorf("send event %+v", got.Events[2])
		}

		a.aws.Denied["sqs:GetQueueAttributes"] = true
		a.do(http.MethodGet, "/v1/providers/"+c.Id+"/event-stream", "", http.StatusOK, &got)
		if got.MessagesInQueue != 3 {
			t.Errorf("a failed read lost the last count: %d", got.MessagesInQueue)
		}
	})

	t.Run("list, get and check", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.connect("210000000006")
		pending := a.create()

		var page ProviderRegionList
		a.do(http.MethodGet, "/v1/providers?limit=100", "", http.StatusOK, &page)
		var mine []ProviderRegion
		for _, r := range page.Data {
			if r.ConnectionId == pending.Id {
				t.Errorf("a pending connection is listed")
			}
			if r.ConnectionId == c.Id {
				mine = append(mine, r)
			}
		}
		if len(mine) != 2 || mine[0].AccountId != "210000000006" || mine[0].QueueLagSeconds == nil || mine[0].Health != CheckStatusOk {
			t.Fatalf("rows %+v", mine)
		}

		var first ProviderRegionList
		a.do(http.MethodGet, "/v1/providers?limit=1", "", http.StatusOK, &first)
		if len(first.Data) != 1 || !first.HasMore || first.NextCursor == nil || first.Total != page.Total {
			t.Fatalf("first page %+v", first)
		}
		var second ProviderRegionList
		a.do(http.MethodGet, "/v1/providers?limit=1&cursor="+*first.NextCursor, "", http.StatusOK, &second)
		if len(second.Data) != 1 || second.Data[0] == first.Data[0] {
			t.Errorf("second page %+v", second)
		}
		a.do(http.MethodGet, "/v1/providers?cursor=@@", "", http.StatusBadRequest, nil)

		var d ProviderConnectionDetail
		a.do(http.MethodGet, "/v1/providers/"+c.Id, "", http.StatusOK, &d)
		if d.Status != ProviderConnectionStatusConnected || d.EventStream == nil || d.EventStream.MessagesInQueue != 12 {
			t.Fatalf("detail %+v", d)
		}
		caps := map[ProviderCapabilityId]ProviderCapabilityState{}
		for _, cp := range d.Capabilities {
			caps[cp.Id] = cp.State
		}
		if _, ok := caps["send"]; ok || caps["events"] != "on" || caps["account_health"] != "on" || len(caps) != 3 {
			t.Errorf("capabilities %v", caps)
		}

		a.aws.Denied["sqs:GetQueueAttributes"] = true
		var checked ProviderConnectionDetail
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/check", "", http.StatusOK, &checked)
		last := checked.Checks[len(checked.Checks)-1]
		if len(checked.Checks) != 2 || last.Trigger != ProviderCheckRunTriggerVerifyNow || len(last.Failures) != 1 || last.Failures[0].Action != "sqs:GetQueueAttributes" {
			t.Fatalf("checks %+v", checked.Checks)
		}
		for _, cp := range checked.Capabilities {
			if cp.Id == "events" && cp.State != "not_granted" {
				t.Errorf("events %s", cp.State)
			}
		}
		if checked.Regions[0].Health != CheckStatusOk {
			t.Errorf("a queue failure in us-east-1 marked the region: %+v", checked.Regions[0])
		}
	})

	t.Run("disconnect", func(t *testing.T) {
		a := newAPI(t, pool)
		c := a.connect("210000000007")
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/disconnect", `{"account_id":"210000000008"}`, http.StatusUnprocessableEntity, nil)
		a.do(http.MethodGet, "/v1/providers/"+c.Id, "", http.StatusOK, nil)

		calls := len(a.aws.Calls)
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/disconnect", `{"account_id":"210000000007"}`, http.StatusNoContent, nil)
		if len(a.aws.Calls) != calls {
			t.Errorf("disconnect called AWS: %v", a.aws.Calls[calls:])
		}
		a.do(http.MethodGet, "/v1/providers/"+c.Id, "", http.StatusNotFound, nil)
		a.do(http.MethodPost, "/v1/providers/"+c.Id+"/disconnect", `{"account_id":"210000000007"}`, http.StatusNotFound, nil)

		var id pgtype.UUID
		_ = id.Scan(c.Id)
		conns, err := store.New(pool).ListActiveProviderConnections(t.Context())
		if err != nil || slices.ContainsFunc(conns, func(pc store.ProviderConnection) bool { return pc.ID == id }) {
			t.Errorf("the worker still reads it: %v", err)
		}

		pending := a.create()
		a.do(http.MethodPost, "/v1/providers/"+pending.Id+"/disconnect", `{"account_id":"210000000007"}`, http.StatusUnprocessableEntity, nil)
	})
}
