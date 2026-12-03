package connectiontest

import (
	"strings"
	"testing"
	"time"
)

func TestCheckClock(t *testing.T) {
	host := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		skew time.Duration
		ok   bool
	}{{0, true}, {MaxClockSkew, true}, {-MaxClockSkew, true}, {MaxClockSkew + time.Millisecond, false}, {-10 * time.Minute, false}} {
		err := checkClock(host.Add(50*time.Millisecond+tc.skew), host, host.Add(100*time.Millisecond))
		if (err == nil) != tc.ok {
			t.Errorf("skew %s: %v", tc.skew, err)
		}
		if err != nil && !strings.Contains(err.Error(), "restart Docker Desktop") {
			t.Errorf("skew %s: %v, want the remedy", tc.skew, err)
		}
	}
}
