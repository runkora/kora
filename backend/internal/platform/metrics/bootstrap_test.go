package metrics

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The Prometheus server exists only when OTEL_METRICS_EXPORTER names prometheus.
// An unknown name is ignored and setup succeeds.
func TestSetupPrometheusServerFollowsExporters(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")

	for _, tt := range []struct {
		exporters  string
		wantServer bool
	}{
		{exporters: ""},
		{exporters: "otlp"},
		{exporters: "none"},
		{exporters: "statsd"},
		{exporters: "prometheus", wantServer: true},
		{exporters: "prometheus,otlp", wantServer: true},
		{exporters: "PROMETHEUS", wantServer: true},
	} {
		t.Setenv("OTEL_METRICS_EXPORTER", tt.exporters)
		b, err := Setup(context.Background(), Config{Port: 9464}, resource.Empty(), "test", logging.NewDevelopmentLogger())
		if err != nil {
			t.Fatalf("Setup(%q) error = %v", tt.exporters, err)
		}
		if got := b.srv != nil; got != tt.wantServer {
			t.Errorf("Setup(%q) metrics server = %v, want %v", tt.exporters, got, tt.wantServer)
		}
		b.Shutdown(context.Background(), logging.NewDevelopmentLogger())
	}
}
