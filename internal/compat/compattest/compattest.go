// Package compattest starts the provider-compatible APIs over a fresh
// database for tests: the Go tests of each provider and the conformance
// suite that runs each provider's official SDK (compat/conformance).
package compattest

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/compat/all"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/httpapi"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

// Domain is the sending domain every instance has; mail goes from it.
const Domain = "example.com"

// Instance is a running instance with the keys its tests use.
type Instance struct {
	// URL is the server's origin; a provider's base URL is
	// URL + "/compat/<provider>".
	URL  string
	Pool *pgxpool.Pool
	Box  *secrets.Box
	// Requests records the requests with Options.Log; Flush it before
	// reading request_logs.
	Requests *requestlog.Recorder
	Server   *httptest.Server
	// Keys: Admin is a full_access key of the admin Ana, Member one of the
	// member Bia, Sending a sending_access key, Limited a sending_access
	// key of one message an hour.
	Admin, Member, Sending, Limited string
	// AdminUser and MemberUser created the keys.
	AdminUser, MemberUser store.User
}

// NoDNS answers every lookup as missing.
type NoDNS struct{}

// LookupTXT finds nothing.
func (NoDNS) LookupTXT(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}

// LookupCNAME finds nothing.
func (NoDNS) LookupCNAME(context.Context, string) (string, error) {
	return "", &net.DNSError{Err: "no such host", IsNotFound: true}
}

// Options change what Start serves.
type Options struct {
	// Fetch downloads attachments named by URL; nil refuses private
	// addresses, as production does.
	Fetch *http.Client
	// Log records the requests in Instance.Requests.
	Log bool
}

// Start serves every compatible API over a new database until t ends.
func Start(t testing.TB, o Options) *Instance {
	t.Helper()
	pool := connectiontest.Database(t)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := domains.Add(ctx, pool, box, Domain, "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	q := store.New(pool)
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	in := &Instance{Pool: pool, Box: box}
	if in.AdminUser, err = q.InsertFirstAdmin(ctx, store.InsertFirstAdminParams{Email: "ana@example.com", Name: "Ana Souza", At: now}); err != nil {
		t.Fatal(err)
	}
	if in.MemberUser, err = q.InsertMember(ctx, store.InsertMemberParams{Email: "bia@example.com", Name: "Bia Lima", At: now}); err != nil {
		t.Fatal(err)
	}
	limit := int32(1)
	for _, k := range []struct {
		into *string
		n    apikeys.New
	}{
		{&in.Admin, apikeys.New{Name: "admin", Owner: in.AdminUser.ID, Permission: apikeys.FullAccess}},
		{&in.Member, apikeys.New{Name: "member", Owner: in.MemberUser.ID, Permission: apikeys.FullAccess}},
		{&in.Sending, apikeys.New{Name: "sending", Owner: in.AdminUser.ID}},
		{&in.Limited, apikeys.New{Name: "limited", Owner: in.AdminUser.ID, MessagesPerHour: &limit}},
	} {
		if _, *k.into, err = apikeys.Create(ctx, pool, k.n, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	d := httpapi.Deps{
		Pool: pool, Secrets: box, Hostname: "mail.example.com", DNS: NoDNS{}, PublicURL: "https://mail.example.com",
		Enqueuer: &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}, CompatFetch: o.Fetch,
	}
	if o.Log {
		in.Requests = requestlog.NewRecorder(pool, slog.New(slog.DiscardHandler), 100)
		d.Requests = in.Requests
	}
	in.Server = httptest.NewServer(httpapi.Compat(d, all.Providers...))
	t.Cleanup(in.Server.Close)
	in.URL = in.Server.URL
	return in
}

// Queued is the number of messages in the delivery queue.
func (in *Instance) Queued(t testing.TB) int {
	t.Helper()
	var n int
	if err := in.Pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Messages are the RFC 5322 messages in the delivery queue, in the order
// they were queued.
func (in *Instance) Messages(t testing.TB) []string {
	t.Helper()
	rows, err := in.Pool.Query(t.Context(), `SELECT convert_from(b.raw, 'UTF8') FROM mta_queue q JOIN mta_bodies b ON b.id = q.body_id ORDER BY q.created_at, q.id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
