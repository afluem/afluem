// Package ratelimit keeps in-process limits per key, such as a client
// address: token buckets for request rates. State lives in the process, so each edge replica limits on
// its own; the limits are set so that N replicas behind a load balancer
// stay safe. Idle keys are forgotten, so memory follows the active
// clients.
package ratelimit

import (
	"sync"
	"time"
)

// sweepEvery is how often a limiter forgets the keys that no longer limit.
const sweepEvery = time.Minute

// MaxKeys is the most keys a Limiter keeps.
const MaxKeys = 100_000

// room makes space for a new key in keys, which holds at most MaxKeys:
// once full, it forgets an eighth of the keys, picked by map order, so a
// flood of new keys costs memory in proportion to MaxKeys and a
// forgotten key only starts over.
func room[V any](keys map[string]V) {
	if len(keys) < MaxKeys {
		return
	}
	drop := MaxKeys / 8
	for k := range keys {
		if drop == 0 {
			break
		}
		delete(keys, k)
		drop--
	}
}

// Limiter is a token bucket per key: Burst events at once, then one per
// Every.
type Limiter struct {
	Burst int
	Every time.Duration
	// Now is the clock; nil is time.Now.
	Now func() time.Time

	mu      sync.Mutex
	keys    map[string]*bucket
	sweptAt time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

// NewLimiter returns a limiter of burst events at once and one per every.
func NewLimiter(burst int, every time.Duration) *Limiter {
	return &Limiter{Burst: burst, Every: every}
}

func (l *Limiter) now() time.Time {
	if l.Now == nil {
		return time.Now()
	}
	return l.Now()
}

// get returns key's bucket refilled to now; mu is held.
func (l *Limiter) get(key string, now time.Time) *bucket {
	if l.keys == nil {
		l.keys = map[string]*bucket{}
	}
	if now.Sub(l.sweptAt) >= sweepEvery {
		for k, b := range l.keys {
			if l.refill(b, now); b.tokens >= float64(l.Burst) {
				delete(l.keys, k)
			}
		}
		l.sweptAt = now
	}
	b, ok := l.keys[key]
	if !ok {
		room(l.keys)
		b = &bucket{tokens: float64(l.Burst), at: now}
		l.keys[key] = b
	}
	l.refill(b, now)
	return b
}

func (l *Limiter) refill(b *bucket, now time.Time) {
	if elapsed := now.Sub(b.at); elapsed > 0 && l.Every > 0 {
		b.tokens = min(float64(l.Burst), b.tokens+float64(elapsed)/float64(l.Every))
	}
	b.at = now
}

func (l *Limiter) wait(b *bucket) time.Duration {
	return time.Duration((1 - b.tokens) * float64(l.Every))
}

// Allow takes a token of key. Without one it takes nothing and returns
// false with the wait until the next token.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key, l.now())
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, l.wait(b)
}

// Wait is how long until key has a token, zero when it has one now; it
// takes nothing.
func (l *Limiter) Wait(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key, l.now())
	if b.tokens >= 1 {
		return 0
	}
	return l.wait(b)
}

// Keys is how many keys the limiter keeps.
func (l *Limiter) Keys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}

// Take spends a token of key after the fact, such as for a failed
// attempt; a key without tokens stays at none.
func (l *Limiter) Take(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.get(key, l.now())
	b.tokens = max(b.tokens-1, 0)
}
