package listeners

import (
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/afluem/afluem/internal/clientip"
	"github.com/afluem/afluem/internal/metrics"
)

// refusal is the reply to a connection past a session limit: RFC 5321
// 421, which a client takes as try again later.
const refusal = "421 4.7.0 too many connections, try again later\r\n"

// Limit returns l with at most total connections open at once, and at
// most perIP from one client address. A connection past either is
// answered 421 and closed without reaching the SMTP server, and counted
// in afluem_smtp_sessions_refused_total; the open ones are
// afluem_smtp_sessions{listener=name}.
func Limit(l net.Listener, name string, total, perIP int) net.Listener {
	return &limited{Listener: l, name: name, total: total, perIP: perIP, open: map[netip.Addr]int{}}
}

type limited struct {
	net.Listener
	name         string
	total, perIP int

	mu    sync.Mutex
	count int
	open  map[netip.Addr]int
}

func (l *limited) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip := clientip.Parse(c.RemoteAddr().String())
		if limit := l.admit(ip); limit != "" {
			metrics.SMTPRefused.WithLabelValues(l.name, limit).Inc()
			go refuse(c)
			continue
		}
		metrics.SMTPSessions.WithLabelValues(l.name).Inc()
		return &conn{Conn: c, release: func() { l.release(ip) }}, nil
	}
}

// admit counts a connection from ip, or names the limit it is past.
func (l *limited) admit(ip netip.Addr) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.count >= l.total:
		return "total"
	case l.open[ip] >= l.perIP:
		return "per_ip"
	}
	l.count++
	l.open[ip]++
	return ""
}

func (l *limited) release(ip netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.count--
	if l.open[ip]--; l.open[ip] <= 0 {
		delete(l.open, ip)
	}
	metrics.SMTPSessions.WithLabelValues(l.name).Dec()
}

func refuse(c net.Conn) {
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte(refusal))
	_ = c.Close()
}

// conn releases its place once, on the first Close.
type conn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *conn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}
