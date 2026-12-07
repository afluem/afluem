package connection_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/partitions"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/store"
)

func TestARNs(t *testing.T) {
	for in, want := range map[string]string{
		"arn:aws:sts::111122223333:assumed-role/afluem/i-0abc":     "arn:aws:iam::111122223333:role/afluem",
		"arn:aws-cn:sts::111122223333:assumed-role/afluem/session": "arn:aws-cn:iam::111122223333:role/afluem",
		"arn:aws:iam::111122223333:user/afluem":                    "arn:aws:iam::111122223333:user/afluem",
		"arn:aws:sts::111122223333:federated-user/afluem":          "arn:aws:sts::111122223333:federated-user/afluem",
	} {
		if got := connection.RoleOf(in); got != want {
			t.Errorf("RoleOf(%q) = %q", in, got)
		}
	}
	if got := connection.AccountOf("arn:aws:iam::111122223333:role/afluem"); got != "111122223333" {
		t.Errorf("AccountOf = %q", got)
	}
	for in, want := range map[string]string{
		"https://sqs.eu-west-1.amazonaws.com/123456789012/q": "eu-west-1",
		"https://sqs.amazonaws.com/123456789012/q":           "",
		"https://example.net/q":                              "",
	} {
		if got := connection.QueueRegion(in); got != want {
			t.Errorf("QueueRegion(%q) = %q", in, got)
		}
	}
	for in, want := range map[string]string{"": "healthy", "healthy": "healthy", "probation": "probation", "shutdown": "shutdown", "disabled": "probation"} {
		if got := connection.Enforcement(in); got != want {
			t.Errorf("Enforcement(%q) = %q", in, got)
		}
	}
}

type countingAWS struct {
	*connectiontest.AWS
	err error
}

func (c countingAWS) CallerIdentity(ctx context.Context, region string) (string, error) {
	if c.err != nil {
		return "", c.err
	}
	return c.AWS.CallerIdentity(ctx, region)
}

func TestPrincipal(t *testing.T) {
	fake := connectiontest.New()
	configured := &connection.Principal{ARN: "arn:aws:iam::111122223333:role/afluem", AWS: fake}
	if arn, err := configured.Get(t.Context()); err != nil || arn != "arn:aws:iam::111122223333:role/afluem" || fake.Count("sts:GetCallerIdentity") != 0 {
		t.Errorf("configured: %q %v", arn, err)
	}

	asked := &connection.Principal{AWS: fake}
	for range 3 {
		arn, err := asked.Get(t.Context())
		if err != nil || arn != "arn:aws:iam::123456789012:role/afluem-instance" {
			t.Fatalf("from STS: %q %v", arn, err)
		}
	}
	if n := fake.Count("sts:GetCallerIdentity"); n != 1 {
		t.Errorf("sts:GetCallerIdentity called %d times, want 1", n)
	}

	failing := &connection.Principal{AWS: countingAWS{AWS: fake, err: errors.New("no credentials")}}
	if _, err := failing.Get(t.Context()); !errors.Is(err, connection.ErrNoPrincipal) {
		t.Errorf("without credentials: %v", err)
	}
	if _, err := (&connection.Principal{}).Get(t.Context()); !errors.Is(err, connection.ErrNoPrincipal) {
		t.Errorf("without AWS: %v", err)
	}
}

func TestProbe(t *testing.T) {
	target := connection.Target{Credentials: connection.CredentialsRole, RoleARN: connectiontest.RoleARN, ExternalID: "afl-ext-1",
		Regions: []string{"eu-west-1"}, QueueURL: "https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events"}

	fake := connectiontest.New()
	res := connection.Probe(t.Context(), fake, target)
	if !res.Passed() || res.AccountID != connectiontest.Account || res.QueueDepth == nil || *res.QueueDepth != 12 {
		t.Fatalf("result %+v", res)
	}
	if fake.Count("ses:GetAccount") != 1 || fake.Count("sqs:GetQueueAttributes") != 1 {
		t.Errorf("calls %v; want SES in eu-west-1 and the queue once in us-east-1", fake.Calls)
	}
	if _, ok := res.Accounts["us-east-1"]; ok {
		t.Errorf("read SES in the queue's region, outside the connection's regions")
	}

	refused := connectiontest.New()
	refused.Denied["sts:AssumeRole"] = true
	res = connection.Probe(t.Context(), refused, target)
	if res.Passed() || res.AccountID != "" || len(res.Checks) != 1 || res.Checks[0].ID != "assume" || res.Checks[0].Status != connection.StatusFail {
		t.Fatalf("refused role %+v", res)
	}
	if refused.Count("ses:GetAccount") != 0 {
		t.Errorf("read SES without a role")
	}

	denied := connectiontest.New()
	denied.Denied["sqs:GetQueueAttributes"] = true
	res = connection.Probe(t.Context(), denied, target)
	last := res.Checks[len(res.Checks)-1]
	if res.Passed() || last.Group != connection.GroupEventStream || last.Status != connection.StatusFail {
		t.Fatalf("checks %+v", res.Checks)
	}
	run := connection.Run{Checks: res.Checks}
	if !run.RegionOK("eu-west-1") {
		t.Errorf("a queue failure marked a region")
	}
}

func TestCheckDue(t *testing.T) {
	pool := connectiontest.Database(t)
	ctx := t.Context()
	q := store.New(pool)
	fake := connectiontest.New()
	checker := &connection.Checker{Pool: pool, AWS: fake, Log: slog.New(slog.DiscardHandler)}

	st, err := q.CreateProviderSetup(ctx, store.CreateProviderSetupParams{Provider: ses.Name, ExternalID: "afl-ext-1"})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := q.CreateProviderSetup(ctx, store.CreateProviderSetupParams{Provider: ses.Name, ExternalID: "afl-ext-2"})
	if err != nil {
		t.Fatal(err)
	}
	role, cred, account := connectiontest.RoleARN, connection.CredentialsRole, connectiontest.Account
	if err := q.VerifyProviderSetup(ctx, store.VerifyProviderSetupParams{ID: st.ID, Credentials: &cred, RoleArn: &role, AccountID: &account,
		Regions: []string{"us-east-1"}, EverySeconds: -1}); err != nil {
		t.Fatal(err)
	}
	queue := "https://sqs.us-east-1.amazonaws.com/123456789012/afluem-ses-events"
	if err := q.InsertProviderConnection(ctx, store.InsertProviderConnectionParams{ID: st.ID, Provider: ses.Name, AccountID: &account, Region: new("us-east-1"),
		RoleArn: &role, ExternalID: new("afl-ext-1"), QueueUrl: &queue}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetProviderEventStream(ctx, store.SetProviderEventStreamParams{ID: st.ID, QueueUrl: &queue, ConfigurationSets: []string{}, EventDestinations: []byte("[]")}); err != nil {
		t.Fatal(err)
	}
	region := "us-east-1"
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	messages := map[string]pgtype.UUID{}
	for _, e := range []struct{ typ, rcpt, bounce string }{
		{"delivered", "a@example.org", ""}, {"delivered", "b@example.org", ""}, {"delivered", "c@example.org", ""},
		{"bounced", "d@example.org", "Permanent"}, {"bounced", "e@example.org", "Transient"}, {"complained", "a@example.org", ""},
	} {
		message, ok := messages[e.rcpt]
		if !ok {
			message = pgtype.UUID{Bytes: partitions.NewUUIDv7(now.Time), Valid: true}
			messages[e.rcpt] = message
		}
		p := store.InsertDeliveryEventParams{MessageID: message, ConnectionID: st.ID, Key: e.typ + e.rcpt, Source: ses.Name, Type: e.typ, ProviderMessageID: "m-" + e.rcpt,
			Recipient: e.rcpt, OccurredAt: now, Region: &region}
		if e.bounce != "" {
			p.BounceType = &e.bounce
		}
		if _, err := q.InsertDeliveryEvent(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	n, err := checker.CheckDue(ctx)
	if err != nil || n != 1 {
		t.Fatalf("CheckDue = %d, %v; want the verified connection only", n, err)
	}
	runs, err := q.ListProviderCheckRuns(ctx, store.ListProviderCheckRunsParams{ConnectionID: st.ID, Limit: 10})
	if err != nil || len(runs) != 1 || runs[0].Trigger != connection.TriggerSchedule || !runs[0].Passed {
		t.Fatalf("runs %+v %v", runs, err)
	}
	if none, _ := q.ListProviderCheckRuns(ctx, store.ListProviderCheckRunsParams{ConnectionID: pending.ID, Limit: 10}); len(none) != 0 {
		t.Errorf("checked a pending connection")
	}
	health, err := q.ListProviderRegionHealth(ctx, []pgtype.UUID{st.ID})
	if err != nil || len(health) != 1 {
		t.Fatalf("health %+v %v", health, err)
	}
	h := health[0]
	if !h.Production || h.SentLast24h != 16432 || h.Max24hSend != 100000 || h.BounceRate == nil || *h.BounceRate != 0.2 || h.ComplaintRate == nil || *h.ComplaintRate != 0.2 {
		t.Errorf("health %+v bounce %v complaint %v", h, h.BounceRate, h.ComplaintRate)
	}
	got, err := q.GetProviderSetup(ctx, st.ID)
	if err != nil || got.MessagesInQueue == nil || *got.MessagesInQueue != 12 || time.Until(got.NextCheckAt.Time) < 14*time.Minute {
		t.Errorf("setup %+v %v", got, err)
	}

	if n, err := checker.CheckDue(ctx); err != nil || n != 0 {
		t.Errorf("CheckDue again = %d, %v; want nothing due for 15 minutes", n, err)
	}
}
