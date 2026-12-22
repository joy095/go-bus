package metrics

import "github.com/prometheus/client_golang/prometheus"

type Registry struct {
	HTTPRequests        *prometheus.CounterVec
	HTTPRequestDuration *prometheus.HistogramVec
	WSConnections       prometheus.Gauge
	WSDisconnects       *prometheus.CounterVec
	RateLimitHits       *prometheus.CounterVec
	LocationReports     *prometheus.CounterVec
	DevicesByTier       *prometheus.GaugeVec
}

func New(reg prometheus.Registerer) *Registry {
	m := &Registry{
		HTTPRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Total HTTP requests processed.",
		}, []string{"method", "route", "status"}),
		HTTPRequestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency distribution.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		WSConnections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "ws_connections_active",
			Help: "Current number of active WebSocket connections.",
		}),
		WSDisconnects: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "ws_disconnects_total",
			Help: "Total WebSocket disconnections by reason.",
		}, []string{"reason"}),
		RateLimitHits: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "rate_limit_hits_total",
			Help: "Total requests rejected by rate limiters.",
		}, []string{"limiter", "scope"}),
		LocationReports: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "location_reports_total",
			Help: "Total location reports by outcome and reason.",
		}, []string{"outcome", "reason"}),
		DevicesByTier: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "devices_by_tier",
			Help: "Number of active devices per trust tier.",
		}, []string{"tier"}),
	}
	reg.MustRegister(
		m.HTTPRequests,
		m.HTTPRequestDuration,
		m.WSConnections,
		m.WSDisconnects,
		m.RateLimitHits,
		m.LocationReports,
		m.DevicesByTier,
	)
	return m
}