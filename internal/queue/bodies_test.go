package queue_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"

	"github.com/afluem/afluem/internal/store"
)

func TestOneBodyIsStoredAndSignedAtClaim(t *testing.T) {
	now := time.Now()
	pool, _, first := queued(t, &now, "ana@example.org")
	var stored []byte
	var bodies int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM mta_bodies), (SELECT raw FROM mta_bodies LIMIT 1)`).Scan(&bodies, &stored); err != nil || bodies != 1 {
		t.Fatalf("%d bodies: %v", bodies, err)
	}
	if bytes.Contains(stored, []byte("DKIM-Signature:")) {
		t.Fatal("the stored body is signed; the node signs it when it claims the row")
	}
	d, err := store.New(pool).DomainForSending(t.Context(), []string{"example.com"})
	if err != nil {
		t.Fatal(err)
	}
	verifications, err := dkim.VerifyWithOptions(bytes.NewReader(first.Message.Raw), &dkim.VerifyOptions{
		LookupTXT: func(string) ([]string, error) { return []string{"v=DKIM1; k=rsa; p=" + d.DkimPublicKey}, nil },
	})
	if err != nil || len(verifications) != 1 || verifications[0].Err != nil || verifications[0].Domain != "example.com" {
		t.Fatalf("the claimed message's signature: %+v %v", verifications, err)
	}
	if !bytes.HasSuffix(first.Message.Raw, stored) {
		t.Fatal("the claimed message is not the stored one with its signature")
	}
}

func TestARowWhoseSendingDomainIsGoneGoesBack(t *testing.T) {
	now := time.Now()
	pool, q, item := queued(t, &now, "ana@example.org")
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET state = 'queued', next_attempt_at = now() - interval '1 second' WHERE id = $1`, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE mta_queue SET sending_domain = 'gone.example' WHERE id = $1`, item.ID); err != nil {
		t.Fatal(err)
	}
	items, err := q.Claim(t.Context(), 10)
	if err != nil || len(items) != 0 {
		t.Fatalf("claimed %d: %v, want the row left out", len(items), err)
	}
	var state, lastError string
	var due time.Time
	if err := pool.QueryRow(t.Context(), `SELECT state, last_error, next_attempt_at FROM mta_queue WHERE id = $1`, item.ID).Scan(&state, &lastError, &due); err != nil {
		t.Fatal(err)
	}
	if state != "queued" || !strings.HasPrefix(lastError, "build: gone.example is no longer a sending domain") || !due.After(now) {
		t.Fatalf("the row: %s, %q, due %s", state, lastError, due)
	}
}
