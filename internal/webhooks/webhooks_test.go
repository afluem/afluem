package webhooks_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/retention"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

func TestSignFollowsStandardWebhooks(t *testing.T) {
	got, err := webhooks.Sign("whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", "msg_p5jXN8AQM9LWM0D4loKWxJek", 1614265330, []byte(`{"test": 2432232314}`))
	if err != nil || got != "v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=" {
		t.Fatalf("Sign = %q, %v", got, err)
	}
}

func TestSafeClientRefusesBlockedAddresses(t *testing.T) {
	always := []string{"127.0.0.1", "::1", "169.254.169.254", "fe80::1", "0.0.0.0", "::", "224.0.0.1", "ff02::1", "::ffff:127.0.0.1"}
	private := []string{"10.0.0.5", "172.16.0.1", "172.31.255.255", "192.168.1.10", "100.64.0.1", "100.127.255.254", "fc00::1", "fd12:3456::1", "::ffff:10.0.0.5"}
	public := []string{"203.0.113.7", "2001:db8::1", "172.32.0.1", "100.128.0.1", "100.63.255.255", "8.8.8.8"}
	for _, allow := range []bool{false, true} {
		for _, addr := range always {
			if !webhooks.Blocked(net.ParseIP(addr), allow) {
				t.Errorf("Blocked(%s, %v) = false", addr, allow)
			}
		}
		for _, addr := range private {
			if webhooks.Blocked(net.ParseIP(addr), allow) == allow {
				t.Errorf("Blocked(%s, %v) = %v", addr, allow, allow)
			}
		}
		for _, addr := range public {
			if webhooks.Blocked(net.ParseIP(addr), allow) {
				t.Errorf("Blocked(%s, %v) = true", addr, allow)
			}
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	resp, err := webhooks.SafeClient(true).Get(srv.URL)
	if err == nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, webhooks.ErrBlockedAddress) {
		t.Fatalf("SafeClient reached %s: %v", srv.URL, err)
	}
	if !errors.Is(webhooks.SafeClient(false).CheckRedirect(nil, nil), http.ErrUseLastResponse) {
		t.Fatal("SafeClient follows redirects")
	}
}

type endpoint struct {
	mu     sync.Mutex
	status []int
	header http.Header
	got    []*http.Request
	bodies [][]byte
	srv    *httptest.Server
}

func newEndpoint(t *testing.T) *endpoint {
	e := &endpoint{header: http.Header{}}
	e.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		defer e.mu.Unlock()
		e.got = append(e.got, r)
		e.bodies = append(e.bodies, b)
		code := http.StatusOK
		if len(e.status) > 0 {
			code, e.status = e.status[0], e.status[1:]
		}
		for k, v := range e.header {
			w.Header()[k] = v
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(e.srv.Close)
	return e
}

type harness struct {
	t      *testing.T
	pool   *pgxpool.Pool
	box    *secrets.Box
	conn   string
	now    time.Time
	sender *webhooks.Sender
	ep     *endpoint
	n      int
}

func newHarness(t *testing.T) *harness {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	var conn pgtype.UUID
	if err := pool.QueryRow(t.Context(), `INSERT INTO provider_connections (provider, account_id, region, external_id, queue_url)
		VALUES ('ses', '123456789012', 'us-east-1', 'ext', 'https://sqs.us-east-1.amazonaws.com/123456789012/q') RETURNING id`).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, pool: pool, box: box, conn: conn.String(), now: time.Now().UTC().Add(2 * time.Second).Truncate(time.Second), ep: newEndpoint(t)}
	h.sender = &webhooks.Sender{Pool: pool, Secrets: box, Client: h.ep.srv.Client(), Log: slog.New(slog.DiscardHandler), PerEndpoint: 10, Concurrency: 2, Lease: time.Minute, Now: func() time.Time { return h.now }}
	return h
}

const testSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"

func (h *harness) webhook(events ...string) string {
	h.t.Helper()
	id := uuid.New()
	sealed, err := h.box.Seal([]byte(testSecret), webhooks.SecretLabel(id.String()))
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.pool.Exec(h.t.Context(), `INSERT INTO webhooks (id, url, events, secret, secret_hint, created_at) VALUES ($1, $2, $3, $4, 'whsec_...SaSw', now())`,
		id, h.ep.srv.URL+"/afluem", events, sealed); err != nil {
		h.t.Fatal(err)
	}
	return id.String()
}

func (h *harness) event(typ delivery.Type) delivery.Event {
	h.t.Helper()
	h.n++
	e := delivery.Event{
		Key: "k" + strconv.Itoa(h.n), Source: "ses", ConnectionID: h.conn, At: h.now, ProviderMessageID: "pm" + strconv.Itoa(h.n),
		Recipient: "ana@example.org", Type: typ, Reply: delivery.Reply{Code: 250, Enhanced: "2.0.0", Text: "OK", RemoteMTA: "mx.example.org"},
		Mail: delivery.Mail{From: "billing@example.com", Subject: "Your invoice"},
	}
	h.store(e)
	return e
}

func (h *harness) store(e delivery.Event) {
	h.t.Helper()
	if err := pgx.BeginFunc(h.t.Context(), h.pool, func(tx pgx.Tx) error {
		_, err := ingest.StoreIn(h.t.Context(), tx, e)
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) deliveries() []store.WebhookDelivery {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT * FROM webhook_deliveries ORDER BY created_at, event_id`)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[store.WebhookDelivery])
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

func (h *harness) once() int {
	h.t.Helper()
	n, err := h.sender.Once(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestEventsReachTheEndpointsThatAskedForThem(t *testing.T) {
	h := newHarness(t)
	all := h.webhook("message.*")
	h.webhook("message.returned")
	off := h.webhook("message.*")
	if _, err := h.pool.Exec(t.Context(), `UPDATE webhooks SET disabled_at = now(), disabled_reason = 'operator' WHERE id = $1`, off); err != nil {
		t.Fatal(err)
	}

	e := h.event(delivery.TypeDelivered)
	h.store(e)
	h.event(delivery.TypeAccepted)
	ds := h.deliveries()
	if len(ds) != 1 || ds[0].WebhookID.String() != all || ds[0].EventType != "message.delivered" || ds[0].State != "queued" {
		t.Fatalf("deliveries %+v", ds)
	}
	if got := h.once(); got != 1 {
		t.Fatalf("sent %d", got)
	}
	if len(h.ep.got) != 1 {
		t.Fatalf("the endpoint got %d requests", len(h.ep.got))
	}
	r, body := h.ep.got[0], h.ep.bodies[0]
	id, ts := r.Header.Get("Webhook-Id"), r.Header.Get("Webhook-Timestamp")
	unix, _ := strconv.ParseInt(ts, 10, 64)
	want, _ := webhooks.Sign(testSecret, id, unix, body)
	if id != ds[0].ID.String() || unix != h.now.Unix() || r.Header.Get("Webhook-Signature") != want || r.Header.Get("Content-Type") != "application/json" || r.URL.Path != "/afluem" {
		t.Fatalf("request headers %v", r.Header)
	}
	var p struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Data      struct {
			EventID   string `json:"event_id"`
			MessageID string `json:"message_id"`
			Recipient string `json:"recipient"`
			From      string `json:"from"`
			Subject   string `json:"subject"`
			Reply     struct {
				Code   int    `json:"code"`
				Server string `json:"server"`
			} `json:"reply"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		t.Fatal(err)
	}
	var messageID string
	_ = h.pool.QueryRow(t.Context(), `SELECT id::text FROM messages WHERE provider_message_id = $1`, e.ProviderMessageID).Scan(&messageID)
	if p.Type != "message.delivered" || !p.Timestamp.Equal(h.now) || p.Data.MessageID != messageID || p.Data.EventID == "" || p.Data.Recipient != "ana@example.org" ||
		p.Data.From != "billing@example.com" || p.Data.Subject != "Your invoice" || p.Data.Reply.Code != 250 || p.Data.Reply.Server != "mx.example.org" {
		t.Fatalf("payload %s", body)
	}
	ds = h.deliveries()
	if ds[0].State != "delivered" || ds[0].Attempts != 1 || ds[0].ResponseCode == nil || *ds[0].ResponseCode != 200 {
		t.Fatalf("after delivery %+v", ds[0])
	}
	var n int
	_ = h.pool.QueryRow(t.Context(), `SELECT count(*) FROM webhook_attempts WHERE response_code = 200 AND response_body = '{"ok":true}' AND request_headers @> '[{"name":"webhook-id"}]'`).Scan(&n)
	if n != 1 {
		t.Fatal("the attempt was not recorded with its request and response")
	}

	h.event(delivery.TypeBounced)
	if got := len(h.deliveries()); got != 3 {
		t.Fatalf("a bounce queued %d deliveries in all, want 3", got)
	}
}

func TestFailingDeliveriesRetryThenDisableTheEndpoint(t *testing.T) {
	h := newHarness(t)
	id := h.webhook("message.*")
	h.ep.status = []int{500, 503, 500, 500, 500, 500}
	h.ep.header.Set("Retry-After", "3600")
	h.event(delivery.TypeDelivered)
	start := h.now

	h.once()
	d := h.deliveries()[0]
	if d.State != "queued" || d.Attempts != 1 || !d.NextAttemptAt.Time.Equal(start.Add(time.Hour)) {
		t.Fatalf("after try 1: %s, %d, next %v", d.State, d.Attempts, d.NextAttemptAt.Time.Sub(start))
	}
	if h.once() != 0 {
		t.Fatal("a delivery went before its next try")
	}
	h.ep.header.Del("Retry-After")
	if _, err := h.sender.Deliver(t.Context(), d, true); err != nil {
		t.Fatal(err)
	}
	if d = h.deliveries()[0]; d.State != "queued" || d.Attempts != 2 || !d.NextAttemptAt.Time.Equal(start.Add(time.Hour)) {
		t.Fatalf("a failed redelivery moved the schedule: %s, %d, next %v", d.State, d.Attempts, d.NextAttemptAt.Time.Sub(start))
	}
	for i, at := range []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour} {
		h.now = start.Add(at)
		if h.once() != 1 {
			t.Fatalf("try %d did not go at %v", i+2, at)
		}
	}
	d = h.deliveries()[0]
	if d.State != "queued" || d.Attempts != 5 {
		t.Fatalf("after try 4: %+v", d)
	}
	var disabled bool
	_ = h.pool.QueryRow(t.Context(), `SELECT disabled_at IS NOT NULL FROM webhooks WHERE id = $1`, id).Scan(&disabled)
	if disabled {
		t.Fatal("disabled before the last try")
	}
	h.now = start.Add(24*time.Hour + time.Minute)
	h.once()
	h.once()
	d = h.deliveries()[0]
	var reason string
	_ = h.pool.QueryRow(t.Context(), `SELECT COALESCE(disabled_reason, '') FROM webhooks WHERE id = $1`, id).Scan(&reason)
	if d.State != "failed" || d.Attempts != 6 || reason != "failing" || len(h.ep.got) != 6 {
		t.Fatalf("after the last try: %s, %d attempts, reason %q, %d requests", d.State, d.Attempts, reason, len(h.ep.got))
	}
	h.event(delivery.TypeDelivered)
	if len(h.deliveries()) != 1 {
		t.Fatal("a disabled endpoint got a new delivery")
	}
}

func TestStalledAndExpiredDeliveries(t *testing.T) {
	h := newHarness(t)
	h.webhook("message.*")
	h.event(delivery.TypeDelivered)
	if _, err := h.pool.Exec(t.Context(), `UPDATE webhook_deliveries SET state = 'sending', next_attempt_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if h.once() != 1 || h.deliveries()[0].State != "delivered" {
		t.Fatal("a stalled delivery was not retried")
	}
	h.event(delivery.TypeDelivered)
	if _, err := h.pool.Exec(t.Context(), `UPDATE webhook_deliveries SET expires_at = $1 WHERE state = 'queued'`, h.now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if h.once() != 0 || h.deliveries()[1].State != "failed" {
		t.Fatal("an expired delivery was sent")
	}
	keep := &retention.Retention{Pool: h.pool, Messages: 720 * time.Hour, Reports: 720 * time.Hour, RequestLogs: 504 * time.Hour,
		Now: func() time.Time { return h.now.Add(73 * time.Hour) }}
	if _, err := keep.Once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(h.deliveries()) != 0 {
		t.Fatal("old deliveries stay")
	}
}

func TestTimeoutAndTLSFailures(t *testing.T) {
	h := newHarness(t)
	h.webhook("message.*")
	h.sender.Client = &http.Client{}
	h.event(delivery.TypeDelivered)
	h.once()
	var errText string
	_ = h.pool.QueryRow(t.Context(), `SELECT COALESCE(error, '') FROM webhook_attempts`).Scan(&errText)
	if errText != webhooks.ErrorTLS {
		t.Fatalf("an untrusted certificate is recorded as %q", errText)
	}
}

func TestSafeClientReachesPrivateAddressesOnlyWhenAllowed(t *testing.T) {
	get := func(allow bool) error {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://10.255.255.1/", nil)
		resp, err := webhooks.SafeClient(allow).Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get(false); !errors.Is(err, webhooks.ErrBlockedAddress) {
		t.Fatalf("without the opt-in: %v", err)
	}
	if err := get(true); errors.Is(err, webhooks.ErrBlockedAddress) {
		t.Fatalf("with the opt-in: %v", err)
	}
}

func TestALeaseRunsOnTheDatabaseClock(t *testing.T) {
	h := newHarness(t)
	h.webhook("message.*")
	h.event(delivery.TypeDelivered)
	if _, err := h.pool.Exec(t.Context(), `UPDATE webhook_deliveries SET state = 'sending', next_attempt_at = now() + interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(10 * time.Minute)
	if n := h.once(); n != 0 || h.deliveries()[0].State != "sending" {
		t.Fatalf("a node 10 minutes ahead sent %d under a live lease, state %s", n, h.deliveries()[0].State)
	}
}
