package apikeys_test

import (
	"errors"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/connection/connectiontest"
	"github.com/afluem/afluem/internal/store"
)

func TestCreateStoresThePermission(t *testing.T) {
	q := store.New(connectiontest.Database(t))
	for _, p := range []apikeys.Permission{apikeys.SendingAccess, apikeys.FullAccess} {
		k, _, err := apikeys.Create(t.Context(), q, "agent", p, time.Now())
		if err != nil || k.Permission != string(p) {
			t.Fatalf("%s: %q %v", p, k.Permission, err)
		}
	}
	for _, p := range []apikeys.Permission{"", "admin", "FULL_ACCESS"} {
		if _, _, err := apikeys.Create(t.Context(), q, "agent", p, time.Now()); !errors.Is(err, apikeys.ErrPermission) {
			t.Errorf("%q: %v", p, err)
		}
	}
}
