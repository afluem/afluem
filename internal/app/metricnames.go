package app

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/afluem/afluem/internal/ingest"
	"github.com/afluem/afluem/internal/metrics"
	"github.com/afluem/afluem/internal/metrics/dbstate"
)

// MetricNames returns, sorted, the name of every metric family a process
// may serve on /metrics, whatever its roles: those of packages metrics
// and dbstate and the ingestion counters. `afluem metrics names` prints
// them, and `just gen` writes them to docs/src/snippets/metrics.txt for
// the deployments that alarm on them.
func MetricNames() ([]string, error) {
	n := names{}
	for _, c := range slices.Concat(metrics.Collectors(), dbstate.Collectors()) {
		if err := n.Register(c); err != nil {
			return nil, err
		}
	}
	if _, err := ingest.NewMetrics(n); err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(n)), nil
}

// names is a prometheus.Registerer that keeps the name of each metric
// family a collector registered on it describes.
type names map[string]struct{}

var fqName = regexp.MustCompile(`^Desc\{fqName: "([^"]+)"`)

func (n names) Register(c prometheus.Collector) error {
	ch := make(chan *prometheus.Desc)
	go func() {
		c.Describe(ch)
		close(ch)
	}()
	var err error
	for d := range ch {
		m := fqName.FindStringSubmatch(d.String())
		if m == nil {
			err = fmt.Errorf("metrics: no name in %s", d)
			continue
		}
		n[m[1]] = struct{}{}
	}
	return err
}

func (n names) MustRegister(cs ...prometheus.Collector) {
	for _, c := range cs {
		if err := n.Register(c); err != nil {
			panic(err)
		}
	}
}

func (n names) Unregister(prometheus.Collector) bool { return false }
