package inferencegw

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/metrics"
)

// Test the actual exporter and metric names used in the Grafana queries.
// The local cluster exports OTLP by default.
func TestDashboardSeries(t *testing.T) {
	exp, err := metrics.New(metrics.Config{})
	if err != nil {
		t.Fatal(err)
	}
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exp.Reader()))
	defer func() { _ = provider.Shutdown(t.Context()) }()
	m, err := newUsageMetrics(provider.Meter("test"))
	if err != nil {
		t.Fatal(err)
	}
	m.firstEvent(t.Context(), time.Now(), DialectOpenAI)
	m.record(t.Context(), InferenceUsageRecord{Status: UsageStatusSuccess, APIDialect: DialectOpenAI, LatencyMS: 1200, RetryCount: 1, ModelID: "test", EstimatedCostUSD: 0.1, PromptTokens: 42})
	w := httptest.NewRecorder()
	exp.Server(logging.NewLoggerWithOutput(io.Discard)).Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, suffix := range []string{"tokens_total", "cost_usd_total", "request_seconds_count", "request_seconds_bucket", "first_event_seconds_bucket", "successful_request_retries_sum"} {
		if !strings.Contains(w.Body.String(), "kora_inference_gateway_"+suffix+"{") {
			t.Errorf("missing dashboard series %s", suffix)
		}
	}
}
