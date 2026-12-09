package metrics

import (
	"net/http"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const namespace = "tinysurge"

// Metrics encapsulates an isolated Prometheus registry and all bot instruments.
type Metrics struct {
	Registry *prometheus.Registry

	BuildInfo            *prometheus.GaugeVec
	RunsTotal            *prometheus.CounterVec
	RunDurationSeconds   prometheus.Histogram
	LastRunTimestamp     prometheus.Gauge
	LastSuccessTimestamp prometheus.Gauge

	MinifluxEntriesFetched prometheus.Counter
	MinifluxRequestsTotal  *prometheus.CounterVec

	OpenGraphRequestsTotal   *prometheus.CounterVec
	OpenGraphDurationSeconds prometheus.Histogram

	DiscordMessagesTotal   *prometheus.CounterVec
	DiscordDurationSeconds prometheus.Histogram
}

// New constructs a new Metrics collection backed by a dedicated Prometheus registry.
func New(version string) *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	m := &Metrics{
		Registry: reg,
		BuildInfo: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "build_info",
			Help:      "Build and runtime metadata for tinysurge-discord.",
		}, []string{"version", "go_version"}),
		RunsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "runs_total",
			Help:      "Total number of scheduled or manual poll cycles by outcome status.",
		}, []string{"status"}),
		RunDurationSeconds: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "run_duration_seconds",
			Help:      "Duration of complete poll cycles in seconds.",
			Buckets:   prometheus.DefBuckets,
		}),
		LastRunTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "last_run_timestamp_seconds",
			Help:      "Unix timestamp of the most recent poll cycle attempt.",
		}),
		LastSuccessTimestamp: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "last_success_timestamp_seconds",
			Help:      "Unix timestamp of the most recent poll cycle that completed without errors.",
		}),
		MinifluxEntriesFetched: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "miniflux_entries_fetched_total",
			Help:      "Total unread entries retrieved from Miniflux.",
		}),
		MinifluxRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "miniflux_requests_total",
			Help:      "Total Miniflux API requests by operation and status.",
		}, []string{"operation", "status"}),
		OpenGraphRequestsTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "opengraph_requests_total",
			Help:      "Total Open Graph page fetches by status and colour hint source.",
		}, []string{"status", "color_source"}),
		OpenGraphDurationSeconds: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "opengraph_duration_seconds",
			Help:      "Duration of Open Graph page fetch and parse operations in seconds.",
			Buckets:   prometheus.DefBuckets,
		}),
		DiscordMessagesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "discord_messages_total",
			Help:      "Total Discord message post attempts by status.",
		}, []string{"status"}),
		DiscordDurationSeconds: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "discord_request_duration_seconds",
			Help:      "Duration of Discord message API requests in seconds.",
			Buckets:   prometheus.DefBuckets,
		}),
	}

	reg.MustRegister(
		m.BuildInfo,
		m.RunsTotal,
		m.RunDurationSeconds,
		m.LastRunTimestamp,
		m.LastSuccessTimestamp,
		m.MinifluxEntriesFetched,
		m.MinifluxRequestsTotal,
		m.OpenGraphRequestsTotal,
		m.OpenGraphDurationSeconds,
		m.DiscordMessagesTotal,
		m.DiscordDurationSeconds,
	)

	if version == "" {
		version = "dev"
	}
	m.BuildInfo.WithLabelValues(version, runtime.Version()).Set(1)

	return m
}

// Handler returns an HTTP mux serving /metrics, /healthz, and /readyz.
func (m *Metrics) Handler(ready *atomic.Bool) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{
		EnableOpenMetrics: true,
	}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if ready != nil && !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("not ready\n"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ready\n"))
	})
	return mux
}

// NewServer constructs a hardened HTTP server for Prometheus scraping and health probes.
func (m *Metrics) NewServer(addr string, ready *atomic.Bool) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           m.Handler(ready),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}
