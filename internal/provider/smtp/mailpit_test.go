package smtp

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/afluem/afluem/internal/delivery"
)

// The image of deploy/compose/compose.dev.yaml.
const mailpitImage = "axllent/mailpit:v1.33.1@sha256:aef2aacc11f075ec0fb6874275ee4a421e688e11a96ebb296134d1735c7761ce"

func TestSendThroughMailpit(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}
	testcontainers.SkipIfProviderIsNotHealthy(t)
	ctx := context.Background()
	c, err := testcontainers.Run(ctx, mailpitImage,
		testcontainers.WithExposedPorts("1025/tcp", "8025/tcp"),
		testcontainers.WithEnv(map[string]string{
			"MP_SMTP_TLS_CERT":         "sans:mailpit.test",
			"MP_SMTP_TLS_KEY":          "sans:mailpit.test",
			"MP_SMTP_REQUIRE_STARTTLS": "true",
			"MP_SMTP_AUTH_ACCEPT_ANY":  "true",
		}),
		testcontainers.WithWaitStrategy(wait.ForListeningPort("1025/tcp"), wait.ForHTTP("/livez").WithPort("8025/tcp")),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatal(err)
	}
	smtpAddr, err := c.PortEndpoint(ctx, "1025/tcp", "")
	if err != nil {
		t.Fatal(err)
	}
	api, err := c.PortEndpoint(ctx, "8025/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(smtpAddr)
	p, _ := strconv.Atoi(port)
	tr, err := New(Config{
		Host:     host,
		Port:     p,
		Username: "afluem",
		Password: "secret-example",
		TLS:      &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tr.Close() }()

	reply, err := tr.Send(ctx, delivery.Message{
		ID:   "0193-outbox",
		From: "b+0193-outbox@bounce.example.com",
		To:   []string{"alice@example.net"},
		Raw:  []byte("From: news@example.com\r\nTo: alice@example.net\r\nSubject: Through Mailpit\r\nMessage-ID: <0193-outbox@example.com>\r\n\r\nHello\r\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Code != 250 {
		t.Fatalf("reply %+v", reply)
	}

	get := func(path string, into any) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, api+path, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if err := json.NewDecoder(res.Body).Decode(into); err != nil {
			t.Fatal(err)
		}
	}
	var list struct {
		Messages []struct {
			ID      string `json:"ID"`
			Subject string `json:"Subject"`
		} `json:"messages"`
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		get("/api/v1/messages", &list)
		if len(list.Messages) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(list.Messages) != 1 || list.Messages[0].Subject != "Through Mailpit" {
		t.Fatalf("Mailpit holds %+v", list.Messages)
	}
	var msg struct {
		ReturnPath string `json:"ReturnPath"`
	}
	get("/api/v1/message/"+list.Messages[0].ID, &msg)
	if msg.ReturnPath != "b+0193-outbox@bounce.example.com" {
		t.Errorf("return path %q, want the VERP envelope sender", msg.ReturnPath)
	}
}
