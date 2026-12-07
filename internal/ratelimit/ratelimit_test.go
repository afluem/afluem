package ratelimit_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/ratelimit"
)

func TestLimiterAllowsABurstThenARate(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := ratelimit.NewLimiter(3, 10*time.Second)
	l.Now = func() time.Time { return now }
	for i := range 3 {
		if ok, _ := l.Allow("192.0.2.1"); !ok {
			t.Fatalf("burst event %d refused", i+1)
		}
	}
	ok, wait := l.Allow("192.0.2.1")
	if ok || wait != 10*time.Second {
		t.Fatalf("past the burst: %v, wait %s", ok, wait)
	}
	if ok, _ := l.Allow("192.0.2.2"); !ok {
		t.Fatal("another key shares the bucket")
	}
	now = now.Add(4 * time.Second)
	if w := l.Wait("192.0.2.1"); w != 6*time.Second {
		t.Fatalf("wait %s after 4s, want 6s", w)
	}
	now = now.Add(6 * time.Second)
	if ok, _ := l.Allow("192.0.2.1"); !ok {
		t.Fatal("refused after the refill")
	}
}

func TestLimiterTakeSpendsAfterTheFact(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := ratelimit.NewLimiter(2, time.Minute)
	l.Now = func() time.Time { return now }
	l.Take("k")
	if w := l.Wait("k"); w != 0 {
		t.Fatalf("one token left, wait %s", w)
	}
	l.Take("k")
	l.Take("k")
	if w := l.Wait("k"); w != time.Minute {
		t.Fatalf("no token, wait %s, want 1m", w)
	}
}

func TestLimiterForgetsFullBuckets(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := ratelimit.NewLimiter(1, time.Second)
	l.Now = func() time.Time { return now }
	l.Allow("a")
	now = now.Add(2 * time.Minute)
	l.Allow("b")
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("a refilled key refused")
	}
}

func TestLimiterKeepsAtMostMaxKeys(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := ratelimit.NewLimiter(1, time.Hour)
	l.Now = func() time.Time { return now }
	for i := range ratelimit.MaxKeys + 1000 {
		l.Allow(strconv.Itoa(i))
		if n := l.Keys(); n > ratelimit.MaxKeys {
			t.Fatalf("limiter keeps %d keys after %d", n, i+1)
		}
	}
	if ok, _ := l.Allow(strconv.Itoa(ratelimit.MaxKeys + 999)); ok {
		t.Fatal("the newest key lost its state")
	}
}
