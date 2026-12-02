package ips

import "time"

// Warmup is the most messages a new address may send on each UTC day of
// its warm-up, the first day being the day it starts. After the last day
// the address sends without a limit.
type Warmup []int

// Day is the day of the warm-up started at that now falls on, from 1.
func (w Warmup) Day(started, now time.Time) int {
	return int(dayOf(now).Sub(dayOf(started))/(24*time.Hour)) + 1
}

// Limit is the most the address may send on day, and false once the
// warm-up is over.
func (w Warmup) Limit(day int) (int, bool) {
	if day < 1 || day > len(w) {
		return 0, false
	}
	return w[day-1], true
}

// EndsBefore is the start time before which a warm-up is over at now.
func (w Warmup) EndsBefore(now time.Time) time.Time {
	return dayOf(now).AddDate(0, 0, -len(w)+1)
}

// DayStart is the start of the UTC day of t.
func DayStart(t time.Time) time.Time { return dayOf(t) }

func dayOf(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
