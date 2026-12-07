package sending_test

import (
	"errors"
	"mime"
	"mime/multipart"
	"net/http"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/ips"
	"github.com/afluem/afluem/internal/queue"
	"github.com/afluem/afluem/internal/sending"
)

func TestComposeAddsCcAndKeepsBccOutOfTheHeaders(t *testing.T) {
	raw, to, err := sending.Compose(sending.Email{
		From: "Acme <billing@example.com>", To: []string{"Ana <Ana@Example.org>"}, Cc: []string{"bia@example.org", "ana@example.org"},
		Bcc: []string{"tiago.ferraz@example.org"}, ReplyTo: []string{"help@example.com", "sales@example.com"}, Subject: "Receipt", Text: "Paid.",
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(to, ",") != "ana@example.org,bia@example.org,tiago.ferraz@example.org" {
		t.Fatalf("recipients %v", to)
	}
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if m.Header.Get("Cc") != "<bia@example.org>, <ana@example.org>" || m.Header.Get("Bcc") != "" || m.Header.Get("Reply-To") != "<help@example.com>, <sales@example.com>" {
		t.Fatalf("headers %v", m.Header)
	}
	if strings.Contains(string(raw), "tiago.ferraz") {
		t.Fatal("a bcc recipient is in the message")
	}
}

func TestComposeAttachesFilesAndInlineImages(t *testing.T) {
	raw, _, err := sending.Compose(sending.Email{
		From: "billing@example.com", To: []string{"ana@example.org"}, Subject: "Invoice", HTML: `<img src="cid:logo">`, Text: "Invoice",
		Attachments: []sending.Attachment{
			{Filename: "invoice 42.pdf", Content: []byte("%PDF-1.7")},
			{Filename: "logo.png", ContentID: "logo", Content: []byte{0x89, 'P', 'N', 'G'}},
		},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	kind, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/mixed" {
		t.Fatalf("%s %v", kind, err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	var parts []string
	for {
		p, err := r.NextRawPart()
		if err != nil {
			break
		}
		parts = append(parts, p.Header.Get("Content-Type")+"|"+p.Header.Get("Content-Disposition")+"|"+p.Header.Get("Content-Id"))
	}
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "multipart/alternative") ||
		parts[1] != `application/pdf|attachment; filename="invoice 42.pdf"|` || parts[2] != "image/png|inline; filename=logo.png|<logo>" {
		t.Fatalf("parts %q", parts)
	}
}

func TestComposeRefusesBadRequests(t *testing.T) {
	ok := sending.Email{From: "billing@example.com", To: []string{"ana@example.org"}, Subject: "x", Text: "x"}
	many := make([]string, 30)
	for i := range many {
		many[i] = "r" + strings.Repeat("x", i) + "@example.org"
	}
	for _, c := range []struct {
		change func(*sending.Email)
		want   string
	}{
		{func(e *sending.Email) { e.Cc = many; e.Bcc = many }, "at most 50 addresses together"},
		{func(e *sending.Email) { e.Cc = []string{"nope"} }, "cc must be an email address"},
		{func(e *sending.Email) { e.Attachments = []sending.Attachment{{Content: []byte("x")}} }, "attachments[0].filename is required"},
		{func(e *sending.Email) { e.Attachments = []sending.Attachment{{Filename: "a\r\nb"}} }, "attachments[0].filename must be one line"},
		{func(e *sending.Email) { e.Attachments = []sending.Attachment{{Filename: "a", ContentType: "nope"}} }, "content_type must be a media type"},
		{func(e *sending.Email) { e.Attachments = []sending.Attachment{{Filename: "a", ContentID: "<x>"}} }, "content_id must be"},
		{func(e *sending.Email) { e.Headers = map[string]string{"Bcc": "x"} }, "header Bcc is not allowed"},
	} {
		e := ok
		c.change(&e)
		_, _, err := sending.Compose(e, time.Now())
		if bad, isInvalid := errors.AsType[sending.Invalid](err); !isInvalid || !strings.Contains(bad.Error(), c.want) {
			t.Errorf("want %q, got %v", c.want, err)
		}
	}
}

func TestFailureOfMapsSendErrors(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{sending.Invalid("x"), http.StatusBadRequest, ""},
		{&queue.SourceLimitError{Limit: 1, RetryAfter: 1500 * time.Millisecond}, http.StatusTooManyRequests, ""},
		{sending.ErrUnavailable, http.StatusServiceUnavailable, sending.CodeSecretKeyMissing},
		{ips.ErrPoolNotFound, http.StatusUnprocessableEntity, sending.CodePoolNotFound},
		{queue.ErrKeyBusy, http.StatusConflict, ""},
		{queue.ErrTooLarge, http.StatusRequestEntityTooLarge, ""},
	} {
		f, ok := sending.FailureOf(c.err, "bulk")
		if !ok || f.Status != c.status || f.Code != c.code {
			t.Errorf("%v: %+v", c.err, f)
		}
	}
	if f, _ := sending.FailureOf(&queue.SourceLimitError{RetryAfter: 1500 * time.Millisecond}, ""); f.RetryAfter != 2 {
		t.Errorf("Retry-After %d", f.RetryAfter)
	}
	if _, ok := sending.FailureOf(errors.New("boom"), ""); ok {
		t.Error("an unknown error is answered as is")
	}
	if _, err := sending.Send(t.Context(), nil, sending.Request{Email: sending.Email{From: "a@example.com", To: []string{"b@example.org"}, Subject: "x", Text: "x"}}, time.Now()); !errors.Is(err, sending.ErrUnavailable) {
		t.Errorf("no enqueuer: %v", err)
	}
}
