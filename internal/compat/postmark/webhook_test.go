package postmark_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/compat/compattest"
	"github.com/afluem/afluem/internal/compat/postmark"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

func record(t *testing.T, payload string) map[string]any {
	t.Helper()
	e, err := webhooks.ParseEvent([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	b, err := postmark.Format{}.Body(e)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheFormatSpeaksPostmarkRecords(t *testing.T) {
	f := postmark.Format{}
	if f.Carries("message.deferred") || !f.Carries("message.unsubscribed") || !f.Carries(webhooks.TypeClicked) {
		t.Fatal("carries")
	}
	const message = "0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f"
	got := record(t, `{"type":"message.returned","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"7","message_id":"`+message+`",
		"recipient":"ana@example.org","from":"billing@example.com","subject":"Receipt","reply":{"code":550,"text":"5.1.1 no such user"}}}`)
	if got["RecordType"] != "Bounce" || got["ID"] != float64(7) || got["Type"] != "HardBounce" || got["TypeCode"] != float64(1) || got["Inactive"] != true ||
		got["Email"] != "ana@example.org" || got["Details"] != "5.1.1 no such user" || got["BouncedAt"] != "2026-12-01T10:00:00Z" || got["MessageID"] != message ||
		got["MessageStream"] != "outbound" {
		t.Fatalf("%v", got)
	}
	got = record(t, `{"type":"message.returned","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"8","message_id":"m","recipient":"ana@example.org","reply":{"code":452,"text":"full"}}}`)
	if got["Type"] != "SoftBounce" || got["Inactive"] != false {
		t.Fatalf("%v", got)
	}
	got = record(t, `{"type":"message.delivered","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"9","message_id":"m","recipient":"ana@example.org","reply":{"code":250,"text":"OK"}}}`)
	if got["RecordType"] != "Delivery" || got["Recipient"] != "ana@example.org" || got["DeliveredAt"] != "2026-12-01T10:00:00Z" || got["Details"] != "OK" {
		t.Fatalf("%v", got)
	}
	got = record(t, `{"type":"message.complained","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"10","message_id":"m","recipient":"ana@example.org"}}`)
	if got["RecordType"] != "SpamComplaint" || got["Type"] != "SpamComplaint" || got["TypeCode"] != float64(100001) {
		t.Fatalf("%v", got)
	}
	got = record(t, `{"type":"message.unsubscribed","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"11","message_id":"m","recipient":"ana@example.org"}}`)
	if got["RecordType"] != "SubscriptionChange" || got["SuppressSending"] != true || got["SuppressionReason"] != "ManualSuppression" {
		t.Fatalf("%v", got)
	}
	got = record(t, `{"type":"message.clicked","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org","url":"https://example.com/a","ip":"203.0.113.7","user_agent":"Mail"}}`)
	if got["RecordType"] != "Click" || got["OriginalLink"] != "https://example.com/a" || got["UserAgent"] != "Mail" || got["Geo"].(map[string]any)["IP"] != "203.0.113.7" {
		t.Fatalf("%v", got)
	}
	got = record(t, `{"type":"message.opened","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org"}}`)
	if got["RecordType"] != "Open" || got["FirstOpen"] != false || got["ReceivedAt"] != "2026-12-01T10:00:00Z" {
		t.Fatalf("%v", got)
	}
}

func TestTheFormatAuthenticatesWithBasicAuth(t *testing.T) {
	f := postmark.Format{}
	secret, shown, err := f.NewSecret()
	if err != nil || secret != shown || !strings.HasPrefix(secret, "afluem:") || len(secret) < 40 {
		t.Fatalf("%q %q %v", secret, shown, err)
	}
	hs, err := f.Headers("msg_1", secret, time.Now(), []byte(`{}`))
	if err != nil || len(hs) != 1 || hs[0].Name != "Authorization" || hs[0].Value != "Basic "+base64.StdEncoding.EncodeToString([]byte(secret)) {
		t.Fatalf("%v %v", hs, err)
	}
}

func TestAnEndpointReceivesBasicAuthThatTheTriesDoNotStore(t *testing.T) {
	in := compattest.Start(t, compattest.Options{})
	ctx := t.Context()
	got := make(chan *http.Request, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got <- r }))
	defer srv.Close()
	w, secret, err := webhooks.Create(ctx, in.Pool, in.Box, srv.URL+"/hooks", []string{"message.*"}, postmark.Name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := webhooks.Create(ctx, in.Pool, in.Box, srv.URL+"/x", []string{"message.deferred"}, postmark.Name, time.Now()); !errors.As(err, new(webhooks.EventFormatError)) {
		t.Fatalf("a deferral endpoint: %v", err)
	}
	if _, err := in.Pool.Exec(ctx, `INSERT INTO webhook_deliveries (webhook_id, event_id, event_type, payload, next_attempt_at, created_at, expires_at)
		VALUES ($1, 1, 'message.delivered', '{"type":"message.delivered","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"1","message_id":"m","recipient":"ana@example.org"}}', now(), now(), now() + interval '1 day')`, w.ID); err != nil {
		t.Fatal(err)
	}
	due, err := store.New(in.Pool).ClaimWebhookDeliveries(ctx, store.ClaimWebhookDeliveriesParams{
		WebhookID: w.ID, Now: pgtype.Timestamptz{Time: time.Now().Add(time.Minute), Valid: true}, LeaseSeconds: 60, Max: 10,
	})
	if err != nil || len(due) != 1 {
		t.Fatalf("%d due, %v", len(due), err)
	}
	sender := &webhooks.Sender{Pool: in.Pool, Secrets: in.Box, Client: srv.Client(), Log: slog.New(slog.DiscardHandler), Now: time.Now}
	if _, err := sender.Deliver(ctx, due[0], false); err != nil {
		t.Fatal(err)
	}
	r := <-got
	user, password, ok := r.BasicAuth()
	if !ok || user+":"+password != secret || user != postmark.User {
		t.Fatalf("basic auth %q %q %v, want %q", user, password, ok, secret)
	}
	var stored string
	if err := in.Pool.QueryRow(ctx, `SELECT request_headers::text FROM webhook_attempts`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, password) || !strings.Contains(stored, "[redacted]") {
		t.Fatalf("the try stores %s", stored)
	}
}
