package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	platformapi "github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
)

// fakeLimits serves the limits of the tenants in it.
type fakeLimits map[string]declarative.Limits

func (f fakeLimits) TenantLimits(tenantID string) (declarative.Limits, bool) {
	l, ok := f[tenantID]
	return l, ok
}

// limitedRoles stands in for a repository that refuses writes with err and records the limit
// each write passed and the refusals reported to it.
type limitedRoles struct {
	roles.Repository
	err      error
	limits   []*roles.Limit
	refusals []*limits.ExceededError
}

func (r *limitedRoles) Upsert(_ context.Context, _ *roles.RoleEntry, limit *roles.Limit) error {
	r.limits = append(r.limits, limit)
	return r.err
}

func (r *limitedRoles) UpsertDeclared(_ context.Context, _ *roles.RoleEntry, limit *roles.Limit) error {
	r.limits = append(r.limits, limit)
	return r.err
}

func (r *limitedRoles) RecordLimitExceeded(_ context.Context, _ string, e *limits.ExceededError) error {
	r.refusals = append(r.refusals, e)
	return nil
}

func limitedRoleService(t *testing.T, repo roles.Repository, l fakeLimits) *Service {
	t.Helper()
	svc := newDeclaredTestService(t, repo)
	svc.vocabRepo = knownScopes{scopes: map[string]bool{"agents:runs:read": true}}
	if l != nil {
		svc.SetTenantLimits(l)
	}
	return svc
}

func TestRolesLimitUnsetChangesNothing(t *testing.T) {
	for name, l := range map[string]fakeLimits{
		"no source":     nil,
		"no entry":      {},
		"other limits":  {"t1": {Agents: new(int32(1))}},
		"other tenants": {"t2": {Roles: new(int32(0))}},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &limitedRoles{}
			svc := limitedRoleService(t, repo, l)
			if _, err := svc.UpsertRole(context.Background(), "t1", "eng", []string{"agents:runs:read"}, nil); err != nil {
				t.Fatalf("UpsertRole: %v", err)
			}
			if repo.limits[0] != nil {
				t.Errorf("limit = %+v, want none", repo.limits[0])
			}
		})
	}
}

// The limit passed on counts custom roles only.
func TestRolesLimitExcludesReservedRoles(t *testing.T) {
	repo := &limitedRoles{}
	svc := limitedRoleService(t, repo, fakeLimits{"t1": {Roles: new(int32(3))}})
	if _, err := svc.UpsertRole(context.Background(), "t1", "eng", []string{"agents:runs:read"}, nil); err != nil {
		t.Fatal(err)
	}
	got := repo.limits[0]
	if got == nil || got.Max != 3 || !slices.Equal(got.Exclude, bundle.ReservedRoleNames) {
		t.Errorf("limit = %+v, want 3 excluding the reserved roles", got)
	}
}

func TestRolesLimitRefusalIsRecordedAndReturned(t *testing.T) {
	refusal := &limits.ExceededError{Limit: limits.Roles, Max: 2, Current: 2}
	repo := &limitedRoles{err: refusal}
	svc := limitedRoleService(t, repo, fakeLimits{"t1": {Roles: new(int32(2))}})

	_, err := svc.UpsertRole(context.Background(), "t1", "eng", []string{"agents:runs:read"}, nil)
	if !errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("UpsertRole = %v, want a limit refusal", err)
	}
	if len(repo.refusals) != 1 || repo.refusals[0] != refusal {
		t.Errorf("recorded refusals = %v, want the refusal", repo.refusals)
	}
}

func TestRoleHandlerWritesALimitRefusal(t *testing.T) {
	c := &Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	rec := httptest.NewRecorder()
	c.writeRoleError(context.Background(), rec, &limits.ExceededError{Limit: limits.Roles, Max: 4, Current: 4})

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	var out platformapi.APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != platformapi.ErrCodeLimitExceeded || out.Message != "the tenant limit of 4 roles is reached" || out.Details["limit"] != "roles" {
		t.Errorf("body = %+v", out)
	}
}

func TestRoleApplierMapsALimitRefusalToInvalid(t *testing.T) {
	repo := &limitedRoles{err: &limits.ExceededError{Limit: limits.Roles, Max: 2, Current: 2}}
	svc := limitedRoleService(t, repo, fakeLimits{"t1": {Roles: new(int32(2))}})
	res, err := NewRoleApplier(svc).Apply(context.Background(), roleItem(t, "reviewers", map[string]any{"scopes": []string{"agents:runs:read"}}))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if res.Outcome != declarative.OutcomeInvalid || res.Message != "the tenant limit of 2 roles is reached" {
		t.Errorf("result = %+v, want OutcomeInvalid naming the limit", res)
	}
	if len(repo.refusals) != 1 {
		t.Errorf("recorded refusals = %d, want 1", len(repo.refusals))
	}
}

func (r *limitedRoles) GetByRole(context.Context, string, string) (*roles.RoleEntry, error) {
	return nil, roles.ErrRoleNotFound
}
