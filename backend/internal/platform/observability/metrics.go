package observability

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"google.golang.org/grpc/credentials"
)

// SetupMetrics initializes the OpenTelemetry metrics pipeline and returns the
// meter a binary's instruments are built on, plus a shutdown func that flushes
// pending exports. res is the resource [Setup] returned, so metrics and traces
// carry the same service.instance.id.
//
// Opt-in: only binaries that call it get a metrics pipeline, so adding it here
// changes nothing for the services that only trace. The OTLP reader is attached
// when exporters names otlp and an OTLP endpoint is configured.
// Unlike traces there is no local stdout exporter: periodic metric dumps in a
// dev terminal are noise, not signal.
//
// extraReaders attaches additional sdkmetric.Reader instances to the same
// MeterProvider — the Prometheus bridge in internal/platform/metrics is the
// one caller today. Readers are independent of the OTLP reader above and of
// each other: a service can have neither, either, or both, so an instrument
// built on the returned meter works whether or not a collector is configured.
// A nil reader is skipped, so passing (*metrics.Exporter)(nil).Reader() from a
// service without the Prometheus exporter needs no caller-side nil check.
func SetupMetrics(ctx context.Context, res *resource.Resource, meterName string, exporters MetricExporters, extraReaders ...sdkmetric.Reader) (metric.Meter, func(context.Context) error, error) {
	otlpReader, err := otlpMetricReader(ctx, exporters)
	if err != nil {
		return nil, nil, err
	}
	mpOpts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	if otlpReader != nil {
		mpOpts = append(mpOpts, sdkmetric.WithReader(otlpReader))
	}

	for _, r := range extraReaders {
		if r != nil {
			mpOpts = append(mpOpts, sdkmetric.WithReader(r))
		}
	}

	// No reader at all (no OTLP reader, no extra readers): a provider with no
	// reader records nothing and exports nothing. The instruments still exist,
	// so no call site needs a nil check and nothing is written to pod logs.
	mp := sdkmetric.NewMeterProvider(mpOpts...)
	otel.SetMeterProvider(mp)
	return mp.Meter(meterName), mp.Shutdown, nil
}

// otlpMetricReader is the periodic OTLP reader, or nil when exporters does not
// name otlp or no endpoint is configured.
func otlpMetricReader(ctx context.Context, exporters MetricExporters) (sdkmetric.Reader, error) {
	endpoint := DefaultConfig.OTLPEndpoint
	if !exporters.OTLP || endpoint == "" {
		return nil, nil
	}
	addr, insecure, err := otlpTarget(endpoint)
	if err != nil {
		return nil, err
	}
	opts := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpoint(addr)}
	if insecure {
		opts = append(opts, otlpmetricgrpc.WithInsecure())
	} else {
		opts = append(opts, otlpmetricgrpc.WithTLSCredentials(credentials.NewClientTLSFromCert(nil, "")))
	}
	exporter, err := otlpmetricgrpc.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("create OTLP metric exporter: %w", err)
	}
	return sdkmetric.NewPeriodicReader(exporter), nil
}
