package observability

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/config"
)

// SamplingRateString renders the configured sampling rate for passing to a
// workload this process provisions or injects, so it samples at the same rate.
// Empty when unset, which leaves that image on its own per-environment default.
func SamplingRateString() string {
	if DefaultConfig.SamplingRate == nil {
		return ""
	}
	return strconv.FormatFloat(*DefaultConfig.SamplingRate, 'f', -1, 64)
}

// TenantOTLPEndpoint is the collector tenant pods export to. The chart renders
// it from the global endpoint only, so a per-service override cannot split the
// tenant export, the identity-proxy and the policy bundle across collectors.
// A process without that config, such as the identity-proxy, uses its own
// OTEL_EXPORTER_OTLP_ENDPOINT.
func TenantOTLPEndpoint() string {
	// The standalone agent proxy has no route to the control plane's collector.
	if DefaultConfig.TenantOTLPDisabled {
		return ""
	}
	if DefaultConfig.TenantOTLPEndpoint != "" {
		return DefaultConfig.TenantOTLPEndpoint
	}
	return os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
}

// TenantOTLPProtocol is the OTLP protocol of [TenantOTLPEndpoint]: grpc for the
// rendered endpoint, which is the chart's gRPC URL, and otherwise the process's
// own supported OTEL_EXPORTER_OTLP_PROTOCOL, or the specification default http/protobuf.
func TenantOTLPProtocol() string {
	if DefaultConfig.TenantOTLPDisabled {
		return ""
	}
	if DefaultConfig.TenantOTLPEndpoint != "" {
		return protocolGRPC
	}
	protocol, _ := otlpProtocol("OTEL_EXPORTER_OTLP_PROTOCOL")
	return protocol
}

// CollectorAuthority returns the tenant collector's host:port, the :authority
// its gRPC exporters send. Empty when no endpoint with an http or https scheme is set.
// Tenant sidecars use it to recognize telemetry export calls; see
// docs/adr/2026-09-18-telemetry-collector-platform-destination.md.
func CollectorAuthority() string {
	u, err := url.Parse(TenantOTLPEndpoint())
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Host
}

// ObservabilityConfig holds the shared observability tunables that are identical
// across every service binary. Loaded from
// internal/platform/observability/config/base.yaml, its environment overlay and
// the file the chart renders.
type ObservabilityConfig struct {
	// TenantOTLPEndpoint is the collector tenant pods export to; see TenantOTLPEndpoint().
	TenantOTLPEndpoint string `yaml:"tenantOtlpEndpoint"`
	TenantOTLPDisabled bool   `yaml:"tenantOtlpDisabled"`

	// SamplingRate is the fraction of root spans to sample (0.0–1.0).
	SamplingRate *float64 `yaml:"samplingRate,omitempty"`

	// LogFormat controls log output style: "console" or "json".
	LogFormat string `yaml:"logFormat"`
}

// MetricExporters is the set of metric exporters a service runs.
type MetricExporters struct {
	OTLP       bool
	Prometheus bool
	Console    bool
}

// MetricExportersFromEnv reads OTEL_METRICS_EXPORTER, which the chart sets per
// workload. ignored lists the names the service does not run. The caller logs them.
func MetricExportersFromEnv() (exporters MetricExporters, ignored []string) {
	return parseMetricExporters(os.Getenv("OTEL_METRICS_EXPORTER"))
}

// parseMetricExporters reads an OTEL_METRICS_EXPORTER value as the
// OpenTelemetry SDK specification defines: a case-insensitive, comma-separated
// list of otlp, prometheus, console and none. Empty means otlp.
// An unrecognized name is ignored. A value with no recognized name is ignored as a whole and means otlp.
// none alone selects no exporter. Combined with other names it is ignored.
func parseMetricExporters(v string) (exporters MetricExporters, ignored []string) {
	if strings.TrimSpace(v) == "" {
		return MetricExporters{OTLP: true}, nil
	}
	names := strings.Split(v, ",")
	none := false
	for _, name := range names {
		name = strings.TrimSpace(name)
		switch strings.ToLower(name) {
		case "":
			// An empty entry, as from a trailing comma, names nothing.
		case "otlp":
			exporters.OTLP = true
		case "prometheus":
			exporters.Prometheus = true
		case "console":
			exporters.Console = true
		case "none":
			none = true
		default:
			ignored = append(ignored, name)
		}
	}
	switch {
	case exporters != MetricExporters{}:
		if none {
			ignored = append(ignored, "none")
		}
	case none:
		// none alone, or with only unrecognized names, selects no exporter.
	default:
		exporters.OTLP = true
	}
	return exporters, ignored
}

// DefaultConfig holds the shared observability configuration loaded at startup.
// Service binaries and the logging package read from this instead of
// re-declaring platform tunables in every service config.
var DefaultConfig = mustLoadConfig()

func mustLoadConfig() *ObservabilityConfig {
	cfg, err := config.LoadService[ObservabilityConfig]("internal/platform/observability", config.Environment())
	if err == nil {
		err = applyGoSetEnv(cfg, os.Getenv)
	}
	if err != nil {
		panic(fmt.Errorf("observability: load config: %w", err))
	}
	return cfg
}

// applyGoSetEnv reads the sampling rate kora-agents and the operator set on
// the session-manager and identity-proxy containers they build, which have
// no rendered config file (docs/adr/2026-10-06-rendered-service-config-files.md).
func applyGoSetEnv(cfg *ObservabilityConfig, getenv func(string) string) error {
	if v := getenv("KORA_SAMPLING_RATE"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("KORA_SAMPLING_RATE %q is not a number: %w", v, err)
		}
		cfg.SamplingRate = &f
	}
	return nil
}
