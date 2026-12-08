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

// otlpUsesGRPC resolves the OTLP protocol for signal from
// OTEL_EXPORTER_OTLP_<SIGNAL>_PROTOCOL, then OTEL_EXPORTER_OTLP_PROTOCOL.
// grpc and http/protobuf are supported, case-insensitive. The default is http/protobuf.
// An unsupported value is logged and ignored.
func otlpUsesGRPC(ctx context.Context, signal string, logger logging.Logger) bool {
	for _, key := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL"} {
		v := os.Getenv(key)
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "":
			continue
		case "grpc":
			return true
		case "http/protobuf":
			return false
		default:
			logger.Warn(ctx, "Ignoring an unsupported OTLP protocol",
				logging.Field{Key: "variable", Value: key},
				logging.Field{Key: "value", Value: v},
			)
		}
	}
	return false
}
