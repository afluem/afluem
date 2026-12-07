package dbstate

import (
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

// poolCollector reports the statistics of the process's PostgreSQL pool.
type poolCollector struct {
	pool atomic.Pointer[pgxpool.Pool]
}

var pool = &poolCollector{}

// WatchPool reports p as the process's database pool, until stop.
func WatchPool(p *pgxpool.Pool) (stop func()) {
	pool.pool.Store(p)
	return func() { pool.pool.CompareAndSwap(p, nil) }
}

var (
	poolConns = prometheus.NewDesc("afluem_database_connections",
		"Connections of the PostgreSQL pool now, by state (acquired, idle, constructing).", []string{"state"}, nil)
	poolMax = prometheus.NewDesc("afluem_database_max_connections",
		"Most connections the pool opens (AFLUEM_DATABASE_MAX_CONNS).", nil, nil)
	poolAcquires = prometheus.NewDesc("afluem_database_acquires_total",
		"Connections acquired from the pool.", nil, nil)
	poolWaited = prometheus.NewDesc("afluem_database_acquires_waited_total",
		"Acquires that waited because every connection was in use; a steady rise means the pool is too small.", nil, nil)
	poolCanceled = prometheus.NewDesc("afluem_database_acquires_canceled_total",
		"Acquires whose context ended before a connection was free.", nil, nil)
	poolWait = prometheus.NewDesc("afluem_database_acquire_wait_seconds_total",
		"Time spent waiting for a connection of the pool.", nil, nil)
)

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{poolConns, poolMax, poolAcquires, poolWaited, poolCanceled, poolWait} {
		ch <- d
	}
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	p := c.pool.Load()
	if p == nil {
		return
	}
	s := p.Stat()
	ch <- prometheus.MustNewConstMetric(poolConns, prometheus.GaugeValue, float64(s.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(poolConns, prometheus.GaugeValue, float64(s.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(poolConns, prometheus.GaugeValue, float64(s.ConstructingConns()), "constructing")
	ch <- prometheus.MustNewConstMetric(poolMax, prometheus.GaugeValue, float64(s.MaxConns()))
	ch <- prometheus.MustNewConstMetric(poolAcquires, prometheus.CounterValue, float64(s.AcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolWaited, prometheus.CounterValue, float64(s.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolCanceled, prometheus.CounterValue, float64(s.CanceledAcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolWait, prometheus.CounterValue, s.AcquireDuration().Seconds())
}
