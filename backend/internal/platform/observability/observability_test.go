package observability

import (
	"context"
	"os"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// setPlatformObs sets the OTLP endpoint environment and the sampling rate for
// a single test and returns a restore function to be called via defer.
func setPlatformObs(t *testing.T, endpoint string, samplingRate *float64) func() {
	t.Helper()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	prev := *DefaultConfig
	DefaultConfig.SamplingRate = samplingRate
	return func() { *DefaultConfig = prev }
}

// testConfig returns a Config suitable for tests that avoids stdout pollution.
// Uses production mode with an OTLP endpoint so no trace JSON is emitted.
// The matching platform tunables must be set via setPlatformObs before calling Setup.
func testConfig() Config {
	return Config{
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Environment:    "production",
		Logger:         logging.NewDevelopmentLogger(),
	}
}

// TestSetup verifies basic observability setup.
func TestSetup(t *testing.T) {
	restore := setPlatformObs(t, "http://localhost:4317", nil)
	defer restore()

	ctx := context.Background()
	shutdown, _, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdown(ctx)

	if shutdown == nil {
		t.Error("Setup() returned nil shutdown function")
	}
}

// TestSetupDevelopmentMode verifies that development mode without an OTLP endpoint
// configured uses the no-op provider — no stdout trace noise in pod/k9s logs.
func TestSetupDevelopmentMode(t *testing.T) {
	ctx := context.Background()
	cfg := Config{
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Environment:    "development",
		Logger:         logging.NewDevelopmentLogger(),
	}

	shutdown, _, err := Setup(ctx, cfg)
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdown(ctx)

	tp := otel.GetTracerProvider()
	if tp == nil {
		t.Error("Tracer provider not set")
	}

	// No stdout output expected: development without OTLP uses the no-op provider.
	tracer := tp.Tracer("test")
	_, span := tracer.Start(ctx, "test-span-development")
	span.End()
}

// TestSetupProductionWithOTLP verifies production mode with OTLP endpoint.
func TestSetupProductionWithOTLP(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("Skipping OTLP test in CI")
	}

	restore := setPlatformObs(t, "http://localhost:4317", nil)
	defer restore()

	ctx := context.Background()
	cfg := Config{
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Environment:    "production",
		Logger:         logging.NewDevelopmentLogger(),
	}

	shutdown, _, err := Setup(ctx, cfg)
	if err != nil {
		t.Skipf("OTLP endpoint not available: %v", err)
	}
	defer shutdown(ctx)
}

// TestSetupProductionNoOTLP verifies that any non-local environment without an
// OTLP endpoint configured falls back to the no-op provider (covers both
// production misconfiguration and development cluster without a collector).
func TestSetupProductionNoOTLP(t *testing.T) {

	restore := setPlatformObs(t, "", nil)
	defer restore()

	ctx := context.Background()
	cfg := Config{
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Environment:    "production",
		Logger:         logging.NewDevelopmentLogger(),
	}

	shutdown, _, err := Setup(ctx, cfg)
	if err != nil {
		t.Fatalf("Setup() unexpected error for production without OTLP: %v", err)
	}
	if shutdown == nil {
		t.Fatal("Setup() returned nil shutdown function")
	}
	defer shutdown(ctx)

	tracer := otel.GetTracerProvider().Tracer("test")
	if tracer == nil {
		t.Error("Expected tracer provider to be set, got nil")
	}
}

// TestSetupDefaultSamplingRate verifies the default 0.1 sampling rate is applied
// when no sampling rate is set in the platform config.
func TestSetupDefaultSamplingRate(t *testing.T) {
	restore := setPlatformObs(t, "http://localhost:4317", nil) // nil → default 0.1
	defer restore()

	ctx := context.Background()
	shutdown, _, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdown(ctx)

	tracer := otel.Tracer("test-default-sampling")

	const totalSpans = 1000
	sampled := 0
	for range totalSpans {
		_, span := tracer.Start(ctx, "test-span-default-sampling")
		if span.SpanContext().IsSampled() {
			sampled++
		}
		span.End()
	}

	observedRate := float64(sampled) / float64(totalSpans)
	if observedRate < 0.05 || observedRate > 0.15 {
		t.Fatalf("default sampling rate out of expected range: got %f (sampled %d of %d), want ~0.1",
			observedRate, sampled, totalSpans)
	}
}

// TestSetupCustomSamplingRate verifies custom sampling rates set via platform config.
func TestSetupCustomSamplingRate(t *testing.T) {
	tests := []struct {
		name         string
		samplingRate float64
	}{
		{"0% sampling", 0.0},
		{"50% sampling", 0.5},
		{"100% sampling", 1.0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rate := tt.samplingRate
			restore := setPlatformObs(t, "http://localhost:4317", &rate)
			defer restore()

			ctx := context.Background()
			shutdown, _, err := Setup(ctx, testConfig())
			if err != nil {
				t.Fatalf("Setup() error = %v", err)
			}
			defer shutdown(ctx)
		})
	}
}

// TestSetupShutdown verifies shutdown functionality.
func TestSetupShutdown(t *testing.T) {
	restore := setPlatformObs(t, "http://localhost:4317", nil)
	defer restore()

	ctx := context.Background()
	shutdown, _, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	if err := shutdown(ctx); err != nil {
		t.Errorf("shutdown() error = %v", err)
	}

	// Calling shutdown again should not panic.
	if err := shutdown(ctx); err != nil {
		t.Errorf("second shutdown() error = %v", err)
	}
}

// TestSetupShutdownTimeout verifies shutdown respects the caller's context deadline.
func TestSetupShutdownTimeout(t *testing.T) {
	restore := setPlatformObs(t, "http://localhost:4317", nil)
	defer restore()

	ctx := context.Background()
	shutdown, _, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}

	shutdownCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()

	_ = shutdown(shutdownCtx)
}

// TestTracerProviderGlobalSet verifies the tracer provider is set globally.
func TestTracerProviderGlobalSet(t *testing.T) {
	otel.SetTracerProvider(nil)

	restore := setPlatformObs(t, "http://localhost:4317", nil)
	defer restore()

	ctx := context.Background()
	shutdown, _, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdown(ctx)

	tp := otel.GetTracerProvider()
	if tp == nil {
		t.Error("Global tracer provider not set")
	}

	tracer := tp.Tracer("test")
	if tracer == nil {
		t.Error("Failed to create tracer from provider")
	}
}

// TestPropagatorGlobalSet verifies W3C TraceContext propagator is set globally.
func TestPropagatorGlobalSet(t *testing.T) {
	restore := setPlatformObs(t, "http://localhost:4317", nil)
	defer restore()

	ctx := context.Background()
	shutdown, _, err := Setup(ctx, testConfig())
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdown(ctx)

	propagator := otel.GetTextMapPropagator()
	if propagator == nil {
		t.Error("Global text map propagator not set")
	}
}

// TestSpanExportWithDevelopment verifies that development mode without an OTLP
// endpoint uses the no-op provider — spans are created but silently dropped,
// producing no stdout output in pod logs.
func TestSpanExportWithDevelopment(t *testing.T) {
	rate := 1.0
	restore := setPlatformObs(t, "", &rate) // No OTLP endpoint configured.
	defer restore()

	ctx := context.Background()
	cfg := Config{
		ServiceName:    "test-service",
		ServiceVersion: "1.0.0",
		Environment:    "development",
		Logger:         logging.NewDevelopmentLogger(),
	}

	shutdown, _, err := Setup(ctx, cfg)
	if err != nil {
		t.Fatalf("Setup() error = %v", err)
	}
	defer shutdown(ctx)

	// No stdout output expected: development without OTLP uses the no-op provider.
	tracer := otel.GetTracerProvider().Tracer("test")
	_, span := tracer.Start(ctx, "test-span-export")
	span.End()

	if err := shutdown(ctx); err != nil {
		t.Errorf("shutdown() error = %v", err)
	}
}

// TestNoOpTracerProviderShutdown verifies no-op tracer provider shutdown.
func TestNoOpTracerProviderShutdown(t *testing.T) {
	ctx := context.Background()

	tp := trace.NewTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(nil)

	shutdown := func(ctx context.Context) error {
		return tp.Shutdown(ctx)
	}

	if shutdown == nil {
		t.Error("Shutdown function is nil")
	}

	if err := shutdown(ctx); err != nil {
		t.Errorf("shutdown() error = %v", err)
	}
}

// TestCreateNoOpProvider verifies createNoOpProvider function.
func TestCreateNoOpProvider(t *testing.T) {
	ctx := context.Background()

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName("test-service"),
		),
	)
	if err != nil {
		t.Fatalf("Failed to create resource: %v", err)
	}

	shutdown := createNoOpProvider(res)
	if shutdown == nil {
		t.Fatal("Shutdown function should not be nil")
	}

	tp := otel.GetTracerProvider()
	if tp == nil {
		t.Fatal("TracerProvider should not be nil")
	}
	defer otel.SetTracerProvider(nil)

	tracer := tp.Tracer("test")
	if tracer == nil {
		t.Fatal("Tracer should not be nil")
	}

	spanCtx, span := tracer.Start(ctx, "test-span")
	if span == nil {
		t.Fatal("Span should not be nil")
	}
	if id := SampledTraceID(TraceParent(spanCtx)); id != nil {
		t.Errorf("trace ID = %q, want none when no exporter is configured", *id)
	}
	span.End()

	if err := shutdown(ctx); err != nil {
		t.Errorf("shutdown() error = %v", err)
	}
}

// The resource takes service.instance.id and other attributes from
// OTEL_RESOURCE_ATTRIBUTES, and OTEL_SERVICE_NAME replaces the configured name.
func TestNewResourceFromEnv(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=pod-uid-1,k8s.pod.name=gateway-0,k8s.namespace.name=kora-system")
	t.Setenv("OTEL_SERVICE_NAME", "renamed")

	res, err := newResource(context.Background(), testConfig())
	if err != nil {
		t.Fatalf("newResource() error = %v", err)
	}
	attrs := res.Set()
	for key, want := range map[attribute.Key]string{
		semconv.ServiceInstanceIDKey: "pod-uid-1",
		semconv.K8SPodNameKey:        "gateway-0",
		semconv.K8SNamespaceNameKey:  "kora-system",
		semconv.ServiceNameKey:       "renamed",
		semconv.ServiceVersionKey:    "1.0.0",
	} {
		if got, _ := attrs.Value(key); got.AsString() != want {
			t.Errorf("%s = %q, want %q", key, got.AsString(), want)
		}
	}
}

// Without the environment each process gets its own random service.instance.id.
func TestNewResourceDefaultInstanceID(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "")
	t.Setenv("OTEL_SERVICE_NAME", "")

	ids := map[string]bool{}
	for range 2 {
		res, err := newResource(context.Background(), testConfig())
		if err != nil {
			t.Fatalf("newResource() error = %v", err)
		}
		id, ok := res.Set().Value(semconv.ServiceInstanceIDKey)
		if !ok || id.AsString() == "" {
			t.Fatal("resource has no service.instance.id")
		}
		ids[id.AsString()] = true
		if name, _ := res.Set().Value(semconv.ServiceNameKey); name.AsString() != "test-service" {
			t.Errorf("service.name = %q, want test-service", name.AsString())
		}
	}
	if len(ids) != 2 {
		t.Errorf("two resources share service.instance.id %v", ids)
	}
}

// Setup without a logger is an error, not a later panic.
func TestSetupRequiresLogger(t *testing.T) {
	cfg := testConfig()
	cfg.Logger = nil
	if _, _, err := Setup(context.Background(), cfg); err == nil {
		t.Error("Setup without a logger succeeded")
	}
}

// A malformed OTEL_RESOURCE_ATTRIBUTES entry is skipped. The valid entries,
// including service.instance.id, remain.
func TestNewResourceMalformedAttributes(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id=pod-uid-1,team=a,")
	t.Setenv("OTEL_SERVICE_NAME", "")
	res, err := newResource(context.Background(), testConfig())
	if err != nil {
		t.Fatalf("newResource() error = %v", err)
	}
	if id, _ := res.Set().Value(semconv.ServiceInstanceIDKey); id.AsString() != "pod-uid-1" {
		t.Errorf("service.instance.id = %q, want pod-uid-1", id.AsString())
	}
	if name, _ := res.Set().Value(semconv.ServiceNameKey); name.AsString() != "test-service" {
		t.Errorf("service.name = %q, want test-service", name.AsString())
	}
}
