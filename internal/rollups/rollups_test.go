package rollups

import (
	"testing"
	"time"

	"github.com/afluem/bounce"

	"github.com/afluem/afluem/internal/delivery"
)

func TestLatencyBin(t *testing.T) {
	for d, want := range map[time.Duration]int{
		0: 0, 999 * time.Millisecond: 0, time.Second: 1, 4 * time.Second: 2, 5 * time.Second: 3,
		59 * time.Second: 5, time.Minute: 6, 59 * time.Minute: 10, time.Hour: 11, 48 * time.Hour: 11,
	} {
		if got := LatencyBin(d); got != want {
			t.Errorf("%s: bin %d, want %d", d, got, want)
		}
	}
}

func TestFromEventCountsByEventTime(t *testing.T) {
	sent := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	at := sent.Add(3 * time.Second)
	ev := func(typ delivery.Type, cat bounce.Category) delivery.Event {
		return delivery.Event{Type: typ, At: at, Classification: delivery.Classification{Category: cat}}
	}
	if c := FromEvent(ev(delivery.TypeAccepted, ""), sent); c != (Counts{Sent: 1}) {
		t.Errorf("accepted %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeDelivered, ""), sent); c.Delivered != 1 || c.Latency[2] != 1 {
		t.Errorf("delivered %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeDelivered, ""), time.Time{}); c.Delivered != 1 || c.Latency != [Bins]int64{} {
		t.Errorf("delivered without a send time %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeBounced, bounce.CategoryRecipientUnknown), sent); c != (Counts{Returned: 1, ReturnedRecipient: 1}) {
		t.Errorf("bounced %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeRejected, bounce.CategoryContent), sent); c != (Counts{Returned: 1, ReturnedPolicy: 1}) {
		t.Errorf("rejected %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeBounced, bounce.CategoryExpired), sent); c != (Counts{Returned: 1, ReturnedExpired: 1}) {
		t.Errorf("expired %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeDeferred, ""), sent); c != (Counts{Deferred: 1}) {
		t.Errorf("deferred %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeComplained, ""), sent); c != (Counts{Complained: 1}) {
		t.Errorf("complained %+v", c)
	}
	if c := FromEvent(ev(delivery.TypeUnsubscribed, ""), sent); !c.Zero() {
		t.Errorf("unsubscribed %+v", c)
	}
}

func TestKeyOf(t *testing.T) {
	k := KeyOf(time.Date(2026, 11, 20, 10, 7, 59, 0, time.UTC), "Ana@GMail.com", "", "News <news@Mail.Example.com>")
	if k.Bucket != time.Date(2026, 11, 20, 10, 5, 0, 0, time.UTC) || k.Mailbox != "gmail" || k.SendingDomain != "mail.example.com" {
		t.Errorf("%+v", k)
	}
	if k := KeyOf(time.Now(), "bob@corp.example.org", "Example.com", "x@y.z"); k.Mailbox != "other" || k.SendingDomain != "example.com" {
		t.Errorf("%+v", k)
	}
}

func TestADeliveryCountsItsAttemptAndTLS(t *testing.T) {
	for n, bin := range map[int]int{1: 0, 2: 1, 3: 2, 5: 2, 6: 3, 40: 3} {
		if got := AttemptBin(n); got != bin {
			t.Errorf("AttemptBin(%d) = %d, want %d", n, got, bin)
		}
	}
	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	c := FromEvent(delivery.Event{Type: delivery.TypeDelivered, At: at, Attempt: 2, TLS: true}, at)
	if c.Attempts != [4]int64{0, 1, 0, 0} || c.DeliveredTLS != 1 {
		t.Errorf("second attempt over TLS: %+v", c)
	}
	c = FromEvent(delivery.Event{Type: delivery.TypeDelivered, At: at, TLS: true}, at)
	if c.Attempts != [4]int64{} || c.DeliveredTLS != 0 {
		t.Errorf("a delivery whose attempt is unknown counts TLS or attempts: %+v", c)
	}
	c = FromEvent(delivery.Event{Type: delivery.TypeDeferred, At: at, Attempt: 1, TLS: true}, at)
	if c.Attempts != [4]int64{} || c.DeliveredTLS != 0 {
		t.Errorf("a deferral counts TLS or attempts: %+v", c)
	}
}
