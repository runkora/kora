package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// fakeTenantLister returns a fixed tenant set, standing in for the bundle
// server's union of the registry, tenants with grants and tenants with routes.
type fakeTenantLister struct {
	tenants []string
}

func (f fakeTenantLister) KnownTenantIDs(context.Context) ([]string, error) {
	return f.tenants, nil
}

// TestRecordWriteAll_CoversTenantsWithoutGrants pins the tenant set a global
// route registration marks dirty. A tenant whose principals hold roles alone
// has no grant rows and must still be marked.
func TestRecordWriteAll_CoversTenantsWithoutGrants(t *testing.T) {
	roleOnlyTenant := "roles-but-no-grants"
	s := &Service{
		tenants:     fakeTenantLister{tenants: []string{"has-grants", roleOnlyTenant}},
		rebuild:     &countingKicker{},
		lastWriteAt: make(map[string]time.Time),
	}

	s.recordWriteAll(context.Background())

	for _, tenantID := range []string{"has-grants", roleOnlyTenant} {
		if _, ok := s.lastWriteAt[tenantID]; !ok {
			t.Errorf("tenant %q was not marked dirty", tenantID)
		}
	}
	if kicks(s) != 1 {
		t.Errorf("rebuilds = %d, want 1", kicks(s))
	}
}

// idempotentVocab is a vocabulary repository whose upserts change nothing,
// which is what a service re-registering an unchanged catalog produces.
type idempotentVocab struct{ vocabulary.Repository }

func (idempotentVocab) Upsert(context.Context, *vocabulary.ScopeEntry) (bool, error) {
	return false, nil
}

// TestRegisterRoutes_NoOpDoesNotRebuild covers the periodic re-registration
// every service performs. A registration that moved nothing asks for no rebuild.
func TestRegisterRoutes_NoOpDoesNotRebuild(t *testing.T) {
	declared := []routes.ScopeDeclaration{{
		Scope:        "inference:invoke",
		ResourceType: "inference",
		Action:       "invoke",
		PathSegments: []string{},
	}}
	declaredRoutes := []routes.RouteScope{{PathPrefix: "/v1/chat", Method: "POST", RequiredScope: "inference:invoke"}}

	s := &Service{
		vocabRepo:  idempotentVocab{},
		routeStore: routes.NewStore(),
		// The catalog this service registered previously.
		routeRepo:   newFakeRouteRepo(&routes.Registration{Service: "inference-gateway", Routes: declaredRoutes, Scopes: declared}),
		rebuild:     &countingKicker{},
		tenants:     fakeTenantLister{tenants: []string{"tenant-1"}},
		logger:      logging.NewLoggerWithOutput(io.Discard),
		lastWriteAt: make(map[string]time.Time),
	}

	if err := s.RegisterRoutesWithPrune(context.Background(), "inference-gateway", "", declaredRoutes, declared, false); err != nil {
		t.Fatalf("RegisterRoutesWithPrune: %v", err)
	}

	if len(s.lastWriteAt) != 0 || kicks(s) != 0 {
		t.Errorf("an unchanged registration marked %d tenants dirty and asked for %d rebuilds, want 0", len(s.lastWriteAt), kicks(s))
	}
}

// foreignVocab answers every upsert as a scope another service owns.
type foreignVocab struct{ vocabulary.Repository }

func (foreignVocab) Upsert(context.Context, *vocabulary.ScopeEntry) (bool, error) {
	return false, fmt.Errorf("%w: other-service", vocabulary.ErrScopeOwnedByAnother)
}

func (foreignVocab) Exists(context.Context, string) (bool, error) { return true, nil }

// The vocabulary is shared by every tenant. A tenant registration may not
// write to it, and a service that declares another's scope is skipped.
func TestRegisterRoutes_ScopeDeclarations(t *testing.T) {
	declared := []routes.ScopeDeclaration{{Scope: "thing:read", ResourceType: "thing", Action: "read"}}
	declaredRoutes := []routes.RouteScope{{PathPrefix: "/v1/thing", Method: "GET", RequiredScope: "thing:read"}}

	tests := []struct {
		name     string
		vocab    vocabulary.Repository
		tenantID string
		wantErr  error
	}{
		{name: "global owner", vocab: idempotentVocab{}},
		{name: "global declaration of a foreign scope is skipped", vocab: foreignVocab{}},
		{name: "tenant declaration is rejected", vocab: foreignVocab{}, tenantID: "tenant-1", wantErr: ErrTenantScopeDeclaration},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{
				vocabRepo:   tt.vocab,
				routeStore:  routes.NewStore(),
				routeRepo:   newFakeRouteRepo(&routes.Registration{Service: "svc", TenantID: tt.tenantID, Routes: declaredRoutes, Scopes: declared}),
				rebuild:     &countingKicker{},
				tenants:     fakeTenantLister{tenants: []string{"tenant-1"}},
				logger:      logging.NewLoggerWithOutput(io.Discard),
				lastWriteAt: make(map[string]time.Time),
			}

			err := s.RegisterRoutesWithPrune(context.Background(), "svc", tt.tenantID, declaredRoutes, declared, false)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
