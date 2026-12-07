package queue_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/queue"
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
	e := &queue.Enqueuer{Pool: pool, Secrets: box, Now: time.Now}

	if _, err := e.Enqueue(t.Context(), queue.Message{Raw: []byte(raw), To: []string{"ana@example.org"}}); !errors.Is(err, queue.ErrUnknownDomain) {
		t.Fatalf("a From domain the instance does not send from: %v", err)
	}
	_, err = domains.Add(t.Context(), pool, box, "example.com", "mail.example.com")
	if err != nil {
		t.Fatal(err)
	}
	for name, m := range map[string]queue.Message{
		"no recipient":  {Raw: []byte(raw)},
		"bad recipient": {Raw: []byte(raw), To: []string{"ana"}},
		"no From":       {Raw: []byte(strings.Replace(raw, "From: Example News <news@news.example.com>\r\n", "", 1)), To: []string{"ana@example.org"}},
		"too large":     {Raw: bytes.Repeat([]byte("x"), queue.MaxSize+1), To: []string{"ana@example.org"}},
	} {
		if _, err := e.Enqueue(t.Context(), m); err == nil {
			t.Errorf("%s: queued", name)
		}
	}

	queued, err := e.Enqueue(t.Context(), queue.Message{Raw: []byte(raw), To: []string{"Ana@Example.org", "bob@example.net"}})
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
	row, err := queueRow(t, q, id)
	if err != nil {
		t.Fatal(err)
	}
	def, _ := q.GetDefaultIPPool(t.Context())
	if row.State != "queued" || row.RecipientDomain != "example.org" || row.SendingDomain != "example.com" || row.PoolID != def.ID {
		t.Fatalf("row %+v", row)
	}
	second, err := queueRow(t, q, pgtype.UUID{Bytes: uuidOf(t, queued[1].ID), Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	if row.BodyID != second.BodyID {
		t.Fatalf("the rows of one message name two bodies: %v %v", row.BodyID, second.BodyID)
	}
	var stored string
	if err := pool.QueryRow(t.Context(), `SELECT convert_from(raw, 'UTF8') FROM mta_bodies WHERE id = $1`, row.BodyID).Scan(&stored); err != nil || stored != raw {
		t.Fatalf("the body is not the message as handed over (%v):\n%s", err, stored)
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
	e := &queue.Enqueuer{}
	for _, body := range []string{"a\r.\r\nMAIL FROM:<x@example.net>\r\n", "a\r", "a\r\r\nb\r\n"} {
		if _, err := e.Enqueue(t.Context(), queue.Message{Raw: []byte("Subject: x\r\n\r\n" + body), To: []string{"ana@example.org"}}); !errors.Is(err, queue.ErrBareCR) {
			t.Errorf("body %q: %v, want ErrBareCR", body, err)
		}
	}
}

func uuidOf(t *testing.T, s string) [16]byte {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		t.Fatal(err)
	}
	return id.Bytes
}

func queueRow(t *testing.T, q *store.Queries, id pgtype.UUID) (store.MtaQueue, error) {
	t.Helper()
	rows, err := q.LockMTAQueueRows(t.Context(), []pgtype.UUID{id})
	if err != nil || len(rows) != 1 {
		return store.MtaQueue{}, fmt.Errorf("queue row %v: %d rows, %w", id, len(rows), err)
	}
	return rows[0], nil
}
