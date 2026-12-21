package observability

import (
	"slices"
	"testing"
)

// CollectorAuthority is the host:port of an http or https endpoint, and empty otherwise.
func TestCollectorAuthority(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	saved := *DefaultConfig
	t.Cleanup(func() { *DefaultConfig = saved })

	for endpoint, want := range map[string]string{
		"http://collector:4317":              "collector:4317",
		"https://collector:4317/":            "collector:4317",
		"http://otel.observability.svc:4317": "otel.observability.svc:4317",
		"collector:4317":                     "",
		"grpc://collector:4317":              "",
		"":                                   "",
	} {
		DefaultConfig.TenantOTLPEndpoint = endpoint
		if got := CollectorAuthority(); got != want {
			t.Errorf("CollectorAuthority() with %q = %q, want %q", endpoint, got, want)
		}
	}
}

// The tenant collector falls back to the process's own OTEL_EXPORTER_OTLP_ENDPOINT.
func TestTenantOTLPEndpoint(t *testing.T) {
	saved := *DefaultConfig
	t.Cleanup(func() { *DefaultConfig = saved })
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://own:4317")

	DefaultConfig.TenantOTLPEndpoint = ""
	if got := TenantOTLPEndpoint(); got != "http://own:4317" {
		t.Errorf("TenantOTLPEndpoint() = %q, want the process's own endpoint", got)
	}
	DefaultConfig.TenantOTLPEndpoint = "http://global:4317"
	if got := TenantOTLPEndpoint(); got != "http://global:4317" {
		t.Errorf("TenantOTLPEndpoint() = %q, want the rendered tenant endpoint", got)
	}
	DefaultConfig.TenantOTLPDisabled = true
	if TenantOTLPEndpoint() != "" || TenantOTLPProtocol() != "" || CollectorAuthority() != "" || !otlpConfigured(signalTraces) {
		t.Fatal("disabling tenant export must keep control plane telemetry and omit the collector from agent policy")
	}
}

func TestApplyGoSetEnv(t *testing.T) {
	cfg := &ObservabilityConfig{}
	if err := applyGoSetEnv(cfg, func(k string) string { return map[string]string{"KORA_SAMPLING_RATE": "0.25"}[k] }); err != nil {
		t.Fatalf("applyGoSetEnv() error: %v", err)
	}
	if cfg.SamplingRate == nil || *cfg.SamplingRate != 0.25 {
		t.Errorf("sampling %v, want 0.25", cfg.SamplingRate)
	}

	bad := map[string]string{"KORA_SAMPLING_RATE": "most"}
	if err := applyGoSetEnv(&ObservabilityConfig{}, func(k string) string { return bad[k] }); err == nil {
		t.Error("a malformed KORA_SAMPLING_RATE must fail")
	}
}

func TestParseMetricExporters(t *testing.T) {
	tests := []struct {
		value       string
		want        MetricExporters
		wantIgnored []string
	}{
		{value: "", want: MetricExporters{OTLP: true}},
		{value: "  ", want: MetricExporters{OTLP: true}},
		{value: "otlp", want: MetricExporters{OTLP: true}},
		{value: "OTLP", want: MetricExporters{OTLP: true}},
		{value: "prometheus", want: MetricExporters{Prometheus: true}},
		{value: "Console", want: MetricExporters{Console: true}},
		{value: "none", want: MetricExporters{}},
		{value: "NONE", want: MetricExporters{}},
		{value: "prometheus,otlp", want: MetricExporters{OTLP: true, Prometheus: true}},
		{value: " otlp , Prometheus ", want: MetricExporters{OTLP: true, Prometheus: true}},
		{value: "none,otlp", want: MetricExporters{OTLP: true}, wantIgnored: []string{"none"}},
		{value: "none,statsd", want: MetricExporters{}, wantIgnored: []string{"statsd"}},
		{value: "statsd", want: MetricExporters{OTLP: true}, wantIgnored: []string{"statsd"}},
		{value: "prometheus, statsd", want: MetricExporters{Prometheus: true}, wantIgnored: []string{"statsd"}},
		{value: "otlp,", want: MetricExporters{OTLP: true}},
	}
	for _, tt := range tests {
		got, ignored := parseMetricExporters(tt.value)
		if got != tt.want || !slices.Equal(ignored, tt.wantIgnored) {
			t.Errorf("parseMetricExporters(%q) = %+v, ignored %q; want %+v, ignored %q", tt.value, got, ignored, tt.want, tt.wantIgnored)
		}
	}
}

// MetricExportersFromEnv reads OTEL_METRICS_EXPORTER and reports the names it ignores.
func TestMetricExportersFromEnv(t *testing.T) {
	t.Setenv("OTEL_METRICS_EXPORTER", "")
	if got, ignored := MetricExportersFromEnv(); got != (MetricExporters{OTLP: true}) || ignored != nil {
		t.Errorf("unset = %+v, ignored %q; want otlp", got, ignored)
	}
	t.Setenv("OTEL_METRICS_EXPORTER", "Prometheus")
	if got, _ := MetricExportersFromEnv(); got != (MetricExporters{Prometheus: true}) {
		t.Errorf("Prometheus = %+v", got)
	}
	t.Setenv("OTEL_METRICS_EXPORTER", "statsd")
	if got, ignored := MetricExportersFromEnv(); got != (MetricExporters{OTLP: true}) || len(ignored) != 1 {
		t.Errorf("statsd = %+v, ignored %q; want otlp and statsd ignored", got, ignored)
	}
}

// The tenant protocol is grpc for the rendered tenant endpoint, and otherwise
// follows the process's own protocol with the specification default.
func TestTenantOTLPProtocol(t *testing.T) {
	saved := *DefaultConfig
	t.Cleanup(func() { *DefaultConfig = saved })

	DefaultConfig.TenantOTLPEndpoint = "http://global:4317"
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	if got := TenantOTLPProtocol(); got != "grpc" {
		t.Errorf("rendered endpoint: protocol = %q, want grpc", got)
	}
	DefaultConfig.TenantOTLPEndpoint = ""
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", " GRPC ")
	if got := TenantOTLPProtocol(); got != "grpc" {
		t.Errorf("own protocol = %q, want grpc", got)
	}
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "")
	if got := TenantOTLPProtocol(); got != "http/protobuf" {
		t.Errorf("unset protocol = %q, want the default http/protobuf", got)
	}
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/json")
	if got := TenantOTLPProtocol(); got != "http/protobuf" {
		t.Errorf("unsupported protocol = %q, want the default http/protobuf", got)
	}
}
