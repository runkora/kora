package observability

import (
	"context"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

// TestSetupMetrics_NoReaders verifies that with no extra readers and no OTLP endpoint
// configured, the returned meter is a legitimate no-op (records nothing, but
// no call site needs a nil check).
func TestSetupMetrics_NoReaders(t *testing.T) {
	restore := setPlatformObs("", nil)
	defer restore()

	meter, shutdown, err := SetupMetrics(context.Background(), resource.Empty(), "test-service", MetricExporters{OTLP: true})
	if err != nil {
		t.Fatalf("SetupMetrics() error = %v", err)
	}
	if meter == nil {
		t.Fatal("SetupMetrics() returned nil meter")
	}
	defer shutdown(context.Background())

	if _, err := meter.Int64Counter("kora.test.noop"); err != nil {
		t.Errorf("building an instrument on a no-reader meter should not error: %v", err)
	}
}

// TestSetupMetrics_ExtraReader verifies an extra reader (the Prometheus
// bridge's role in production) is attached and receives recorded instruments,
// independent of whether an OTLP endpoint is configured — this is what lets a
// service without any OTel collector still get working Prometheus scraping.
func TestSetupMetrics_ExtraReader(t *testing.T) {
	restore := setPlatformObs("", nil)
	defer restore()

	reader := sdkmetric.NewManualReader()

	meter, shutdown, err := SetupMetrics(context.Background(), resource.Empty(), "test-service", MetricExporters{OTLP: true}, reader)
	if err != nil {
		t.Fatalf("SetupMetrics() error = %v", err)
	}
	defer shutdown(context.Background())

	counter, err := meter.Int64Counter("kora.test.widgets")
	if err != nil {
		t.Fatalf("create counter: %v", err)
	}
	counter.Add(context.Background(), 1)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if len(rm.ScopeMetrics) == 0 {
		t.Fatal("extra reader recorded no metrics")
	}
}

// TestSetupMetrics_NilReaderSkipped verifies a nil reader in the variadic
// slice (what (*metrics.Exporter)(nil).Reader() returns when Prometheus
// the Prometheus exporter is not selected) doesn't panic or error.
func TestSetupMetrics_NilReaderSkipped(t *testing.T) {
	restore := setPlatformObs("", nil)
	defer restore()

	meter, shutdown, err := SetupMetrics(context.Background(), resource.Empty(), "test-service", MetricExporters{OTLP: true}, nil)
	if err != nil {
		t.Fatalf("SetupMetrics() error = %v", err)
	}
	defer shutdown(context.Background())

	if meter == nil {
		t.Fatal("SetupMetrics() returned nil meter")
	}
}

// Metrics and traces export on one resource, so the metrics carry the
// service.instance.id that Setup built from OTEL_RESOURCE_ATTRIBUTES.
func TestSetupMetrics_SharesTraceResource(t *testing.T) {
	restore := setPlatformObs("", nil)
	defer restore()
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=pod-uid-1")

	ctx := context.Background()
	shutdownTraces, res, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdownTraces(ctx)

	reader := sdkmetric.NewManualReader()
	meter, shutdown, err := SetupMetrics(ctx, res, "test-service", MetricExporters{OTLP: true}, reader)
	if err != nil {
		t.Fatalf("SetupMetrics() error = %v", err)
	}
	defer shutdown(ctx)

	counter, err := meter.Int64Counter("kora.test.widgets")
	if err != nil {
		t.Fatalf("create counter: %v", err)
	}
	counter.Add(ctx, 1)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if got, _ := rm.Resource.Set().Value(semconv.ServiceInstanceIDKey); got.AsString() != "pod-uid-1" {
		t.Errorf("metrics service.instance.id = %q, want pod-uid-1", got.AsString())
	}
}

// With an endpoint set, the OTLP reader exists only when the exporters name otlp.
func TestOTLPMetricReaderFollowsExporters(t *testing.T) {
	restore := setPlatformObs("http://localhost:4317", nil)
	defer restore()

	for _, tt := range []struct {
		exporters MetricExporters
		want      bool
	}{
		{exporters: MetricExporters{Prometheus: true}},
		{exporters: MetricExporters{}},
		{exporters: MetricExporters{OTLP: true}, want: true},
		{exporters: MetricExporters{OTLP: true, Prometheus: true}, want: true},
	} {
		r, err := otlpMetricReader(context.Background(), tt.exporters)
		if err != nil {
			t.Fatalf("otlpMetricReader(%+v) error = %v", tt.exporters, err)
		}
		if got := r != nil; got != tt.want {
			t.Errorf("otlpMetricReader(%+v) reader = %v, want %v", tt.exporters, got, tt.want)
		}
		if r != nil {
			_ = r.Shutdown(context.Background())
		}
	}
}
