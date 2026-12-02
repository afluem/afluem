package worker

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/delivery"
	"github.com/afluem/afluem/internal/provider/ses"
	"github.com/afluem/afluem/internal/provider/smtp"
	"github.com/afluem/afluem/internal/send"
	"github.com/afluem/afluem/internal/store"
)

// NewDispatcher returns the dispatcher of the worker role: it sends the
// outbox of every connection in send mode, through an SMTP relay or
// Amazon SES, keeping up to cfg.Concurrency SMTP sessions per relay.
// Messages are not signed: the relay or SES signs them with DKIM.
func NewDispatcher(pool *pgxpool.Pool, log *slog.Logger, cfg send.Config, metrics *send.Metrics) *send.Dispatcher {
	return send.NewDispatcher(pool, cfg, func(ctx context.Context, c store.ProviderConnection) (delivery.Transport, error) {
		return Transport(ctx, c, cfg.Concurrency)
	}, &send.Builder{}, metrics, log)
}

// Transport builds the transport of a connection in send mode. An SMTP
// connection reads its password from the file named in
// smtp_password_file, so the database holds no secret.
func Transport(ctx context.Context, c store.ProviderConnection, poolSize int) (delivery.Transport, error) {
	switch c.Provider {
	case smtp.Name:
		cfg := smtp.Config{Host: value(c.SmtpHost), Username: value(c.SmtpUsername), PoolSize: poolSize}
		if c.SmtpPort != nil {
			cfg.Port = int(*c.SmtpPort)
		}
		if path := value(c.SmtpPasswordFile); path != "" {
			b, err := os.ReadFile(path) //nolint:gosec // G304: the operator names the secret file of the connection
			if err != nil {
				return nil, fmt.Errorf("worker: read the SMTP password file of connection %s: %w", c.ID.String(), err)
			}
			cfg.Password = strings.TrimSpace(string(b))
		}
		return smtp.New(cfg)
	case ses.Name:
		return ses.NewSender(ctx, ses.Access{Region: value(c.Region), RoleARN: value(c.RoleArn), ExternalID: value(c.ExternalID)}, value(c.SesConfigurationSet))
	}
	return nil, fmt.Errorf("worker: provider %q cannot send", c.Provider)
}

func value(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
