package sendgrid_test

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/compat/sendgrid"
	"github.com/afluem/afluem/internal/webhooks"
)

func events(t *testing.T, payload string) map[string]any {
	t.Helper()
	e, err := webhooks.ParseEvent([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	b, err := sendgrid.Format{}.Body(e)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	if err := json.Unmarshal(b, &out); err != nil || len(out) != 1 {
		t.Fatalf("%s: want an array of one event", b)
	}
	return out[0]
}

func TestTheFormatSpeaksSendGridEvents(t *testing.T) {
	f := sendgrid.Format{}
	for _, typ := range webhooks.Types {
		if !f.Carries(typ) {
			t.Errorf("does not carry %s", typ)
		}
	}
	got := events(t, `{"type":"message.returned","timestamp":"2026-12-01T10:00:00Z","data":{"event_id":"7","message_id":"0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f",
		"recipient":"ana@example.org","header_message_id":"<a1@example.com>","category":"recipient","reply":{"code":550,"enhanced":"5.1.1","text":"no such user"}}}`)
	if got["event"] != "bounce" || got["email"] != "ana@example.org" || got["timestamp"] != float64(1796119200) || got["smtp-id"] != "<a1@example.com>" ||
		got["sg_message_id"] != "0193a5c4-1b2e-7c3d-8e4f-5a6b7c8d9e0f" || got["sg_event_id"] != "7" || got["type"] != "bounce" ||
		got["status"] != "5.1.1" || got["reason"] != "550 no such user" {
		t.Fatalf("%v", got)
	}
	got = events(t, `{"type":"message.clicked","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org","url":"https://example.com/a","link":2,"ip":"203.0.113.7","user_agent":"Mail"}}`)
	if got["event"] != "click" || got["url"] != "https://example.com/a" || got["ip"] != "203.0.113.7" || got["useragent"] != "Mail" || got["url_offset"].(map[string]any)["index"] != float64(2) {
		t.Fatalf("%v", got)
	}
	got = events(t, `{"type":"message.opened","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org","machine":"apple_mpp"}}`)
	if got["event"] != "open" || got["sg_machine_open"] != true {
		t.Fatalf("%v", got)
	}
	if got := events(t, `{"type":"message.delivered","timestamp":"2026-12-01T10:00:00Z","data":{"message_id":"m","recipient":"ana@example.org","reply":{"code":250,"text":"OK"}}}`); got["response"] != "250 OK" {
		t.Fatalf("%v", got)
	}
}

func TestTheSignatureVerifiesWithTheShownKey(t *testing.T) {
	f := sendgrid.Format{}
	secret, shown, err := f.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`[{"event":"delivered"}]`)
	hs, err := f.Headers("ignored", secret, time.Unix(1764583200, 0), body)
	if err != nil || len(hs) != 2 || hs[0].Name != sendgrid.TimestampHeader || hs[0].Value != "1764583200" || hs[1].Name != sendgrid.SignatureHeader {
		t.Fatalf("%v %v", hs, err)
	}
	der, err := base64.StdEncoding.DecodeString(shown)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := base64.StdEncoding.DecodeString(hs[1].Value)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append([]byte(hs[0].Value), body...))
	if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), sum[:], sig) {
		t.Fatal("the signature does not verify with the shown key")
	}
	tampered := sha256.Sum256(append([]byte(hs[0].Value), []byte(`[{"event":"bounce"}]`)...))
	if ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), tampered[:], sig) {
		t.Fatal("the signature verifies a tampered body")
	}
}
