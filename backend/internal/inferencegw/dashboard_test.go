package inferencegw

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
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
	rec := InferenceUsageRecord{Status: UsageStatusSuccess, APIDialect: DialectOpenAI, LatencyMS: 1200, RetryCount: 1, ModelID: "test", EstimatedCostUSD: 0.1, PromptTokens: 42}
	m.observe(t.Context(), rec)
	m.record(t.Context(), rec)
	w := httptest.NewRecorder()
	exp.Server(logging.NewLoggerWithOutput(io.Discard)).Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	raw, err := os.ReadFile("../../../scripts/inference/dashboard.json")
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct{ Targets []struct{ Expr string } }
	}
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatal(err)
	}
	if len(dashboard.Panels) != 6 {
		t.Fatalf("expected six panels, got %d", len(dashboard.Panels))
	}
	for _, panel := range dashboard.Panels {
		if len(panel.Targets) == 0 {
			t.Fatal("panel has no queries")
		}
		for _, target := range panel.Targets {
			checkDashboardQuery(t, target.Expr, w.Body.String())
		}
	}
}

// The dashboard uses rate over a single selector, optionally grouped by labels.
func checkDashboardQuery(t *testing.T, expr, samples string) {
	t.Helper()
	name := regexp.MustCompile(`rate\((\w+)\[`).FindStringSubmatch(expr)
	if len(name) == 0 {
		t.Fatalf("missing rate selector: %s", expr)
	}
	labels := regexp.MustCompile(`by\s*\(([^)]+)\)`).FindStringSubmatch(expr)
	for line := range strings.SplitSeq(samples, "\n") {
		if !strings.HasPrefix(line, name[1]+"{") {
			continue
		}
		if len(labels) > 0 {
			for label := range strings.SplitSeq(labels[1], ",") {
				if !strings.Contains(line, strings.TrimSpace(label)+`="`) {
					t.Errorf("grouping label %s missing on %s", label, name[1])
				}
			}
		}
		return
	}
	t.Errorf("series missing for %s", expr)
}
