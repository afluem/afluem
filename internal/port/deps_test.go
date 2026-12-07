package port_test

import (
	"go/build"
	"strings"
	"testing"
)

const module = "github.com/afluem/afluem/"

// TestTheNodeSideReachesNoDatabase keeps the delivery engine and the
// inbound listener behind the port: neither may link the store, the
// queue or a PostgreSQL driver, even through a shared package.
func TestTheNodeSideReachesNoDatabase(t *testing.T) {
	for _, pkg := range []string{module + "internal/mta", module + "internal/inbound"} {
		seen := map[string]bool{}
		var walk func(path string)
		walk = func(path string) {
			if seen[path] {
				return
			}
			seen[path] = true
			if !strings.HasPrefix(path, module) {
				return
			}
			p, err := build.Import(path, "", 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range p.Imports {
				walk(imp)
			}
		}
		walk(pkg)
		for _, banned := range []string{module + "internal/store", module + "internal/queue", "github.com/jackc/pgx/v5/pgxpool", "github.com/jackc/pgx/v5"} {
			if seen[banned] {
				t.Errorf("%s links %s", pkg, banned)
			}
		}
	}
}
