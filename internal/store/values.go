package store

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Time is t as a timestamptz parameter.
func Time(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// Deref is *p, or the zero value when p is nil, such as a NULL column.
func Deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// Text is s as a nullable text parameter: nil when s is "".
func Text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
