// Package rekey seals every stored secret again under the current key of
// the AFLUEM_SECRET_KEY keyring after a rotation: DKIM private keys,
// webhook signing secrets and the ACME account and certificates. Once no
// value names an older key, that key can leave the ring.
package rekey

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/afluem/afluem/internal/certs"
	"github.com/afluem/afluem/internal/secrets"
	"github.com/afluem/afluem/internal/store"
	"github.com/afluem/afluem/internal/webhooks"
)

// Batch is the most values of one table a pass seals again.
const Batch = 500

// Rekey seals stored values again under the current key.
type Rekey struct {
	Pool *pgxpool.Pool
	Box  *secrets.Box
	Log  *slog.Logger
}

// Once seals again up to Batch values of each table that an older key or
// the legacy format sealed, and returns how many it sealed. A value no key
// of the ring opens is logged and left as it is.
func (r *Rekey) Once(ctx context.Context) (int, error) {
	q := store.New(r.Pool)
	id := int32(r.Box.ID())
	total := 0
	domains, err := q.StaleDomainKeys(ctx, store.StaleDomainKeysParams{KeyID: id, Max: Batch})
	if err != nil {
		return total, fmt.Errorf("rekey: domains: %w", err)
	}
	for _, d := range domains {
		n, err := r.reseal(ctx, "domain", d.Name, d.DkimPrivateKey, d.Name, func(sealed []byte) (int64, error) {
			return q.ResealDomainKey(ctx, store.ResealDomainKeyParams{Sealed: sealed, ID: d.ID, Old: d.DkimPrivateKey})
		})
		if err != nil {
			return total, err
		}
		total += n
	}
	hooks, err := q.StaleWebhookSecrets(ctx, store.StaleWebhookSecretsParams{KeyID: id, Max: Batch})
	if err != nil {
		return total, fmt.Errorf("rekey: webhooks: %w", err)
	}
	for _, w := range hooks {
		n, err := r.reseal(ctx, "webhook", w.ID.String(), w.Secret, webhooks.SecretLabel(w.ID.String()), func(sealed []byte) (int64, error) {
			return q.ResealWebhookSecret(ctx, store.ResealWebhookSecretParams{Sealed: sealed, ID: w.ID, Old: w.Secret})
		})
		if err != nil {
			return total, err
		}
		total += n
	}
	entries, err := q.StaleACMEEntries(ctx, store.StaleACMEEntriesParams{KeyID: id, Max: Batch})
	if err != nil {
		return total, fmt.Errorf("rekey: acme: %w", err)
	}
	for _, e := range entries {
		n, err := r.reseal(ctx, "acme", e.Key, e.Sealed, certs.Label(e.Key), func(sealed []byte) (int64, error) {
			return q.ResealACMEEntry(ctx, store.ResealACMEEntryParams{Sealed: sealed, Key: e.Key, Old: e.Sealed})
		})
		if err != nil {
			return total, err
		}
		total += n
	}
	if total > 0 && r.Log != nil {
		r.Log.InfoContext(ctx, "secrets sealed again under the current key", "values", total)
	}
	return total, nil
}

func (r *Rekey) reseal(ctx context.Context, kind, name string, old []byte, label string, write func([]byte) (int64, error)) (int, error) {
	sealed, err := r.Box.Reseal(old, label)
	if err != nil {
		if r.Log != nil {
			r.Log.WarnContext(ctx, "a stored secret opens with no key of AFLUEM_SECRET_KEY", "kind", kind, "name", name)
		}
		return 0, nil
	}
	n, err := write(sealed)
	if err != nil {
		return 0, fmt.Errorf("rekey: %s %s: %w", kind, name, err)
	}
	return int(n), nil
}
