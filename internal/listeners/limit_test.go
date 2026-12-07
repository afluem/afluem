package listeners_test

import (
	"bufio"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/afluem/afluem/internal/listeners"
	"github.com/afluem/afluem/internal/metrics"
)

func TestLimitRefusesPastTheSessionLimits(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := listeners.Limit(raw, "test", 3, 2)
	defer l.Close()
	accepted := make(chan net.Conn, 10)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 ready\r\n"))
			accepted <- c
		}
	}()
	greet := func() string {
		t.Helper()
		c, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(line)
	}
	refused := testutil.ToFloat64(metrics.SMTPRefused.WithLabelValues("test", "per_ip"))
	for i := range 2 {
		if got := greet(); got != "220 ready" {
			t.Fatalf("session %d: %q", i+1, got)
		}
	}
	if got := greet(); got != "421 4.7.0 too many connections, try again later" {
		t.Fatalf("third session from one address: %q", got)
	}
	if n := testutil.ToFloat64(metrics.SMTPRefused.WithLabelValues("test", "per_ip")) - refused; n != 1 {
		t.Fatalf("refused counter rose by %v", n)
	}
	if n := testutil.ToFloat64(metrics.SMTPSessions.WithLabelValues("test")); n != 2 {
		t.Fatalf("%v open sessions, want 2", n)
	}
	c := <-accepted
	_ = c.Close()
	_ = c.Close()
	deadline := time.Now().Add(5 * time.Second)
	for testutil.ToFloat64(metrics.SMTPSessions.WithLabelValues("test")) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("a closed session still counts")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := greet(); got != "220 ready" {
		t.Fatalf("after a session ended: %q", got)
	}
}

func TestLimitCountsTheTotal(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := listeners.Limit(raw, "total-test", 1, 1)
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 ready\r\n"))
		}
	}()
	before := testutil.ToFloat64(metrics.SMTPRefused.WithLabelValues("total-test", "total"))
	for _, want := range []string{"220 ready", "421 4.7.0 too many connections, try again later"} {
		c, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		line, _ := bufio.NewReader(c).ReadString('\n')
		if strings.TrimSpace(line) != want {
			t.Fatalf("got %q, want %q", line, want)
		}
	}
	if n := testutil.ToFloat64(metrics.SMTPRefused.WithLabelValues("total-test", "total")) - before; n != 1 {
		t.Fatalf("total refusals rose by %v", n)
	}
}
