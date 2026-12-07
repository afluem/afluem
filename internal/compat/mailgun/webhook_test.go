package mailgun_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/compat/mailgun"
	"github.com/afluem/afluem/internal/webhooks"
)

func signed(t *testing.T, payload, secret string, at time.Time) map[string]any {
	t.Helper()
	e, err := webhooks.ParseEvent([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	b, err := mailgun.Format{}.SignedBody(e, "d1", secret, at)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheFormatSpeaksMailgunEventsSignedInTheBody(t *testing.T) {
	f := mailgun.Format{}
	for _, typ := range webhooks.Types {
		if !f.Carries(typ) {
			t.Errorf("does not carry %s", typ)
		}
	}
	secret, shown, err := f.NewSecret()
	if err != nil || secret != shown || len(secret) != 64 {
		t.Fatalf("%q %q %v", secret, shown, err)
	}
	at := time.Unix(1764583200, 0)
	got := signed(t, `{"type":"message.returned","timestamp":"2026-12-01T10:00:00.25Z","data":{"event_id":"7","message_id":"0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f",
		"recipient":"ana@example.org","from":"billing@example.com","subject":"Receipt","header_message_id":"<m-1@example.com>","reply":{"code":550,"enhanced":"5.1.1","text":"no such user","server":"mx.example.org"}}}`, secret, at)
	sig := got["signature"].(map[string]any)
	if sig["timestamp"] != "1764583200" || len(sig["token"].(string)) != 50 ||
		sig["signature"] != mailgun.Sign(secret, sig["timestamp"].(string), sig["token"].(string)) {
		t.Fatalf("%v", sig)
	}
	data := got["event-data"].(map[string]any)
	status := data["delivery-status"].(map[string]any)
	headers := data["message"].(map[string]any)["headers"].(map[string]any)
	if data["event"] != "failed" || data["severity"] != "permanent" || data["log-level"] != "error" || data["timestamp"] != 1796119200.25 ||
		data["recipient"] != "ana@example.org" || data["id"] != "7" || status["code"] != float64(550) || status["message"] != "no such user" ||
		headers["message-id"] != "m-1@example.com" || headers["from"] != "billing@example.com" {
		t.Fatalf("%v", data)
	}
	got = signed(t, `{"type":"message.deferred","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org"}}`, secret, at)
	if data := got["event-data"].(map[string]any); data["event"] != "failed" || data["severity"] != "temporary" {
		t.Fatalf("%v", data)
	}
	got = signed(t, `{"type":"message.clicked","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org","url":"https://example.com/a","ip":"203.0.113.7","user_agent":"Mail"}}`, secret, at)
	data = got["event-data"].(map[string]any)
	if data["event"] != "clicked" || data["url"] != "https://example.com/a" || data["ip"] != "203.0.113.7" || data["client-info"].(map[string]any)["user-agent"] != "Mail" {
		t.Fatalf("%v", data)
	}
	if hs, err := f.Headers("d1", secret, at, nil); err != nil || len(hs) != 0 {
		t.Fatalf("%v %v", hs, err)
	}
	if mailgun.Sign("key", "1", "t") == mailgun.Sign("key", "1", "u") {
		t.Fatal("the token is not signed")
	}
}
