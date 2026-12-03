package mta_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
)

const raw = "From: Example News <news@news.example.com>\r\n" +
	"To: ana@example.org\r\n" +
	"Subject: =?utf-8?q?Ol=C3=A1?= Ana\r\n" +
	"Date: Tue, 01 Dec 2026 15:04:05 +0000\r\n" +
	"Message-ID: <m1@news.example.com>\r\n" +
	"MIME-Version: 1.0\r\n" +
	"Content-Type: text/plain; charset=utf-8\r\n" +
	"\r\n" +
	"Hello Ana.\r\n"

func TestEnqueueSignsAndQueuesEachRecipient(t *testing.T) {
	pool := connectiontest.Database(t)
	box, err := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	e := &mta.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}

	if _, err := e.Enqueue(t.Context(), mta.Message{Raw: []byte(raw), To: []string{"ana@example.org"}}); !errors.Is(err, mta.ErrUnknownDomain) {
		t.Fatalf("a From domain the instance does not send from: %v", err)
	}
	d, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]mta.Message{
		"no recipient":  {Raw: []byte(raw)},
		"bad recipient": {Raw: []byte(raw), To: []string{"ana"}},
		"no From":       {Raw: []byte(strings.Replace(raw, "From: Example News <news@news.example.com>\r\n", "", 1)), To: []string{"ana@example.org"}},
		"too large":     {Raw: bytes.Repeat([]byte("x"), mta.MaxSize+1), To: []string{"ana@example.org"}},
	} {
		if _, err := e.Enqueue(t.Context(), m); err == nil {
			t.Errorf("%s: queued", name)
		}
	}

	queued, err := e.Enqueue(t.Context(), mta.Message{Raw: []byte(raw), To: []string{"Ana@Example.org", "bob@example.net"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 2 || queued[0].Recipient != "ana@example.org" || queued[0].MailFrom != "b+"+queued[0].ID+"@bounce.example.com" {
		t.Fatalf("queued %+v", queued)
	}

	q := store.New(pool)
	var id pgtype.UUID
	if err := id.Scan(queued[0].ID); err != nil {
		t.Fatal(err)
	}
	row, err := q.GetMTAQueue(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	def, _ := q.GetDefaultIPPool(t.Context())
	if row.State != "queued" || row.RecipientDomain != "example.org" || row.SendingDomain != "example.com" || row.PoolID != def.ID {
		t.Fatalf("row %+v", row)
	}
	verifications, err := dkim.VerifyWithOptions(bytes.NewReader(row.Raw), &dkim.VerifyOptions{
		LookupTXT: func(name string) ([]string, error) {
			if name != "afl1._domainkey.example.com" {
				t.Errorf("looked up %s", name)
			}
			return []string{"v=DKIM1; k=rsa; p=" + d.DkimPublicKey}, nil
		},
	})
	if err != nil || len(verifications) != 1 || verifications[0].Err != nil || verifications[0].Domain != "example.com" {
		t.Fatalf("signature %+v %v", verifications, err)
	}

	var state, from, subject string
	var external bool
	if err := pool.QueryRow(t.Context(), `SELECT m.state, m.external, m.from_address, m.subject FROM messages m
		JOIN provider_connections c ON c.id = m.connection_id
		WHERE c.provider = 'afluem' AND m.provider_message_id = $1`, queued[1].ID).Scan(&state, &external, &from, &subject); err != nil {
		t.Fatal(err)
	}
	if state != "accepted" || external || from != queued[1].MailFrom || subject != "Olá Ana" {
		t.Errorf("message %s external=%v from=%s subject=%q", state, external, from, subject)
	}
	var conns int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM provider_connections WHERE provider = 'afluem'`).Scan(&conns); err != nil || conns != 1 {
		t.Errorf("%d local connections, want 1", conns)
	}
}

func TestEnqueueRefusesABareCR(t *testing.T) {
	e := &mta.Enqueuer{}
	for _, body := range []string{"a\r.\r\nMAIL FROM:<x@example.net>\r\n", "a\r", "a\r\r\nb\r\n"} {
		if _, err := e.Enqueue(t.Context(), mta.Message{Raw: []byte("Subject: x\r\n\r\n" + body), To: []string{"ana@example.org"}}); !errors.Is(err, mta.ErrBareCR) {
			t.Errorf("body %q: %v, want ErrBareCR", body, err)
		}
	}
}
