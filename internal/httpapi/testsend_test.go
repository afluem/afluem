package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/afluem/carrier/carriertest"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/domains"
	"github.com/afluem/afluem/internal/mta"
	"github.com/afluem/afluem/internal/secrets"
)

// testMX accepts every recipient but those starting with nobody, which
// it answers 550.
func testMX(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
				say("220 mx.example.org ESMTP")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					switch up := strings.ToUpper(strings.TrimSpace(line)); {
					case strings.HasPrefix(up, "EHLO"):
						say("250 mx.example.org")
					case strings.HasPrefix(up, "MAIL FROM:"):
						say("250 2.1.0 ok")
					case strings.HasPrefix(up, "RCPT TO:<NOBODY"):
						say("550 5.1.1 no such user")
					case strings.HasPrefix(up, "RCPT TO:"):
						say("250 2.1.5 ok")
					case up == "DATA":
						say("354 go ahead")
						for {
							l, err := r.ReadString('\n')
							if err != nil || l == ".\r\n" {
								break
							}
						}
						say("250 2.0.0 ok queued as T1")
					case up == "QUIT":
						say("221 bye")
						return
					default:
						say("250 ok")
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

type localMX struct{}

func (localMX) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if name == "example.org" {
		return []*net.MX{{Host: "mx.example.org.", Pref: 10}}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (localMX) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if host == "mx.example.org" || host == "mx.example.org." {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func TestSendTestDeliversAtOnce(t *testing.T) {
	pool := connectiontest.Database(t)
	box, _ := secrets.New(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if _, err := domains.Add(t.Context(), pool, box, "example.com", "mail.example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ips (pool_id, network_interface_id, public_address, private_address, allocation_id, association_id, allocated_at, reverse_dns_at, hostname, state)
		SELECT id, 'eni-1', '203.0.113.10', '127.0.0.1', 'eipalloc-1', 'eipassoc-1', now(), now(), 'o1.mail.example.com', 'active' FROM ip_pools WHERE name = 'default'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO ip_pools (name) VALUES ('empty')`); err != nil {
		t.Fatal(err)
	}
	a := &api{t: t, pool: pool, h: New(Deps{
		Pool: pool, Secrets: box, Hostname: "mail.example.com",
		Enqueuer: &mta.Enqueuer{Pool: pool, Secrets: box, Now: time.Now},
		Deliverer: &mta.Deliverer{
			Pool: pool, Resolver: localMX{}, Hostname: "mail.example.com", Port: testMX(t), Log: slog.New(slog.DiscardHandler),
			RetryBase: time.Minute, RetryMax: time.Hour, GiveUpAfter: time.Hour, Lease: time.Minute, Now: time.Now,
			Destination: carriertest.AnyDestination,
		},
	})}

	var sent TestSend
	a.do(http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@example.com","ip_pool":"default"}`, http.StatusOK, &sent)
	s := sent.Session
	if sent.Status != MessageStatusDelivered || s.Reply == nil || s.Reply.Code != 250 || s.Ip != "203.0.113.10" || !strings.HasPrefix(s.Mx, "mx.example.org:") || len(s.Transcript) == 0 {
		t.Fatalf("test send %+v", sent)
	}
	var m MessageDetail
	a.do(http.MethodGet, "/v1/messages/"+sent.MessageId, "", http.StatusOK, &m)
	if m.Subject != "Afluem test message" || m.To != "ops@example.org" || len(m.Sessions) != 1 || m.Sessions[0].Reply.Code != 250 {
		t.Fatalf("the message of the test %+v", m)
	}
	if m.Source == nil || *m.Source != (Source{Type: SourceTypeTest, Id: "test", Name: "Send test"}) || m.IpPool == nil || *m.IpPool != "default" {
		t.Fatalf("the test message's source %+v and pool %v", m.Source, m.IpPool)
	}
	var left int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM mta_queue`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left in the queue: %v", left, err)
	}

	var returned TestSend
	a.do(http.MethodPost, "/v1/test-sends", `{"to":"nobody@example.org","from":"postmaster@example.com","ip_pool":"default"}`, http.StatusOK, &returned)
	if returned.Status != MessageStatusReturned || returned.Session.Reply == nil || returned.Session.Reply.Code != 550 {
		t.Fatalf("returned test send %+v", returned)
	}

	a.do(http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@example.com","ip_pool":"bulk"}`, http.StatusNotFound, nil)
	a.do(http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@example.com","ip_pool":"empty"}`, http.StatusConflict, nil)
	a.do(http.MethodPost, "/v1/test-sends", `{"to":"ops@example.org","from":"postmaster@example.net","ip_pool":"default"}`, http.StatusUnprocessableEntity, nil)
	a.do(http.MethodPost, "/v1/test-sends", `{"to":"ops","from":"postmaster@example.com","ip_pool":"default"}`, http.StatusBadRequest, nil)
}
