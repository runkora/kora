// Package metrics bridges a service's OpenTelemetry instruments to a
// pull-based Prometheus /metrics endpoint. See
// docs/adr/2026-10-06-prometheus-metrics-endpoints.md.
package metrics

import "time"

// Config is one service's Prometheus-scrape tunables. Each service's own
// cmd/{service}/config/config.go embeds an instance of this struct. The
// Prometheus reader and its server run only when OTEL_METRICS_EXPORTER names
// prometheus (observability.MetricExportersFromEnv).
type Config struct {
	// Port is the dedicated metrics server's TCP port, separate from the
	// service's main API port so scrape traffic never shares a listener (or a
	// NetworkPolicy rule) with authenticated application traffic.
	Port int `yaml:"port"`

	// ShutdownTimeoutSecs bounds graceful shutdown of the metrics server.
	ShutdownTimeoutSecs int `yaml:"shutdownTimeoutSecs"`
}

// ShutdownTimeout converts ShutdownTimeoutSecs to a time.Duration.
func (c Config) ShutdownTimeout() time.Duration {
	return time.Duration(c.ShutdownTimeoutSecs) * time.Second
}
