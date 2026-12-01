package suppressions_test

import (
	"testing"
	"time"

	"github.com/afluem/suppression"
	"github.com/afluem/suppression/storetest"

	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/suppressions"
)

func TestStore(t *testing.T) {
	pool := connectiontest.Database(t)
	storetest.Run(t, func(t *testing.T) suppression.Store {
		if _, err := pool.Exec(t.Context(), "TRUNCATE suppression_records"); err != nil {
			t.Fatal(err)
		}
		return suppressions.NewStore(pool)
	})
}

func TestListChecksTopics(t *testing.T) {
	pool := connectiontest.Database(t)
	list := suppressions.New(pool)
	for _, r := range []suppression.Record{
		{Recipient: "Ana@Example.NET", Topic: suppression.AllMarketing, Reason: suppression.ReasonComplaint, Source: "fbl:abuse"},
		{Recipient: "bob@example.net", Topic: "product-updates", Reason: suppression.ReasonUnsubscribe},
		{Recipient: "carol@example.net", Topic: suppression.AllMail, Reason: suppression.ReasonSoftBounce, ExpiresAt: time.Now().Add(time.Hour)},
	} {
		r.Tenant = suppressions.Tenant
		if _, err := list.Suppress(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		recipient, topic string
		transactional    bool
		want             suppression.Status
	}{
		{"Ana@example.net", "product-updates", false, suppression.StatusSuppressed},
		{"Ana@example.net", "", true, suppression.StatusNotSuppressed},
		{"bob@example.net", "product-updates", false, suppression.StatusSuppressed},
		{"bob@example.net", "events", false, suppression.StatusNotSuppressed},
		{"carol@example.net", "", true, suppression.StatusSuppressed},
		{"dave@example.net", "events", false, suppression.StatusNotSuppressed},
	} {
		d, err := list.Check(t.Context(), suppression.Request{Tenant: suppressions.Tenant, Recipient: tc.recipient, Topic: tc.topic, Transactional: tc.transactional})
		if err != nil || d.Status != tc.want {
			t.Errorf("%s %q transactional=%v: %s, %v", tc.recipient, tc.topic, tc.transactional, d.Status, err)
		}
	}
}
