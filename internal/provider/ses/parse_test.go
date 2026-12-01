package ses

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
)

const conn = "7d0c1e9a-3b1f-4c55-9a51-0f6f2d1c0b01"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parseFixture(t *testing.T, name string) []delivery.Event {
	t.Helper()
	events, err := Parse(fixture(t, name), conn)
	if err != nil {
		t.Fatalf("Parse(%s): %v", name, err)
	}
	return events
}

type want struct {
	recipient   string
	typ         delivery.Type
	at          string
	code        int
	enhanced    string
	failure     bounce.Failure
	category    bounce.Category
	suppression bounce.Suppression
	classCode   string
	bounceType  string
	feedback    string
}

func TestParseFixtures(t *testing.T) {
	tests := []struct {
		file string
		want []want
	}{
		{"event-send.json", []want{
			{recipient: "alice@example.net", typ: delivery.TypeAccepted, at: "2026-11-20T10:00:00.12Z"},
			{recipient: "bob@example.net", typ: delivery.TypeAccepted, at: "2026-11-20T10:00:00.12Z"},
		}},
		{"event-delivery.json", []want{
			{recipient: "alice@example.net", typ: delivery.TypeDelivered, at: "2026-11-20T10:00:01.645Z", code: 250, enhanced: "2.6.0"},
		}},
		{"eventbridge-delivery.json", []want{
			{recipient: "alice@example.net", typ: delivery.TypeDelivered, at: "2026-11-20T10:00:01.645Z", code: 250, enhanced: "2.6.0"},
		}},
		{"event-bounce-permanent.json", []want{
			{recipient: "bob@example.net", typ: delivery.TypeBounced, at: "2026-11-20T10:00:02.004Z", code: 550, enhanced: "5.1.1",
				failure: bounce.FailurePermanent, category: bounce.CategoryRecipientUnknown, suppression: bounce.SuppressionConsider, classCode: "5.1.1", bounceType: "Permanent"},
			{recipient: "carol@example.net", typ: delivery.TypeBounced, at: "2026-11-20T10:00:02.004Z", code: 550, enhanced: "5.7.1",
				failure: bounce.FailurePermanent, category: bounce.CategoryPolicy, suppression: bounce.SuppressionNo, classCode: "5.7.1", bounceType: "Permanent"},
		}},
		{"sns-notification-bounce.json", []want{
			{recipient: "dave@example.net", typ: delivery.TypeBounced, at: "2026-11-20T13:00:00Z", code: 452, enhanced: "4.2.2",
				failure: bounce.FailureTemporary, category: bounce.CategoryMailboxFull, suppression: bounce.SuppressionNo, classCode: "4.2.2", bounceType: "Transient"},
		}},
		{"event-delivery-delay.json", []want{
			{recipient: "dave@example.net", typ: delivery.TypeDeferred, at: "2026-11-20T10:15:00Z", code: 452, enhanced: "4.2.2",
				failure: bounce.FailureTemporary, category: bounce.CategoryMailboxFull, suppression: bounce.SuppressionNo, classCode: "4.2.2"},
		}},
		{"event-complaint.json", []want{
			{recipient: "alice@example.net", typ: delivery.TypeComplained, at: "2026-11-20T12:30:00Z", feedback: "abuse"},
		}},
		{"event-reject.json", []want{
			{recipient: "erin@example.net", typ: delivery.TypeRejected, at: "2026-11-20T11:00:00Z"},
		}},
		{"event-rendering-failure.json", []want{
			{recipient: "frank@example.net", typ: delivery.TypeRejected, at: "2026-11-20T11:05:00Z"},
		}},
		{"event-open.json", nil},
		{"event-subscription.json", nil},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			events := parseFixture(t, tt.file)
			if len(events) != len(tt.want) {
				t.Fatalf("got %d events, want %d: %+v", len(events), len(tt.want), events)
			}
			for i, w := range tt.want {
				e := events[i]
				at, _ := time.Parse(time.RFC3339Nano, w.at)
				if e.Recipient != w.recipient || e.Type != w.typ || !e.At.Equal(at) {
					t.Errorf("event %d: %s %s %s, want %s %s %s", i, e.Recipient, e.Type, e.At, w.recipient, w.typ, at)
				}
				if e.Source != Name || e.ConnectionID != conn || e.ProviderMessageID == "" || len(e.Key) != 64 || e.MessageID != "" {
					t.Errorf("event %d identity: %+v", i, e)
				}
				if e.Reply.Code != w.code || e.Reply.Enhanced != w.enhanced {
					t.Errorf("event %d reply: %+v, want %d %s", i, e.Reply, w.code, w.enhanced)
				}
				c := e.Classification
				if c.Failure != w.failure || c.Category != w.category || c.Suppression != w.suppression || c.Code != w.classCode {
					t.Errorf("event %d classification: %+v, want %s %s %s %s", i, c, w.failure, w.category, w.suppression, w.classCode)
				}
				if w.failure != "" && c.RulesVersion != bounce.RulesVersion {
					t.Errorf("event %d rules version %d", i, c.RulesVersion)
				}
				if e.BounceType != w.bounceType || e.FeedbackType != w.feedback {
					t.Errorf("event %d: bounce type %q feedback %q", i, e.BounceType, e.FeedbackType)
				}
			}
		})
	}
}

func TestParseKeepsReasonText(t *testing.T) {
	if e := parseFixture(t, "event-reject.json")[0]; e.Reply.Text != "Bad content" {
		t.Errorf("reject text %q", e.Reply.Text)
	}
	if e := parseFixture(t, "event-rendering-failure.json")[0]; !strings.Contains(e.Reply.Text, "rendering data") {
		t.Errorf("rendering failure text %q", e.Reply.Text)
	}
	if e := parseFixture(t, "event-delivery.json")[0]; e.Reply.RemoteMTA != "203.0.113.25" || e.Reply.Text != "Message received" {
		t.Errorf("delivery reply %+v", e.Reply)
	}
}

func TestParseReadsTheMail(t *testing.T) {
	e := parseFixture(t, "event-delivery.json")[0]
	m := e.Mail
	if m.From != "news@mail.example.net" || m.Subject != "Novembro na Example" || m.HeaderMessageID != "<n-2026-11@mail.example.net>" ||
		!m.SentAt.Equal(time.Date(2026, 11, 20, 10, 0, 0, 120_000_000, time.UTC)) {
		t.Errorf("mail %+v", m)
	}
	if len(m.Headers) != 4 || m.Headers[2] != (delivery.Header{Name: "Subject", Value: "=?UTF-8?Q?Novembro_na_Example?="}) {
		t.Errorf("headers %+v", m.Headers)
	}
	if e := parseFixture(t, "event-reject.json")[0]; e.Mail.From != "news@mail.example.net" || e.Mail.Subject != "" || e.Mail.Headers != nil {
		t.Errorf("a mail without common headers: %+v", e.Mail)
	}
}

func TestKeyIsDeterministic(t *testing.T) {
	a := parseFixture(t, "event-delivery.json")
	b := parseFixture(t, "eventbridge-delivery.json")
	if a[0].Key != b[0].Key {
		t.Errorf("the same delivery through two routes has keys %s and %s", a[0].Key, b[0].Key)
	}
	send := parseFixture(t, "event-send.json")
	if send[0].Key == send[1].Key {
		t.Error("two recipients share a key")
	}
	if send[0].Key == a[0].Key {
		t.Error("send and delivery of one recipient share a key")
	}
	again := parseFixture(t, "event-send.json")
	if again[0].Key != send[0].Key {
		t.Error("parsing twice gives a different key")
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"not JSON", `{"eventType":`},
		{"empty object", `{}`},
		{"array", `[]`},
		{"unknown event type", `{"eventType":"Teleport","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":["a@example.net"]}}`},
		{"no message id", `{"eventType":"Send","mail":{"timestamp":"2026-11-20T10:00:00Z","destination":["a@example.net"]}}`},
		{"no recipients", `{"eventType":"Send","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":[]}}`},
		{"empty recipient", `{"eventType":"Send","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":[" "]}}`},
		{"bad timestamp", `{"eventType":"Send","mail":{"messageId":"m","timestamp":"yesterday","destination":["a@example.net"]}}`},
		{"bounce without bounce", `{"eventType":"Bounce","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":["a@example.net"]}}`},
		{"delivery without delivery", `{"notificationType":"Delivery","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":["a@example.net"]}}`},
		{"SNS envelope with a non-JSON message", `{"Type":"Notification","Message":"hello"}`},
		{"nested too deep", `{"Type":"Notification","Message":"{\"Type\":\"Notification\",\"Message\":\"{\\\"Type\\\":\\\"Notification\\\",\\\"Message\\\":\\\"{}\\\"}\"}"}`},
		{"too large", `{"eventType":"Send","x":"` + strings.Repeat("a", MaxBodyBytes) + `"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events, err := Parse([]byte(tt.body), conn)
			if !errors.Is(err, ErrNotEvent) || events != nil {
				t.Fatalf("Parse = %v, %v; want ErrNotEvent", events, err)
			}
		})
	}
}

func TestParseSubscriptionConfirmationIsNotAnEvent(t *testing.T) {
	_, err := Parse(fixture(t, "sns-subscription-confirmation.json"), conn)
	if !errors.Is(err, ErrNotEvent) || !strings.Contains(err.Error(), "SubscriptionConfirmation") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseErrorsNameNoAddress(t *testing.T) {
	_, err := Parse([]byte(`{"eventType":"Bounce","mail":{"messageId":"m","timestamp":"bad","destination":["secret-person@example.net"]},"bounce":{"timestamp":"bad","bouncedRecipients":[{"emailAddress":"secret-person@example.net"}]}}`), conn)
	if err == nil || strings.Contains(err.Error(), "secret-person") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseNotificationWithoutAction(t *testing.T) {
	body := `{"notificationType":"Bounce","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":["a@example.net"]},
		"bounce":{"bounceType":"Permanent","bounceSubType":"General","timestamp":"2026-11-20T10:00:01Z",
		"bouncedRecipients":[{"emailAddress":"a@example.net","status":"5.1.1"}]}}`
	events, err := Parse([]byte(body), conn)
	if err != nil {
		t.Fatal(err)
	}
	c := events[0].Classification
	if c.Failure != bounce.FailurePermanent || c.Suppression != bounce.SuppressionConsider || c.Code != "5.1.1" || events[0].Reply.Enhanced != "5.1.1" {
		t.Fatalf("classification %+v reply %+v", c, events[0].Reply)
	}
}

func TestParseComplaintWithoutFeedbackType(t *testing.T) {
	body := `{"notificationType":"Complaint","mail":{"messageId":"m","timestamp":"2026-11-20T10:00:00Z","destination":["a@example.net"]},
		"complaint":{"timestamp":"2026-11-20T10:00:01Z","complainedRecipients":[{"emailAddress":"a@example.net"}]}}`
	events, err := Parse([]byte(body), conn)
	if err != nil || len(events) != 1 || events[0].Type != delivery.TypeComplained || events[0].FeedbackType != "" {
		t.Fatalf("events %+v, err %v", events, err)
	}
}

func FuzzParse(f *testing.F) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		f.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			b, err := os.ReadFile(filepath.Join("testdata", e.Name()))
			if err != nil {
				f.Fatal(err)
			}
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		events, err := Parse(body, conn)
		if err != nil {
			if !errors.Is(err, ErrNotEvent) {
				t.Fatalf("error %v does not wrap ErrNotEvent", err)
			}
			return
		}
		for _, e := range events {
			if e.Key == "" || e.Recipient == "" || e.ProviderMessageID == "" {
				t.Fatalf("incomplete event %+v", e)
			}
			if _, err := json.Marshal(e); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestParseReadsRegionIdentityAndConfigurationSet(t *testing.T) {
	events := parseFixture(t, "event-send.json")
	for _, e := range events {
		if e.Region != "us-east-1" || e.Identity != "mail.example.net" || e.ConfigurationSet != "afluem-observe" {
			t.Errorf("event %s: region %q identity %q set %q", e.Recipient, e.Region, e.Identity, e.ConfigurationSet)
		}
	}
	for arn, want := range map[string][2]string{
		"arn:aws:ses:eu-west-1:123456789012:identity/news@example.org": {"eu-west-1", "news@example.org"},
		"arn:aws:ses:eu-west-1:123456789012:configuration-set/x":       {"eu-west-1", ""},
		"arn:aws:sns:eu-west-1:123456789012:topic":                     {"", ""},
		"": {"", ""},
	} {
		if r, i := identityOf(arn); r != want[0] || i != want[1] {
			t.Errorf("identityOf(%q) = %q, %q", arn, r, i)
		}
	}
}
