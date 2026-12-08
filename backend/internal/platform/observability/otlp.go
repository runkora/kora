package observability

import (
	"context"
	"os"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The signals Kora exports over OTLP. Each names its OTEL_EXPORTER_OTLP_<SIGNAL>_* variables.
const (
	signalTraces  = "TRACES"
	signalMetrics = "METRICS"
)

// otlpConfigured reports whether an OTLP endpoint is set for signal. The OTLP
// exporters read the endpoint, headers and TLS settings from the environment
// themselves. Kora exports only when an endpoint is set. A pod without a
// collector must not retry the specification's localhost default forever.
func otlpConfigured(signal string) bool {
	return os.Getenv("OTEL_EXPORTER_OTLP_"+signal+"_ENDPOINT") != "" || os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != ""
}

// The OTLP protocols Kora supports.
const (
	protocolGRPC         = "grpc"
	protocolHTTPProtobuf = "http/protobuf"
)

// otlpProtocol resolves the OTLP protocol from the first of keys that holds a
// supported value: grpc or http/protobuf, case-insensitive. The default is
// http/protobuf. ignored lists the keys whose value was not supported.
func otlpProtocol(keys ...string) (protocol string, ignored []string) {
	for _, key := range keys {
		switch v := strings.ToLower(strings.TrimSpace(os.Getenv(key))); v {
		case "":
		case protocolGRPC, protocolHTTPProtobuf:
			return v, ignored
		default:
			ignored = append(ignored, key)
		}
	}
	return protocolHTTPProtobuf, ignored
}

// otlpUsesGRPC resolves the OTLP protocol for signal from
// OTEL_EXPORTER_OTLP_<SIGNAL>_PROTOCOL, then OTEL_EXPORTER_OTLP_PROTOCOL.
// An unsupported value is logged and ignored.
func otlpUsesGRPC(ctx context.Context, signal string, logger logging.Logger) bool {
	protocol, ignored := otlpProtocol("OTEL_EXPORTER_OTLP_"+signal+"_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL")
	for _, key := range ignored {
		logger.Warn(ctx, "Ignoring an unsupported OTLP protocol",
			logging.Field{Key: "variable", Value: key},
			logging.Field{Key: "value", Value: os.Getenv(key)},
		)
	}
	return protocol == protocolGRPC
}
