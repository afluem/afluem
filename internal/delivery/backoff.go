package delivery

import "time"

// Backoff returns the wait before the next try of a message tried
// attempts times: base doubled per earlier attempt, capped at max, of
// which a random half is taken off (equal jitter); jitter is uniform in
// [0, 1).
func Backoff(attempts int, base, max time.Duration, jitter float64) time.Duration {
	wait := max
	if attempts < 1 {
		attempts = 1
	}
	if attempts <= 32 {
		if w := base << (attempts - 1); w > 0 && w < wait {
			wait = w
		}
	}
	half := wait / 2
	return half + time.Duration(jitter*float64(wait-half))
}
