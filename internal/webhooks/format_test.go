package webhooks_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/webhooks"
)

// deliveredOnly is a format that carries only message.delivered, its
// body the type and its one header the secret.
type deliveredOnly struct{}

func (deliveredOnly) Name() string                       { return "test" }
func (deliveredOnly) Carries(t string) bool              { return t == "message.delivered" }
func (deliveredOnly) NewSecret() (string, string, error) { return "private", "public_shown_1234", nil }
func (deliveredOnly) Body(e webhooks.Event) ([]byte, error) {
	return []byte(`{"kind":"` + e.Type + `","to":"` + e.Data.Recipient + `"}`), nil
}
func (deliveredOnly) Headers(id, secret string, _ time.Time, _ []byte) ([]webhooks.Header, error) {
	return []webhooks.Header{{Name: "x-test-signature", Value: secret + ":" + id}}, nil
}

func init() { webhooks.Register(deliveredOnly{}) }

func TestAFormatRendersAndFiltersItsEndpointsDeliveries(t *testing.T) {
	h := newHarness(t)
	id := h.webhook("message.*")
	if _, err := h.pool.Exec(t.Context(), `UPDATE webhooks SET format = 'test' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	h.event(delivery.TypeBounced)
	if n := len(h.deliveries()); n != 0 {
		t.Fatalf("a type the format does not carry queued %d deliveries", n)
	}
	h.event(delivery.TypeDelivered)
	if got := h.once(); got != 1 {
		t.Fatalf("sent %d", got)
	}
	r, body := h.ep.got[0], string(h.ep.bodies[0])
	if body != `{"kind":"message.delivered","to":"ana@example.org"}` || r.Header.Get("X-Test-Signature") != testSecret+":"+h.deliveries()[0].ID.String() ||
		r.Header.Get("Webhook-Signature") != "" || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%v %s", r.Header, body)
	}
	b, err := webhooks.BodyOf("test", h.deliveries()[0].Payload)
	if err != nil || string(b) != body {
		t.Fatalf("BodyOf %s %v", b, err)
	}
}

func TestCreateChecksTheFormatAndItsEvents(t *testing.T) {
	h := newHarness(t)
	if _, _, err := webhooks.Create(t.Context(), h.pool, h.box, "https://hooks.example.com", []string{"message.*"}, "nope", time.Now()); !errors.Is(err, webhooks.ErrFormat) {
		t.Fatalf("unknown format: %v", err)
	}
	_, _, err := webhooks.Create(t.Context(), h.pool, h.box, "https://hooks.example.com", []string{"message.returned"}, "test", time.Now())
	if bad, ok := errors.AsType[webhooks.EventFormatError](err); !ok || bad.Type != "message.returned" {
		t.Fatalf("uncarried event: %v", err)
	}
	if _, _, err := webhooks.Create(t.Context(), h.pool, nil, "https://hooks.example.com", nil, "", time.Now()); !errors.Is(err, secrets.ErrNoKey) {
		t.Fatalf("no box: %v", err)
	}
	w, shown, err := webhooks.Create(t.Context(), h.pool, h.box, "https://hooks.example.com", []string{"message.*"}, "test", time.Now())
	if err != nil || shown != "public_shown_1234" || w.SecretHint != "public_...1234" || w.Format != "test" {
		t.Fatalf("%+v %q %v", w, shown, err)
	}
	w, shown, err = webhooks.Create(t.Context(), h.pool, h.box, "https://hooks.example.com", []string{"message.delivered"}, "", time.Now())
	if err != nil || w.Format != webhooks.FormatAfluem || !strings.HasPrefix(shown, "whsec_") || w.SecretHint != "whsec_..."+shown[len(shown)-4:] {
		t.Fatalf("%+v %q %v", w, shown, err)
	}
	if names := webhooks.FormatNames(); strings.Join(names, ",") != "afluem,test" {
		t.Fatalf("formats %v", names)
	}
}
