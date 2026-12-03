package database

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestSkewOfUsesTheMiddleOfTheRoundTrip(t *testing.T) {
	before := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	after := before.Add(100 * time.Millisecond)
	if got := skewOf(before.Add(50*time.Millisecond), before, after); got != 0 {
		t.Errorf("skew %s, want 0 for a database at the middle", got)
	}
	if got := skewOf(before.Add(-10*time.Minute), before, after); got != -10*time.Minute-50*time.Millisecond {
		t.Errorf("skew %s, want a database behind to be negative", got)
	}
}

func TestClockWatchWarnsOnceAndReportsTheReturn(t *testing.T) {
	var logs bytes.Buffer
	reg := prometheus.NewRegistry()
	w, err := NewClockWatch(reg, nil, slog.New(slog.NewTextHandler(&logs, nil)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewClockWatch(reg, nil, nil, time.Minute); err == nil {
		t.Error("a second gauge on one registry registered")
	}
	steps := []struct {
		skew time.Duration
		err  error
	}{{time.Second, nil}, {-10 * time.Minute, nil}, {-9 * time.Minute, nil}, {0, errors.New("down")}, {MaxClockSkew, nil}, {MaxClockSkew + time.Millisecond, nil}}
	var i int
	w.skew = func(context.Context) (time.Duration, error) { return steps[i].skew, steps[i].err }
	gauges := []float64{1, -600, -540, -540, 2, 2.001}
	for i = range steps {
		w.measure(t.Context())
		if g := testutil.ToFloat64(w.gauge); g != gauges[i] {
			t.Errorf("step %d: gauge %v, want %v", i, g, gauges[i])
		}
	}
	out := logs.String()
	if n := strings.Count(out, `msg="database clock skew"`); n != 2 {
		t.Errorf("%d skew warnings, want one per excursion:\n%s", n, out)
	}
	if !strings.Contains(out, "skew=-10m0s") || strings.Count(out, "back in sync") != 1 || !strings.Contains(out, "error=down") {
		t.Errorf("logs:\n%s", out)
	}
}

func TestClockWatchStopsWithItsContext(t *testing.T) {
	w, err := NewClockWatch(prometheus.NewRegistry(), nil, slog.New(slog.DiscardHandler), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	w.skew = func(context.Context) (time.Duration, error) { calls++; return 0, nil }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := w.Run(ctx); err != nil || calls != 1 {
		t.Errorf("Run = %v after %d measures, want nil after the first", err, calls)
	}
}
