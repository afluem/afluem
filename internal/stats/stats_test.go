package stats

import (
	"math"
	"testing"

	"github.com/afluem/afluem/internal/rollups"
)

func TestPercentileInterpolatesWithinTheBin(t *testing.T) {
	var h [rollups.Bins]int64
	if _, ok := Percentile(h, 0.5); ok {
		t.Fatal("a percentile without latencies")
	}
	h[2] = 10
	if v, _ := Percentile(h, 0.5); math.Abs(v-3.5) > 1e-9 {
		t.Errorf("p50 of ten in [2s, 5s): %v, want 3.5", v)
	}
	h[0], h[11] = 10, 80
	if v, _ := Percentile(h, 0.1); math.Abs(v-1) > 1e-9 {
		t.Errorf("p10: %v, want 1", v)
	}
	if v, _ := Percentile(h, 0.95); v != 3600 {
		t.Errorf("p95 in the open bin: %v, want its lower bound 3600", v)
	}
}

func TestValues(t *testing.T) {
	g := Group{Counts: rollups.Counts{Sent: 10, Delivered: 8, Deferred: 3, Returned: 1, ReturnedRecipient: 1, Latency: [rollups.Bins]int64{4, 2, 2}},
		Domains: map[string]bool{"a.example": true, "b.example": true}, Peak: 7, HasPeak: true}
	v := Values(g, []string{"sent", "delivered_rate", "deferred_rate", "deferral_attempts", "latency_1s_5s", "latency_over_5m",
		"sending_domains", "peak_per_minute", "delivered_tls", "attempts_1", "sources", "bogus"})
	want := map[string]float64{"sent": 10, "delivered_rate": 0.8, "deferred_rate": 0.3, "deferral_attempts": 3, "latency_1s_5s": 4,
		"latency_over_5m": 0, "sending_domains": 2, "peak_per_minute": 1.4}
	for k, w := range want {
		if v[k] == nil || math.Abs(*v[k]-w) > 1e-9 {
			t.Errorf("%s = %v, want %v", k, v[k], w)
		}
	}
	for _, k := range []string{"delivered_tls", "attempts_1", "sources", "bogus"} {
		if v[k] != nil {
			t.Errorf("%s = %v, want null", k, *v[k])
		}
	}
	empty := Values(Group{}, []string{"delivered_rate", "latency_p50", "peak_per_minute", "sent"})
	if empty["delivered_rate"] != nil || empty["latency_p50"] != nil || empty["peak_per_minute"] != nil || *empty["sent"] != 0 {
		t.Errorf("nothing sent: %v", empty)
	}
	noTiming := Values(Group{Counts: rollups.Counts{Sent: 1, Delivered: 1}}, []string{"latency_under_1s"})
	if noTiming["latency_under_1s"] != nil {
		t.Errorf("a delivery without latency gives bin counts: %v", *noTiming["latency_under_1s"])
	}
}

func TestTLSAndAttemptsDivideByTheDeliveriesWhoseAttemptIsKnown(t *testing.T) {
	g := Group{Counts: rollups.Counts{Sent: 12, Delivered: 10, DeliveredTLS: 6, Attempts: [4]int64{5, 2, 1, 0}}}
	v := Values(g, []string{"delivered_tls", "tls_rate", "delivered_first_attempt", "first_attempt_rate", "attempts_1", "attempts_2", "attempts_3_5", "attempts_6_plus"})
	want := map[string]float64{"delivered_tls": 6, "tls_rate": 0.75, "delivered_first_attempt": 5, "first_attempt_rate": 0.625,
		"attempts_1": 5, "attempts_2": 2, "attempts_3_5": 1, "attempts_6_plus": 0}
	for k, w := range want {
		if v[k] == nil || math.Abs(*v[k]-w) > 1e-9 {
			t.Errorf("%s = %v, want %v", k, v[k], w)
		}
	}
	unknown := Values(Group{Counts: rollups.Counts{Sent: 3, Delivered: 3}}, []string{"tls_rate", "first_attempt_rate", "delivered_tls"})
	for k, x := range unknown {
		if x != nil {
			t.Errorf("%s = %v for deliveries whose attempt is unknown, want null", k, *x)
		}
	}
}
