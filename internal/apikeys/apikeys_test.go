package apikeys_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/afluem/afluem/internal/apikeys"
	"github.com/afluem/afluem/internal/connection/connectiontest"
)

func TestCreateChecksTheName(t *testing.T) {
	q := connectiontest.Database(t)
	k, key, err := apikeys.Create(t.Context(), q, apikeys.New{Name: "  agent "}, time.Now())
	if err != nil || k.Name != "agent" || k.Permission != apikeys.SendingAccess || !strings.HasPrefix(key, k.Prefix+"_") {
		t.Fatalf("%+v %q %v", k, key, err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("x", 65)} {
		if _, _, err := apikeys.Create(t.Context(), q, apikeys.New{Name: name}, time.Now()); !errors.Is(err, apikeys.ErrName) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if k, _, err := apikeys.Create(t.Context(), q, apikeys.New{Name: "admin", Permission: apikeys.FullAccess}, time.Now()); err != nil || k.Permission != apikeys.FullAccess {
		t.Fatalf("%+v %v", k, err)
	}
	if _, _, err := apikeys.Create(t.Context(), q, apikeys.New{Name: "root", Permission: "root"}, time.Now()); !errors.Is(err, apikeys.ErrPermission) {
		t.Errorf("root: %v", err)
	}
}
