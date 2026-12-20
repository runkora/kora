package inferencegw

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

func TestPostgres_ConcurrentCommitments(t *testing.T) {
	_, pool, tenant := testUsageRepo(t)
	ctx := t.Context()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM inference_commitments WHERE tenant_id=$1", tenant)
		_, _ = pool.Exec(context.Background(), "DELETE FROM inference_commitment_balances WHERE tenant_id=$1", tenant)
	})
	ledger := commitmentLedger{db: storage.NewPool(pool)}
	key := pmKey{"bedrock:test", "model"}
	newAdmission := func() *admission {
		return &admission{principal: principal{TenantID: tenant, PrincipalID: "principal"}, ceiling: tenantCeiling{limit: 100}}
	}
	// A full balance from the previous month must not block new work.
	if _, err := pool.Exec(ctx, `INSERT INTO inference_commitment_balances VALUES($1,date_trunc('month',now() AT TIME ZONE 'UTC')::date - interval '1 month',100)`, tenant); err != nil {
		t.Fatal(err)
	}
	ids := make(chan string, 40)
	var wg sync.WaitGroup
	for range cap(ids) {
		wg.Go(func() {
			a := newAdmission()
			err := ledger.hold(ctx, a, key, 10)
			if err == nil {
				ids <- a.id
			} else if !errors.Is(err, ErrBudgetExceeded) {
				t.Errorf("hold: %v", err)
			}
		})
	}
	wg.Wait()
	if len(ids) != 10 {
		t.Fatalf("admitted %d, want 10", len(ids))
	}
	id := <-ids
	for range 8 {
		wg.Go(func() {
			if err := ledger.settle(ctx, id, 3); err != nil {
				t.Errorf("settle: %v", err)
			}
		})
	}
	wg.Wait()
	if err := ledger.hold(ctx, newAdmission(), key, 8); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("duplicate refund: %v", err)
	}
	if err := ledger.hold(ctx, newAdmission(), key, 7); err != nil {
		t.Fatal(err)
	}
}

func TestCommitmentPolicy(t *testing.T) {
	s := retryTestService()
	s.router = NewRoutingEngine(map[ProviderName]ProviderConnector{"bedrock:test": &stubConnector{name: "bedrock:test"}}, nil, nil)
	config := CommitmentCeiling{TenantID: "t", MonthlyMicros: 100, Deployments: []AttemptMaximum{{Provider: "bedrock:test", ModelID: "test", MaximumMicros: 10}}}
	if err := s.ConfigureCommitments(&storage.Pool{}, []CommitmentCeiling{config, config}); err == nil {
		t.Fatal("duplicate setting")
	}
	if err := s.ConfigureCommitments(&storage.Pool{}, []CommitmentCeiling{config}); err != nil {
		t.Fatal(err)
	}
	if err := s.reserveAttempt(t.Context(), RouteTarget{}); !errors.Is(err, errCommitmentUnavailable) {
		t.Fatalf("missing admission: %v", err)
	}
	if resp := inferenceErrorResponse(errUnboundedTarget); resp.StatusCode != 503 || resp.Code != "COMMITMENT_UNAVAILABLE" {
		t.Fatalf("unbounded response: %+v", resp)
	}
	ctx := s.withAdmission(t.Context(), principal{TenantID: "t", PrincipalID: "test"})
	for _, model := range []string{"test", "missing"} {
		_, _, _, err := retryTargets(ctx, s, []RouteTarget{{Provider: "bedrock:test", ModelID: model}}, CapabilityChat, "retry", func(ProviderConnector, RouteTarget) (string, error) {
			t.Fatal("dispatched without price or bound")
			return "", nil
		})
		if !errors.Is(err, errCommitmentUnavailable) {
			t.Fatalf("model %s: %v", model, err)
		}
	}
	if err := s.reserveAttempt(s.withAdmission(t.Context(), principal{TenantID: "other", PrincipalID: "test"}), RouteTarget{}); err != nil {
		t.Fatal(err)
	}
}

func TestPostgres_CommitmentLifecycle(t *testing.T) {
	_, pool, tenant := testUsageRepo(t)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM inference_commitments WHERE tenant_id=$1", tenant)
		_, _ = pool.Exec(context.Background(), "DELETE FROM inference_commitment_balances WHERE tenant_id=$1", tenant)
	})
	s := retryTestService()
	s.router = NewRoutingEngine(map[ProviderName]ProviderConnector{"bedrock:test": &stubConnector{name: "bedrock:test"}}, nil, nil)
	s.pricing = NewStaticPricingCache([]ModelPricing{{Provider: "bedrock:test", ModelID: "test", InputCostPerMillion: 1}})
	config := CommitmentCeiling{TenantID: tenant, MonthlyMicros: 100, Deployments: []AttemptMaximum{{Provider: "bedrock:test", ModelID: "test", MaximumMicros: 10}}}
	if err := s.ConfigureCommitments(storage.NewPool(pool), []CommitmentCeiling{config}); err != nil {
		t.Fatal(err)
	}
	target := RouteTarget{Provider: "bedrock:test", ModelID: "test"}
	check := func(want int64) {
		t.Helper()
		var total int64
		if err := pool.QueryRow(t.Context(), "SELECT committed_micros FROM inference_commitment_balances WHERE tenant_id=$1 AND period=$2", tenant, periodStart(cadenceMonthly, time.Now())).Scan(&total); err != nil || total != want {
			t.Fatalf("total %d, want %d, err %v", total, want, err)
		}
	}
	start := func() context.Context {
		return s.withAdmission(t.Context(), principal{TenantID: tenant, PrincipalID: "test"})
	}
	_, err := dispatchAttempt(start(), s, nil, target, func(ProviderConnector, RouteTarget) (string, error) { return "", &ConnectorError{BeforeDispatch: true} })
	if err == nil {
		t.Fatal("expected local rejection")
	}
	check(0)
	ctx, cancel := context.WithCancel(start())
	defer cancel()
	_, err = dispatchAttempt(ctx, s, nil, target, func(ProviderConnector, RouteTarget) (string, error) { cancel(); return "", ctx.Err() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("disconnect: %v", err)
	}
	check(10)
	repo := newMockUsageRepo()
	s.usage = repo
	for _, tc := range []struct {
		name     string
		rec      InferenceUsageRecord
		writeErr error
		want     int64
	}{
		{"missing usage", InferenceUsageRecord{}, nil, 20},
		{"unknown price", InferenceUsageRecord{PromptTokens: 1, PriceUnknown: true}, nil, 30},
		{"free output", InferenceUsageRecord{CompletionTokens: 1}, nil, 30},
		{"metered after insert failure", InferenceUsageRecord{PromptTokens: 1, EstimatedCostUSD: 0.000001}, errors.New("insert failed"), 31},
		{"round up", InferenceUsageRecord{PromptTokens: 2, EstimatedCostUSD: 0.0000025}, nil, 34},
	} {
		t.Log(tc.name)
		ctx := start()
		unbounded := RouteTarget{Provider: target.Provider, ModelID: "unbounded"}
		_, used, _, err := retryTargets(ctx, s, []RouteTarget{unbounded, target}, CapabilityChat, "retry", func(_ ProviderConnector, got RouteTarget) (string, error) {
			if got.ModelID != target.ModelID {
				t.Fatalf("unbounded dispatch: %s", got.ModelID)
			}
			return "", nil
		})
		if err != nil || used == nil {
			t.Fatalf("fallback: %v", err)
		}
		repo.createErr = tc.writeErr
		tc.rec.Status = UsageStatusSuccess
		if err := s.writeUsage(ctx, tc.rec); !errors.Is(err, tc.writeErr) {
			t.Fatalf("write: %v", err)
		}
		check(tc.want)
	}
}
