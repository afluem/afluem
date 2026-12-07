package listeners

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/emersion/go-smtp"
)

// SMTP holds what the SMTP listeners of the instance, submission and
// inbound, share.
type SMTP struct {
	// Name prefixes errors and log records.
	Name string
	// Hostname is the name the listener gives in its greeting.
	Hostname string
	// Certificate returns the certificate STARTTLS presents.
	Certificate     func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	MaxMessageBytes int64
	MaxRecipients   int
	Log             *slog.Logger
}

// Serve accepts connections on l for backend until ctx ends. listening,
// when set, is called once before the first connection is accepted.
func (s SMTP) Serve(ctx context.Context, l net.Listener, backend smtp.Backend, listening func()) error {
	srv := smtp.NewServer(backend)
	srv.Domain = s.Hostname
	srv.TLSConfig = &tls.Config{GetCertificate: s.Certificate, MinVersion: tls.VersionTLS12}
	srv.MaxMessageBytes = s.MaxMessageBytes
	srv.MaxRecipients = s.MaxRecipients
	srv.ReadTimeout = 5 * time.Minute
	srv.WriteTimeout = time.Minute
	srv.ErrorLog = logger{s.Log, s.Name}
	stop := context.AfterFunc(ctx, func() {
		_ = l.Close()
		_ = srv.Close()
	})
	defer stop()
	if listening != nil {
		listening()
	}
	err := srv.Serve(l)
	if ctx.Err() != nil || errors.Is(err, smtp.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("%s: %w", s.Name, err)
}

type logger struct {
	log  *slog.Logger
	name string
}

func (l logger) Printf(format string, v ...any) {
	l.log.Warn(l.name, "error", fmt.Sprintf(format, v...))
}

func (l logger) Println(v ...any) { l.log.Warn(l.name, "error", fmt.Sprint(v...)) }
