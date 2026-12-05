package apikeys_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/store"
)

func TestCreateChecksTheName(t *testing.T) {
	q := store.New(connectiontest.Database(t))
	k, key, err := apikeys.Create(t.Context(), q, "  agent ", time.Now())
	if err != nil || k.Name != "agent" || k.Permission != "sending_access" || !strings.HasPrefix(key, k.Prefix+"_") {
		t.Fatalf("%+v %q %v", k, key, err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("x", 65)} {
		if _, _, err := apikeys.Create(t.Context(), q, name, time.Now()); !errors.Is(err, apikeys.ErrName) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
