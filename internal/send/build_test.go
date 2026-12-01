package send

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/delivery"
)

func testItem() Item {
	return Item{
		OutboxID:       "0193a1b2-0000-7000-8000-000000000001",
		SendID:         "0193a1b2-0000-7000-8000-0000000000aa",
		ConnectionID:   "0193a1b2-0000-7000-8000-0000000000cc",
		Recipient:      "alice@example.net",
		Fields:         map[string]string{"first_name": "Ana <b>&</b>", "topics_url": "https://afluem.example.com/t/abc"},
		UnsubscribeURL: "https://afluem.example.com/u/abc",
		Headers:        map[string]string{"X-Campaign": "Fall launch"},
		Subject:        "Olá {first_name}, news",
		HTML:           `<p style="color:red">Hi {first_name}</p><a href="{unsubscribe_url}">Unsubscribe</a> {unknown}`,
		Text:           "Hi {first_name}\nUnsubscribe: {unsubscribe_url}\nTopics: {topics_url}",
		From:           "Example News <news@example.com>",
		ReplyTo:        "support@example.com",
		Topic:          "product-updates",
		BounceDomain:   "bounce.example.com",
	}
}

func fixedBuilder() *Builder {
	return &Builder{Now: func() time.Time { return time.Date(2026, 12, 1, 15, 4, 5, 0, time.UTC) }}
}

func TestBuildParsesBack(t *testing.T) {
	it := testItem()
	m, err := fixedBuilder().Build(it)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != it.OutboxID || m.From != "b+"+it.OutboxID+"@bounce.example.com" || len(m.To) != 1 || m.To[0] != "alice@example.net" {
		t.Fatalf("envelope %+v", m)
	}
	if !bytes.Contains(m.Raw, []byte("\r\n\r\n")) || bytes.Contains(bytes.ReplaceAll(m.Raw, []byte("\r\n"), nil), []byte("\n")) {
		t.Fatal("message lines do not all end in CRLF")
	}

	msg, err := mail.ReadMessage(bytes.NewReader(m.Raw))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	dec := new(mime.WordDecoder)
	subject, err := dec.DecodeHeader(h.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	from, err := h.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Address != "news@example.com" || from[0].Name != "Example News" {
		t.Errorf("From %v, %v", from, err)
	}
	for name, want := range map[string]string{
		"To":                    "<alice@example.net>",
		"Reply-To":              "<support@example.com>",
		"Message-Id":            "<0193a1b2-0000-7000-8000-000000000001@example.com>",
		"Mime-Version":          "1.0",
		"List-Unsubscribe":      "<https://afluem.example.com/u/abc>",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
		"Feedback-Id":           "0193a1b2-0000-7000-8000-0000000000aa:0193a1b2-0000-7000-8000-0000000000cc:product-updates:afluem",
		"X-Campaign":            "Fall launch",
		"Date":                  "Tue, 01 Dec 2026 15:04:05 +0000",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if subject != "Olá Ana <b>&</b>, news" {
		t.Errorf("Subject %q", subject)
	}

	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("Content-Type %q, %v", h.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var types, bodies []string
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(p)
		if err != nil {
			t.Fatal(err)
		}
		types = append(types, p.Header.Get("Content-Type"))
		bodies = append(bodies, string(b))
	}
	if len(types) != 2 || types[0] != "text/plain; charset=utf-8" || types[1] != "text/html; charset=utf-8" {
		t.Fatalf("parts %q", types)
	}
	if want := "Hi Ana <b>&</b>\r\nUnsubscribe: https://afluem.example.com/u/abc\r\nTopics: https://afluem.example.com/t/abc"; bodies[0] != want {
		t.Errorf("text %q, want %q", bodies[0], want)
	}
	if want := `<p style="color:red">Hi Ana &lt;b&gt;&amp;&lt;/b&gt;</p><a href="https://afluem.example.com/u/abc">Unsubscribe</a> {unknown}`; bodies[1] != want {
		t.Errorf("html %q, want %q", bodies[1], want)
	}
}

func TestBuildWithoutBounceDomainOrUnsubscribe(t *testing.T) {
	it := testItem()
	it.BounceDomain, it.UnsubscribeURL, it.Headers, it.Topic = "", "", nil, ""
	m, err := fixedBuilder().Build(it)
	if err != nil {
		t.Fatal(err)
	}
	if m.From != "news@example.com" {
		t.Errorf("envelope sender %q, want the From address", m.From)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(m.Raw))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("List-Unsubscribe") != "" || msg.Header.Get("List-Unsubscribe-Post") != "" {
		t.Error("List-Unsubscribe without an unsubscribe URL")
	}
	if !strings.HasSuffix(msg.Header.Get("Feedback-Id"), ":none:afluem") {
		t.Errorf("Feedback-ID %q", msg.Header.Get("Feedback-Id"))
	}
}

type prefixSigner struct{}

func (prefixSigner) Sign(raw []byte) ([]byte, error) {
	return append([]byte("DKIM-Signature: v=1; d=example.com\r\n"), raw...), nil
}

func TestBuildSigns(t *testing.T) {
	b := fixedBuilder()
	b.Signer = prefixSigner{}
	m, err := b.Build(testItem())
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(m.Raw))
	if err != nil || msg.Header.Get("DKIM-Signature") != "v=1; d=example.com" {
		t.Fatalf("signature %q, %v", msg.Header.Get("DKIM-Signature"), err)
	}
}

func TestBuildRefusesUnsafeInput(t *testing.T) {
	for name, mod := range map[string]func(*Item){
		"header injection":   func(it *Item) { it.Headers = map[string]string{"X-A": "b\r\nBcc: eve@example.org"} },
		"reserved header":    func(it *Item) { it.Headers = map[string]string{"bcc": "eve@example.org"} },
		"bad header name":    func(it *Item) { it.Headers = map[string]string{"X A": "b"} },
		"http unsubscribe":   func(it *Item) { it.UnsubscribeURL = "http://afluem.example.com/u/abc" },
		"from without at":    func(it *Item) { it.From = "news" },
		"recipient":          func(it *Item) { it.Recipient = "not an address" },
		"missing outbox id":  func(it *Item) { it.OutboxID = "" },
		"reply-to not email": func(it *Item) { it.ReplyTo = "support" },
	} {
		it := testItem()
		mod(&it)
		if _, err := fixedBuilder().Build(it); err == nil {
			t.Errorf("%s: built", name)
		}
	}
	it := testItem()
	it.Fields = map[string]string{"first_name": "Ana\r\nBcc: eve@example.org"}
	m, err := fixedBuilder().Build(it)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(m.Raw))
	if err != nil || msg.Header.Get("Bcc") != "" {
		t.Errorf("a merge value with a line break added a header field: %v", err)
	}
}

func TestSentMailReadsTheBuiltHeader(t *testing.T) {
	raw := "From: News <news@example.com>\r\nSubject: =?utf-8?q?Ol=C3=A1_Ana?=\r\n =?utf-8?q?_e_Bia?=\r\nMessage-ID: <o1@example.com>\r\n\r\nbody"
	s := sentMail(delivery.Message{From: "b+o1@bounce.example.com", Raw: []byte(raw)})
	if s.From != "b+o1@bounce.example.com" || s.Subject != "Olá Ana e Bia" || s.HeaderMessageID != "<o1@example.com>" || s.domain != "example.com" || len(s.Headers) != 3 {
		t.Fatalf("%+v", s)
	}
	if !strings.Contains(string(s.headers), `"name":"Subject","value":"=?utf-8?q?Ol=C3=A1_Ana?= =?utf-8?q?_e_Bia?="`) {
		t.Errorf("headers %s", s.headers)
	}
}
