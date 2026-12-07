package apikeys_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestCreateChecksTheName(t *testing.T) {
	q := connectiontest.Database(t)
	k, key, err := apikeys.Create(t.Context(), q, "  agent ", pgtype.UUID{}, nil, time.Now())
	if err != nil || k.Name != "agent" || !strings.HasPrefix(key, k.Prefix+"_") {
		t.Fatalf("%+v %q %v", k, key, err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("x", 65)} {
		if _, _, err := apikeys.Create(t.Context(), q, name, pgtype.UUID{}, nil, time.Now()); !errors.Is(err, apikeys.ErrName) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
