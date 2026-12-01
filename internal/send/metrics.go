package send

import (
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics counts what the dispatcher did, by provider.
type Metrics struct {
	Accepted *prometheus.CounterVec
	Failed   *prometheus.CounterVec
	Retried  *prometheus.CounterVec
	Paused   *prometheus.CounterVec
}

// NewMetrics registers the send counters on reg, or returns the ones
// already registered there: afluem_send_accepted_total,
// afluem_send_failed_total, afluem_send_retried_total and
// afluem_send_paused_total, each labeled by provider.
func NewMetrics(reg prometheus.Registerer) (*Metrics, error) {
	var m Metrics
	var err error
	if m.Accepted, err = counter(reg, "send_accepted_total", "Outbox messages the provider accepted, by provider."); err != nil {
		return nil, err
	}
	if m.Failed, err = counter(reg, "send_failed_total", "Outbox messages that failed for good: refused by the provider or given up after retries, by provider."); err != nil {
		return nil, err
	}
	if m.Retried, err = counter(reg, "send_retried_total", "Send attempts deferred and scheduled again, by provider."); err != nil {
		return nil, err
	}
	if m.Paused, err = counter(reg, "send_paused_total", "Connections paused because their bounce or complaint rate went over its limit, by provider."); err != nil {
		return nil, err
	}
	return &m, nil
}

func counter(reg prometheus.Registerer, name, help string) (*prometheus.CounterVec, error) {
	c := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "afluem", Name: name, Help: help}, []string{"provider"})
	if err := reg.Register(c); err != nil {
		var are prometheus.AlreadyRegisteredError
		if errors.As(err, &are) {
			if existing, ok := are.ExistingCollector.(*prometheus.CounterVec); ok {
				return existing, nil
			}
		}
		return nil, fmt.Errorf("send: register %s: %w", name, err)
	}
	return c, nil
}
