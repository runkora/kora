package observability

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// SetupMetrics initializes the OpenTelemetry metrics pipeline and returns the
// meter a binary's instruments are built on, plus a shutdown func that flushes
// pending exports. res is the resource [Setup] returned, so metrics and traces
// carry the same service.instance.id.
//
// Opt-in: only binaries that call it get a metrics pipeline, so adding it here
// changes nothing for the services that only trace. exporters selects the push
// readers: OTLP when an OTLP endpoint is configured, and console. Unsupported
// settings are logged through logger.
//
// extraReaders attaches additional sdkmetric.Reader instances to the same
// MeterProvider — the Prometheus bridge in internal/platform/metrics is the
// one caller today. Readers are independent of the push readers and of
// each other: a service can have neither, either, or both, so an instrument
// built on the returned meter works whether or not a collector is configured.
// A nil reader is skipped, so passing (*metrics.Exporter)(nil).Reader() from a
// service without the Prometheus exporter needs no caller-side nil check.
func SetupMetrics(ctx context.Context, res *resource.Resource, meterName string, exporters MetricExporters, logger logging.Logger, extraReaders ...sdkmetric.Reader) (metric.Meter, func(context.Context) error, error) {
	pushReaders, err := pushMetricReaders(ctx, exporters, logger)
	if err != nil {
		return nil, nil, err
	}
	mpOpts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	for _, r := range append(pushReaders, extraReaders...) {
		if r != nil {
			mpOpts = append(mpOpts, sdkmetric.WithReader(r))
		}
	}

	// No reader at all (no push reader, no extra readers): a provider with no
	// reader records nothing and exports nothing. The instruments still exist,
	// so no call site needs a nil check and nothing is written to pod logs.
	mp := sdkmetric.NewMeterProvider(mpOpts...)
	otel.SetMeterProvider(mp)
	return mp.Meter(meterName), mp.Shutdown, nil
}

// pushMetricReaders builds a periodic reader for each push exporter in
// exporters. OTLP needs an endpoint; see otlpConfigured. Console writes to stdout.
func pushMetricReaders(ctx context.Context, exporters MetricExporters, logger logging.Logger) ([]sdkmetric.Reader, error) {
	var readers []sdkmetric.Reader
	if exporters.OTLP && otlpConfigured(signalMetrics) {
		var exp sdkmetric.Exporter
		var err error
		if otlpUsesGRPC(ctx, signalMetrics, logger) {
			exp, err = otlpmetricgrpc.New(ctx)
		} else {
			exp, err = otlpmetrichttp.New(ctx)
		}
		if err != nil {
			return nil, fmt.Errorf("create OTLP metric exporter: %w", err)
		}
		readers = append(readers, sdkmetric.NewPeriodicReader(exp))
	}
	if exporters.Console {
		exp, err := stdoutmetric.New()
		if err != nil {
			return nil, fmt.Errorf("create console metric exporter: %w", err)
		}
		readers = append(readers, sdkmetric.NewPeriodicReader(exp))
	}
	return readers, nil
}
