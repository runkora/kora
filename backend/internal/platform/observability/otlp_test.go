package observability

import (
	"context"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The per-signal endpoint or the generic one enables OTLP for a signal.
func TestOTLPConfigured(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "http://collector:4318/v1/metrics")
	if otlpConfigured(signalTraces) || !otlpConfigured(signalMetrics) {
		t.Errorf("per-signal endpoint: traces %v metrics %v, want false true", otlpConfigured(signalTraces), otlpConfigured(signalMetrics))
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector:4317")
	if !otlpConfigured(signalTraces) {
		t.Error("the generic endpoint must enable traces")
	}
}

// The per-signal protocol wins over the generic one. Values are case-insensitive.
// An unsupported value is ignored. The default is http/protobuf.
func TestOTLPUsesGRPC(t *testing.T) {
	logger := logging.NewDevelopmentLogger()
	for _, tt := range []struct {
		generic, signal string
		want            bool
	}{
		{"", "", false},
		{"grpc", "", true},
		{"GRPC", "", true},
		{"http/protobuf", "", false},
		{"grpc", "http/protobuf", false},
		{"http/protobuf", "grpc", true},
		{"grpc", "http/json", true},
		{"http/json", "", false},
	} {
		t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", tt.generic)
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", tt.signal)
		if got := otlpUsesGRPC(context.Background(), signalTraces, logger); got != tt.want {
			t.Errorf("generic %q, traces %q: grpc = %v, want %v", tt.generic, tt.signal, got, tt.want)
		}
	}
}

// Both protocols build an exporter from the environment.
func TestCreateOTLPExporterProtocols(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
	for _, grpc := range []bool{true, false} {
		exp, err := createOTLPExporter(context.Background(), grpc)
		if err != nil || exp == nil {
			t.Fatalf("createOTLPExporter(grpc=%v) = %v, %v", grpc, exp, err)
		}
		_ = exp.Shutdown(context.Background())
	}
}
