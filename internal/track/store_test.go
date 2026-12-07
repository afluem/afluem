package track_test

import (
	"bytes"
	"io"
	"log/slog"
	"mime/quotedprintable"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/track"
	"github.com/afluem/afluem/internal/track/links"
)

const secretKey = "BQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQU="

const newsletter = "From: news@example.com\r\n" +
	"To: ana@example.com\r\n" +
	"Subject: December news\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/html; charset=utf-8\r\n" +
	"\r\n" +
	"<html><body><a href=\"https://example.com/pricing\">Pricing</a></body></html>\r\n"

type tracked struct {
	pool   *pgxpool.Pool
	keys   *links.Keys
	domain store.Domain
	e      *queue.Enqueuer
	q      *queue.Node
	built  map[string]string
}

func newTracked(t *testing.T) *tracked {
	t.Helper()
	pool := connectiontest.Database(t)
	box, err := secrets.New(secretKey)
	if err != nil {
		t.Fatal(err)
	}
	k, err := links.NewKeys(secretKey)
	if err != nil {
		t.Fatal(err)
	}
	d, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO mta_nodes (id, instance, started_at, seen_at) VALUES ('node-1', gen_random_uuid(), now(), now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state, node_id)
		SELECT id, 'eni-1', '203.0.113.10', '127.0.0.1', 'eipalloc-1', 'eipassoc-1', now(), now(), 'o1.mail.example.com', 'active', 'node-1' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	return &tracked{
		pool: pool, keys: k, domain: d, e: &queue.Enqueuer{Pool: pool, Secrets: box, Tracking: k, Now: time.Now},
		q:     &queue.Node{Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), ID: "node-1", Secrets: box, Tracking: k, Lease: time.Minute, Now: time.Now},
		built: map[string]string{},
	}
}

func (tr *tracked) set(t *testing.T, opens, clicks bool, state string) {
	t.Helper()
	q := store.New(tr.pool)
	d, err := q.SetDomainTracking(t.Context(), store.SetDomainTrackingParams{ID: tr.domain.ID, OpenTracking: opens, ClickTracking: clicks, TrackingSubdomain: "click"})
	if err != nil {
		t.Fatal(err)
	}
	tr.domain = d
	if err := q.UpsertDomainRecord(t.Context(), store.UpsertDomainRecordParams{DomainID: d.ID, Kind: domains.KindTracking, State: state}); err != nil {
		t.Fatal(err)
	}
}

// body is the message a delivery node sends for queue row queueID: the
// stored body with the recipient's links, signed when it is claimed.
func (tr *tracked) body(t *testing.T, queueID string) string {
	t.Helper()
	for {
		if b, ok := tr.built[queueID]; ok {
			return b
		}
		items, err := tr.q.Claim(t.Context(), 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 0 {
			t.Fatalf("no claimable row %s", queueID)
		}
		for _, it := range items {
			tr.built[it.ID] = string(it.Message.Raw)
		}
	}
}

func (tr *tracked) send(t *testing.T, origin string, to ...string) []queue.Queued {
	t.Helper()
	queued, err := tr.e.Enqueue(t.Context(), queue.Message{Raw: []byte(newsletter), To: to, Origin: queue.Origin{Type: origin, ID: "key_1"}})
	if err != nil {
		t.Fatal(err)
	}
	return queued
}

func TestEnqueueTracksOnlyVerifiedDomainsAndAPIMail(t *testing.T) {
	tr := newTracked(t)
	for _, c := range []struct {
		name          string
		opens, clicks bool
		state, origin string
	}{
		{"tracking off", false, false, "verified", queue.TrackedOrigin},
		{"record not verified", true, true, "missing", queue.TrackedOrigin},
		{"a test send", true, true, "verified", "test"},
	} {
		tr.set(t, c.opens, c.clicks, c.state)
		q := tr.send(t, c.origin, "ana@example.com")
		if b := tr.body(t, q[0].ID); !strings.Contains(b, `href="https://example.com/pricing"`) || strings.Contains(b, "click.example.com") {
			t.Errorf("%s: the body was tracked:\n%s", c.name, b)
		}
	}

	tr.set(t, true, true, "verified")
	queued := tr.send(t, queue.TrackedOrigin, "ana@example.com", "bia@example.com")
	ana, bia := tr.body(t, queued[0].ID), tr.body(t, queued[1].ID)
	if ana == bia {
		t.Fatal("two recipients share one tracked body, so their opens cannot be told apart")
	}
	for i, b := range []string{ana, bia} {
		if strings.Contains(b, `href="https://example.com/pricing"`) || !strings.Contains(b, "https://click.example.com/o/") {
			t.Fatalf("recipient %d:\n%s", i, b)
		}
		verifications, err := dkim.VerifyWithOptions(strings.NewReader(b), &dkim.VerifyOptions{
			LookupTXT: func(string) ([]string, error) { return []string{"v=DKIM1; k=rsa; p=" + tr.domain.DkimPublicKey}, nil },
		})
		if err != nil || len(verifications) != 1 || verifications[0].Err != nil {
			t.Fatalf("recipient %d: the signature does not cover the tracked body: %+v %v", i, verifications, err)
		}
	}
	html, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(ana[strings.Index(ana, "\r\n\r\n")+4:])))
	if err != nil {
		t.Fatal(err)
	}
	tok := string(html[bytes.Index(html, []byte("/o/"))+3:])
	tok = tok[:strings.IndexByte(tok, '"')]
	if id, err := tr.keys.ParseOpen(tok); err != nil || id.String() != queued[0].ID {
		t.Fatalf("the pixel names %v, want %s: %v", id, queued[0].ID, err)
	}
}

func TestEventsBecomeEngagementCountersAndWebhooks(t *testing.T) {
	tr := newTracked(t)
	tr.set(t, true, true, "verified")
	queued := tr.send(t, queue.TrackedOrigin, "ana@example.com", "bia@example.com")
	now := time.Now().UTC().Truncate(time.Hour).Add(10 * time.Minute)
	var hook pgtype.UUID
	if err := tr.pool.QueryRow(t.Context(), `INSERT INTO webhooks (id, url, events, secret, secret_hint, created_at)
		VALUES (gen_random_uuid(), 'https://hooks.example.com/afluem', '{message.clicked}', '\x00', 'whsec_...0000', now()) RETURNING id`).Scan(&hook); err != nil {
		t.Fatal(err)
	}
	ana, bia := uuid.MustParse(queued[0].ID), uuid.MustParse(queued[1].ID)
	events := []track.Event{
		{At: now, QueueID: ana, Type: track.Opened, Link: -1, UserAgent: "Mozilla/5.0", IP: "17.58.1.1", Machine: track.MachineAppleMPP},
		{At: now.Add(time.Minute), QueueID: ana, Type: track.Opened, Link: -1, UserAgent: "Thunderbird", IP: "198.51.100.7"},
		{At: now.Add(2 * time.Minute), QueueID: ana, Type: track.Opened, Link: -1, UserAgent: "Thunderbird", IP: "198.51.100.7"},
		{At: now.Add(3 * time.Minute), QueueID: ana, Type: track.Clicked, Link: 0, URL: "https://example.com/pricing", UserAgent: "Thunderbird", IP: "198.51.100.7"},
		{At: now.Add(4 * time.Minute), QueueID: bia, Type: track.Clicked, Link: 0, URL: "https://example.com/pricing", UserAgent: "Barracuda", IP: "203.0.113.5", Machine: track.MachineScanner},
		{At: now.Add(5 * time.Minute), QueueID: uuid.New(), Type: track.Opened, Link: -1, UserAgent: "Thunderbird", IP: "198.51.100.8"},
	}
	if err := (track.PostgresSink{Pool: tr.pool}).Write(t.Context(), events[:3]); err != nil {
		t.Fatal(err)
	}
	p := &track.Processor{Pool: tr.pool, Batch: 2, Now: time.Now}
	if n, err := p.Once(t.Context()); err != nil || n != 3 {
		t.Fatalf("processed %d: %v", n, err)
	}
	if err := (track.PostgresSink{Pool: tr.pool}).Write(t.Context(), events[3:]); err != nil {
		t.Fatal(err)
	}
	if n, err := p.Once(t.Context()); err != nil || n != 3 {
		t.Fatalf("processed %d: %v", n, err)
	}
	if n, _ := p.Once(t.Context()); n != 0 {
		t.Fatalf("processed %d events twice", n)
	}

	var opens, clicks, machineOpens, machineClicks int64
	var openedAt time.Time
	if err := tr.pool.QueryRow(t.Context(), `SELECT e.opens, e.clicks, e.machine_opens, e.machine_clicks, e.opened_at FROM message_engagement e
		JOIN messages m ON m.id = e.message_id WHERE m.provider_message_id = $1`, queued[0].ID).Scan(&opens, &clicks, &machineOpens, &machineClicks, &openedAt); err != nil {
		t.Fatal(err)
	}
	if opens != 3 || clicks != 1 || machineOpens != 1 || machineClicks != 0 || !openedAt.Equal(now.Add(time.Minute)) {
		t.Errorf("ana's engagement: %d opens, %d clicks, %d machine opens, first at %s", opens, clicks, machineOpens, openedAt)
	}
	var r [6]int64
	if err := tr.pool.QueryRow(t.Context(), `SELECT sum(opens), sum(unique_opens), sum(machine_opens), sum(clicks), sum(unique_clicks), sum(machine_clicks)
		FROM engagement_rollups WHERE sending_domain = 'example.com' AND source_type = 'api_key' AND source_id = 'key_1'`).Scan(&r[0], &r[1], &r[2], &r[3], &r[4], &r[5]); err != nil {
		t.Fatal(err)
	}
	if r != [6]int64{3, 1, 1, 2, 1, 1} {
		t.Errorf("counters %v, want opens 3, unique 1, machine 1, clicks 2, unique 1, machine 1", r)
	}
	var deliveries int
	var typ string
	if err := tr.pool.QueryRow(t.Context(), `SELECT count(*), min(event_type) FROM webhook_deliveries WHERE webhook_id = $1`, hook).Scan(&deliveries, &typ); err != nil {
		t.Fatal(err)
	}
	if deliveries != 2 || typ != "message.clicked" {
		t.Errorf("%d deliveries of %s, want 2 message.clicked", deliveries, typ)
	}
}
