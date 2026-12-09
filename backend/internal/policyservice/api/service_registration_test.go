package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// idempotentVocab is a vocabulary repository whose upserts change nothing,
// which is what a service re-registering an unchanged catalog produces.
type idempotentVocab struct{ vocabulary.Repository }

func (idempotentVocab) Upsert(context.Context, *vocabulary.ScopeEntry) (bool, error) {
	return false, nil
}

// TestRegisterRoutes_KicksOnlyOnAChange covers the periodic re-registration
// every service performs. A registration that moved nothing asks for no
// rebuild, and one that changed the table asks for one.
func TestRegisterRoutes_KicksOnlyOnAChange(t *testing.T) {
	declared := []routes.ScopeDeclaration{{
		Scope:        "inference:invoke",
		ResourceType: "inference",
		Action:       "invoke",
		PathSegments: []string{},
	}}
	declaredRoutes := []routes.RouteScope{{PathPrefix: "/v1/chat", Method: "POST", RequiredScope: "inference:invoke"}}

	for _, tt := range []struct {
		name      string
		unchanged bool
		want      int
	}{
		{name: "unchanged", unchanged: true, want: 0},
		{name: "changed", unchanged: false, want: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRouteRepo()
			repo.unchanged = tt.unchanged
			s := &Service{
				vocabRepo:  idempotentVocab{},
				routeStore: routes.NewStore(),
				routeRepo:  repo,
				rebuild:    &countingKicker{},
				logger:     logging.NewLoggerWithOutput(io.Discard),
			}

			if err := s.RegisterRoutesWithPrune(context.Background(), "inference-gateway", "", declaredRoutes, declared, false); err != nil {
				t.Fatalf("RegisterRoutesWithPrune: %v", err)
			}

			if got := kicks(s); got != tt.want {
				t.Errorf("rebuilds = %d, want %d", got, tt.want)
			}
		})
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
				vocabRepo:  tt.vocab,
				routeStore: routes.NewStore(),
				routeRepo:  newFakeRouteRepo(&routes.Registration{Service: "svc", TenantID: tt.tenantID, Routes: declaredRoutes, Scopes: declared}),
				rebuild:    &countingKicker{},
				logger:     logging.NewLoggerWithOutput(io.Discard),
			}

			err := s.RegisterRoutesWithPrune(context.Background(), "svc", tt.tenantID, declaredRoutes, declared, false)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
