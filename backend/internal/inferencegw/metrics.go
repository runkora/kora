package inferencegw

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/runkora/kora/backend/internal/platform/observability"
)

const (
	tokensName   = "kora.inference_gateway.tokens"
	costName     = "kora.inference_gateway.cost_usd"
	outcomesName = "kora.inference_gateway.outcomes"
	latencyName  = "kora.inference_gateway.request_seconds"
	firstName    = "kora.inference_gateway.first_event_seconds"
	retryName    = "kora.inference_gateway.successful_request_retries"
)

// usageMetrics counts persisted outcomes, tokens and cost. Latency and retry
// histograms are independent of storage. Keep identities off the unauthenticated
// endpoint (docs/adr/2026-10-06-prometheus-metrics-endpoints.md).
type usageMetrics struct {
	latency, first   metric.Float64Histogram
	retries          metric.Int64Histogram
	tokens, outcomes metric.Int64Counter
	cost             metric.Float64Counter
}

func newUsageMetrics(meter metric.Meter) (*usageMetrics, error) {
	tokens, err := meter.Int64Counter(
		tokensName,
		metric.WithDescription("Tokens of persisted inference usage, by resolved provider model and token type"),
	)
	if err != nil {
		return nil, fmt.Errorf("create tokens counter: %w", err)
	}
	cost, err := meter.Float64Counter(
		costName,
		metric.WithDescription("Estimated cost in USD of persisted inference usage, by resolved provider model"),
	)
	if err != nil {
		return nil, fmt.Errorf("create cost counter: %w", err)
	}
	outcomes, err := meter.Int64Counter(outcomesName, metric.WithDescription("Persisted inference requests by API dialect and outcome"))
	if err != nil {
		return nil, fmt.Errorf("create outcome counter: %w", err)
	}
	buckets := metric.WithExplicitBucketBoundaries(0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 20, 30, 60, 90, 120, 300)
	latency, err := meter.Float64Histogram(latencyName, buckets, metric.WithDescription("Measured request duration before usage persistence, seconds"))
	if err != nil {
		return nil, fmt.Errorf("create latency histogram: %w", err)
	}
	first, err := meter.Float64Histogram(firstName, buckets, metric.WithDescription("Request to first upstream stream event, seconds"))
	if err != nil {
		return nil, fmt.Errorf("create first event histogram: %w", err)
	}
	retries, err := meter.Int64Histogram(retryName, metric.WithDescription("Retries per successful inference request"), metric.WithExplicitBucketBoundaries(0, 1, 2, 3, 4))
	if err != nil {
		return nil, fmt.Errorf("create retry histogram: %w", err)
	}
	return &usageMetrics{outcomes: outcomes, tokens: tokens, cost: cost, first: first, latency: latency, retries: retries}, nil
}

// usageModelLabel is the resolved provider model of rec, as provider/model. It
// is never the virtual model name.
func usageModelLabel(rec InferenceUsageRecord) string {
	if rec.Provider != nil && *rec.Provider != "" {
		return string(*rec.Provider) + "/" + rec.ModelID
	}
	return rec.ModelID
}

func outcomeLabels(rec InferenceUsageRecord) metric.MeasurementOption {
	return metric.WithAttributes(observability.InferenceDialectKey.String(string(rec.APIDialect)), observability.InferenceOutcomeKey.String(string(rec.Status)))
}

func (m *usageMetrics) observe(ctx context.Context, rec InferenceUsageRecord) {
	if m == nil {
		return
	}
	attrs := outcomeLabels(rec)
	// Zero includes refusals without a measurement and sub-millisecond durations.
	if rec.LatencyMS > 0 {
		m.latency.Record(ctx, float64(rec.LatencyMS)/1000, attrs)
	}
	if rec.Status == UsageStatusSuccess {
		m.retries.Record(ctx, int64(rec.RetryCount), attrs)
	}
}

// record runs after persistence to keep counters consistent with stored usage.
func (m *usageMetrics) record(ctx context.Context, rec InferenceUsageRecord) {
	if m == nil {
		return
	}
	m.outcomes.Add(ctx, 1, outcomeLabels(rec))
	model := observability.UsageModelKey.String(usageModelLabel(rec))
	for _, t := range []struct {
		typ   string
		count int
	}{
		{"input", rec.PromptTokens},
		{"output", rec.CompletionTokens},
		{"cache_read", rec.CacheReadInputTokens},
		{"cache_write", rec.CacheCreationInputTokens},
	} {
		if t.count > 0 {
			m.tokens.Add(ctx, int64(t.count), metric.WithAttributes(model, observability.UsageTokenTypeKey.String(t.typ)))
		}
	}
	if rec.EstimatedCostUSD > 0 {
		m.cost.Add(ctx, rec.EstimatedCostUSD, metric.WithAttributes(model))
	}
}

// WithMetrics exports inference metrics on meter.
func (s *Service) WithMetrics(meter metric.Meter) (*Service, error) {
	m, err := newUsageMetrics(meter)
	if err != nil {
		return nil, err
	}
	s.metrics = m
	return s, nil
}

func (m *usageMetrics) firstEvent(ctx context.Context, start time.Time, d APIDialect) {
	if m != nil {
		m.first.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(observability.InferenceDialectKey.String(string(d))))
	}
}
