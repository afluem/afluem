package resend_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/compat/resend"
	"github.com/afluem/afluem/internal/webhooks"
)

func body(t *testing.T, payload string) map[string]any {
	t.Helper()
	e, err := webhooks.ParseEvent([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	b, err := resend.Format{}.Body(e)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheFormatSpeaksResendEvents(t *testing.T) {
	f := resend.Format{}
	if f.Carries("message.unsubscribed") || !f.Carries("message.deferred") {
		t.Fatal("carries")
	}
	got := body(t, `{"type":"message.returned","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"7","message_id":"0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f",
		"recipient":"ana@example.org","from":"billing@example.com","subject":"Receipt","reply":{"code":550,"text":"5.1.1 no such user"}}}`)
	data := got["data"].(map[string]any)
	bounce := data["bounce"].(map[string]any)
	if got["type"] != "email.bounced" || got["created_at"] != "2026-12-01T10:00:00Z" || data["email_id"] != "0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f" ||
		data["to"].([]any)[0] != "ana@example.org" || bounce["type"] != "Permanent" || bounce["message"] != "5.1.1 no such user" {
		t.Fatalf("%v", got)
	}
	got = body(t, `{"type":"message.clicked","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org","url":"https://example.com/a","ip":"203.0.113.7","user_agent":"Mail"}}`)
	click := got["data"].(map[string]any)["click"].(map[string]any)
	if got["type"] != "email.clicked" || click["link"] != "https://example.com/a" || click["ipAddress"] != "203.0.113.7" || click["userAgent"] != "Mail" {
		t.Fatalf("%v", got)
	}
	hs, err := f.Headers("msg_1", "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw", time.Unix(1614265330, 0), []byte(`{"test": 2432232314}`))
	if err != nil || len(hs) != 3 || hs[0].Name != "svix-id" || hs[1].Value != "1614265330" || hs[2].Name != "svix-signature" {
		t.Fatalf("%v %v", hs, err)
	}
}
