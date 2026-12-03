package connectiontest

import (
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/database"
)

func TestCheckClock(t *testing.T) {
	for _, tc := range []struct {
		skew time.Duration
		ok   bool
	}{{0, true}, {database.MaxClockSkew, true}, {-database.MaxClockSkew, true}, {database.MaxClockSkew + time.Millisecond, false}, {-10 * time.Minute, false}} {
		err := checkClock(tc.skew)
		if (err == nil) != tc.ok {
			t.Errorf("skew %s: %v", tc.skew, err)
		}
		if err != nil && !strings.Contains(err.Error(), "restart Docker Desktop") {
			t.Errorf("skew %s: %v, want the remedy", tc.skew, err)
		}
	}
}
