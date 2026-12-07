package connectiontest

import (
	"strings"
	"testing"
	"time"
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

func TestCheckClock(t *testing.T) {
	for _, tc := range []struct {
		skew time.Duration
		ok   bool
	}{{0, true}, {MaxClockSkew, true}, {-MaxClockSkew, true}, {MaxClockSkew + time.Millisecond, false}, {-10 * time.Minute, false}} {
		err := checkClock(tc.skew)
		if (err == nil) != tc.ok {
			t.Errorf("skew %s: %v", tc.skew, err)
		}
		if err != nil && !strings.Contains(err.Error(), "restart Docker Desktop") {
			t.Errorf("skew %s: %v, want the remedy", tc.skew, err)
		}
	}
}
