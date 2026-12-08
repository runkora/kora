package observability

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"google.golang.org/grpc/credentials"
)

// Config holds the per-service observability configuration.
// Platform-wide tunables (OTLP endpoint, sampling rate, insecure flag) are
// read directly from [DefaultConfig] and do not need to be supplied here.
type Config struct {
	ServiceName     string
	ServiceVersion  string
	Environment     string        // "local", "development", or "production"
	ShutdownTimeout time.Duration // Timeout for graceful shutdown (default: 5s if zero)
}

// Setup initializes OpenTelemetry tracing based on configuration.
// Returns a shutdown function that must be called before application exit,
// and the process resource for [SetupMetrics], so traces and metrics carry one identity.
//
// Platform-wide tunables (OTLP endpoint, sampling rate, insecure flag) are
// read from [DefaultConfig] automatically — callers only supply
// service-identity fields and the shutdown timeout.
//
// TODO: Add OTLP retry logic with exponential backoff for network failures
func Setup(ctx context.Context, cfg Config) (shutdown func(context.Context) error, res *resource.Resource, err error) {
	// Resolve sampling rate: platform default is authoritative.
	samplingRate := 0.1 // fallback if platform config has no value
	if DefaultConfig.SamplingRate != nil {
		samplingRate = *DefaultConfig.SamplingRate
	}

	// Set default shutdown timeout if not specified.
	shutdownTimeout := 5 * time.Second
	if cfg.ShutdownTimeout > 0 {
		shutdownTimeout = cfg.ShutdownTimeout
	}

	res, err = newResource(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}

	// Create appropriate trace exporter based on environment and platform config.
	//
	// Priority order:
	//  1. Explicit OTLP endpoint — always used when configured, regardless of
	//     environment. This lets any environment (including development) ship to
	//     a real collector (e.g. Jaeger in a k3d cluster) without changing code.
	//  2. local — stdout exporter, useful for terminal-based development on a laptop.
	//  3. Everything else without OTLP — no-op provider. Covers the development
	//     cluster (APP_ENV=development) until a collector is deployed, and any
	//     production misconfiguration. Zero noise, zero spans written to pod logs.
	var exporter sdktrace.SpanExporter

	switch {
	case DefaultConfig.OTLPEndpoint != "":
		exporter, err = createOTLPExporter(ctx, DefaultConfig.OTLPEndpoint)
	case cfg.Environment == "local":
		exporter, err = createStdoutExporter()
	default:
		// No OTLP endpoint configured and not running locally: use no-op provider.
		return createNoOpProvider(res), res, nil
	}

	if err != nil {
		return nil, nil, err
	}

	// Create tracer provider with the exporter
	// Use ParentBased sampler to respect upstream sampling decisions while applying
	// our own sampling rate for root spans
	sampler := sdktrace.ParentBased(
		sdktrace.TraceIDRatioBased(samplingRate),
	)

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(attributionProcessor{}),
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sampler),
	)

	// Set global tracer provider
	otel.SetTracerProvider(tp)

	// Configure W3C TraceContext propagator for distributed tracing
	// This enables trace context propagation across HTTP boundaries
	otel.SetTextMapPropagator(propagation.TraceContext{})

	// Return shutdown function that flushes remaining spans
	// Respects the context timeout passed by the caller, or uses configured timeout if context has no deadline
	return func(ctx context.Context) error {
		// Only apply our timeout if the caller didn't provide one
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, shutdownTimeout)
			defer cancel()
		}
		return tp.Shutdown(ctx)
	}, res, nil
}

// newResource describes this process to every signal it exports.
// service.instance.id defaults to a random UUID. Replicas sharing one collector need distinct values.
// OTEL_RESOURCE_ATTRIBUTES and OTEL_SERVICE_NAME override the defaults and the Config values.
func newResource(ctx context.Context, cfg Config) (*resource.Resource, error) {
	res, err := resource.New(ctx,
		resource.WithService(),
		resource.WithAttributes(
			semconv.ServiceName(cfg.ServiceName),
			semconv.ServiceVersion(cfg.ServiceVersion),
			semconv.DeploymentEnvironmentNameKey.String(cfg.Environment),
		),
		resource.WithFromEnv(),
	)
	if err != nil {
		return nil, fmt.Errorf("create resource: %w", err)
	}
	return res, nil
}

// createStdoutExporter creates a stdout trace exporter for development.
func createStdoutExporter() (sdktrace.SpanExporter, error) {
	exporter, err := stdouttrace.New(
		stdouttrace.WithPrettyPrint(),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create stdout exporter: %w", err)
	}
	return exporter, nil
}

// createOTLPExporter creates an OTLP trace exporter. The endpoint's scheme
// decides plaintext or TLS.
//
// TODO: Add retry logic with exponential backoff for network failures
// TODO: Add configurable timeout for gRPC connections
func createOTLPExporter(ctx context.Context, endpoint string) (sdktrace.SpanExporter, error) {
	addr, insecure, err := otlpTarget(endpoint)
	if err != nil {
		return nil, err
	}

	opts := []otlptracegrpc.Option{otlptracegrpc.WithEndpoint(addr)}
	if insecure {
		opts = append(opts, otlptracegrpc.WithInsecure())
	} else {
		opts = append(opts, otlptracegrpc.WithTLSCredentials(credentials.NewClientTLSFromCert(nil, "")))
	}
	client := otlptracegrpc.NewClient(opts...)

	exporter, err := otlptrace.New(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("failed to create OTLP exporter: %w", err)
	}
	return exporter, nil
}

// createNoOpProvider creates a no-op tracer provider for production without OTLP.
// It never samples: a run must not store a trace ID with no exported trace.
func createNoOpProvider(res *resource.Resource) func(context.Context) error {
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.NeverSample()),
	)
	otel.SetTracerProvider(tp)
	return func(ctx context.Context) error {
		return tp.Shutdown(ctx)
	}
}
