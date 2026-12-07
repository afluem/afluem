package compat_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/compat/all"
	"github.com/afluem/afluem/internal/compat/compattest"
	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/sending"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// conformance is compat/conformance, where each provider's official SDK
// runs against the instance in <provider>.test.ts.
func conformance(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "compat", "conformance")
}

// TestOfficialSDKs runs each provider's conformance file with node
// against an instance of its own, with the keys, the base URL and a
// webhook the instance sent in the provider's format in the environment.
func TestOfficialSDKs(t *testing.T) {
	dir := conformance(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is not on PATH: run the tests through just, which runs them under mise")
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal("compat/conformance has no node_modules: run just setup")
	}
	for _, p := range all.Providers {
		t.Run(p.Name(), func(t *testing.T) {
			file := filepath.Join("src", p.Name()+".test.ts")
			if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
				t.Fatalf("compat/conformance/%s is missing: every provider runs its official SDK there", file)
			}
			in := compattest.Start(t, compattest.Options{})
			sample := filepath.Join(t.TempDir(), "webhook.json")
			writeSample(t, in, p.Format(), sample)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, node, "--test", "--test-reporter=spec", file)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(),
				"AFLUEM_COMPAT_URL="+in.URL+"/compat/"+p.Name(), "AFLUEM_DOMAIN="+compattest.Domain,
				"AFLUEM_ADMIN_KEY="+in.Admin, "AFLUEM_MEMBER_KEY="+in.Member, "AFLUEM_SENDING_KEY="+in.Sending,
				"AFLUEM_LIMITED_KEY="+in.Limited, "AFLUEM_WEBHOOK_SAMPLE="+sample,
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s: %v\n%s", file, err, out)
			}
			t.Logf("%s", out)
		})
	}
}

// writeSample sends a message, stores its delivery, and sends the
// webhook delivery of that event to an endpoint in format f through
// webhooks.Sender, writing what the endpoint received to path.
func writeSample(t *testing.T, in *compattest.Instance, f webhooks.Format, path string) {
	t.Helper()
	if f == nil {
		return
	}
	ctx := t.Context()
	type request struct {
		header http.Header
		body   []byte
	}
	got := make(chan request, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- request{r.Header.Clone(), b}
	}))
	defer srv.Close()
	_, shown, err := webhooks.Create(ctx, in.Pool, in.Box, srv.URL+"/hooks", []string{"message.*"}, f.Name(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.New(in.Pool).GetActiveAPIKeyByPrefix(ctx, in.Admin[:12])
	if err != nil {
		t.Fatal(err)
	}
	res, err := sending.Send(ctx, &queue.Enqueuer{Pool: in.Pool, Secrets: in.Box, Now: time.Now}, sending.Request{Key: key, Email: sending.Email{
		From: "Acme <billing@" + compattest.Domain + ">", To: []string{"ana@example.org"}, Subject: "Receipt", Text: "Paid.", Transactional: true,
	}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	id := res.Data[0].ID
	var conn pgtype.UUID
	if err := in.Pool.QueryRow(ctx, `SELECT connection_id FROM messages WHERE id = $1`, id).Scan(&conn); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, in.Pool, func(tx pgx.Tx) error {
		_, err := ingest.StoreIn(ctx, tx, delivery.Event{
			Key: "delivered:" + id, Source: queue.Source, ConnectionID: conn.String(), At: time.Now(), ProviderMessageID: id, MessageID: id,
			Recipient: "ana@example.org", Type: delivery.TypeDelivered, Reply: delivery.Reply{Code: 250, Text: "OK", RemoteMTA: "mx.example.org"},
			Mail: delivery.Mail{From: "billing@" + compattest.Domain, Subject: "Receipt"},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	due, err := store.New(in.Pool).ClaimWebhookDeliveries(ctx, store.ClaimWebhookDeliveriesParams{
		WebhookID: firstWebhook(t, in), Now: pgtype.Timestamptz{Time: time.Now().Add(time.Minute), Valid: true}, LeaseSeconds: 60, Max: 10,
	})
	if err != nil || len(due) != 1 {
		t.Fatalf("%d due, %v", len(due), err)
	}
	sender := &webhooks.Sender{Pool: in.Pool, Secrets: in.Box, Client: srv.Client(), Log: slog.New(slog.DiscardHandler), Now: time.Now}
	if a, err := sender.Deliver(ctx, due[0], false); err != nil || a.Code != http.StatusOK {
		t.Fatalf("deliver: %+v %v", a, err)
	}
	r := <-got
	headers := map[string]string{}
	for name := range r.header {
		headers[strings.ToLower(name)] = r.header.Get(name)
	}
	b, err := json.Marshal(map[string]any{"secret": shown, "headers": headers, "body": string(r.body), "messageId": id})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func firstWebhook(t *testing.T, in *compattest.Instance) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := in.Pool.QueryRow(t.Context(), `SELECT id FROM webhooks`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
