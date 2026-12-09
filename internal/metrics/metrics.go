// Package metrics defines the Prometheus metrics Catena Audit exposes.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Metrics bundles the service's collectors on their own registry.
type Metrics struct {
	Registry          *prometheus.Registry
	EventsIngested    *prometheus.CounterVec
	EventsRejected    *prometheus.CounterVec
	IngestDuration    prometheus.Histogram
	RateLimited       prometheus.Counter
	ChainVerifyFailed prometheus.Counter
	Checkpoints       *prometheus.CounterVec
	CheckpointPublish *prometheus.CounterVec
	Alerts            *prometheus.CounterVec
}

// New registers all collectors, plus Go runtime and process collectors.
func New() *Metrics {
	m := &Metrics{
		Registry: prometheus.NewRegistry(),
		EventsIngested: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "catena_events_ingested_total",
			Help: "Events appended to a chain, by environment id.",
		}, []string{"environment"}),
		EventsRejected: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "catena_events_rejected_total",
			Help: "Events or requests rejected, by reason.",
		}, []string{"reason"}),
		IngestDuration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Name:    "catena_ingest_duration_seconds",
			Help:    "Duration of POST /v1/events requests that reached the handler.",
			Buckets: []float64{.002, .005, .01, .025, .05, .1, .25, .5, 1, 2.5},
		}),
		RateLimited: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "catena_rate_limited_total",
			Help: "Ingest requests rejected with 429.",
		}),
		ChainVerifyFailed: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "catena_chain_verify_failures_total",
			Help: "Chain verifications that found a broken chain.",
		}),
		Checkpoints: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "catena_checkpoints_total",
			Help: "Checkpoint attempts, by result: created, unchanged, chain_broken, error.",
		}, []string{"result"}),
		CheckpointPublish: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "catena_checkpoint_publish_total",
			Help: "Checkpoint copies sent off the VM, by result: published, conflict, error.",
		}, []string{"result"}),
		Alerts: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "catena_alerts_total",
			Help: "Security alerts, by result: sent, failed, suppressed (repeat within 6 h).",
		}, []string{"result"}),
	}
	m.Registry.MustRegister(
		m.EventsIngested, m.EventsRejected, m.IngestDuration, m.RateLimited, m.ChainVerifyFailed, m.Checkpoints, m.CheckpointPublish, m.Alerts,
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return m
}
