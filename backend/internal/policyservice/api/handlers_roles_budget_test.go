package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
)

// oneRoleRepo holds one stored role; every other method is unused here.
type oneRoleRepo struct {
	roles.Repository
	entry *roles.RoleEntry
}

func (r oneRoleRepo) GetByRole(_ context.Context, _, role string) (*roles.RoleEntry, error) {
	if r.entry == nil || r.entry.Role != role {
		return nil, roles.ErrRoleNotFound
	}
	copied := *r.entry
	return &copied, nil
}

func (r oneRoleRepo) UpdateBudget(_ context.Context, _, role string, budget *roles.BudgetAssignment) (*roles.RoleEntry, error) {
	if r.entry == nil || r.entry.Role != role {
		return nil, roles.ErrRoleNotFound
	}
	copied := *r.entry
	copied.Budget = budget
	return &copied, nil
}

// budgetsEval answers every Check with a fixed decision.
type budgetsEval struct {
	policy.Evaluator
	allow bool
}

func (e budgetsEval) Check(context.Context, policy.CheckInput) (policy.Result, error) {
	return policy.Result{Allow: e.allow}, nil
}

func budgetTestController(stored *roles.RoleEntry, holdsBudgetsWrite bool) *Controller {
	svc := &Service{roleRepo: oneRoleRepo{entry: stored}, logger: logging.NewLoggerWithOutput(io.Discard)}
	return &Controller{svc: svc, eval: budgetsEval{allow: holdsBudgetsWrite}, logger: logging.NewLoggerWithOutput(io.Discard), registry: fakeRegistry{}}
}

func TestRoleBudgetChangeAllowed(t *testing.T) {
	monthly := &roles.BudgetAssignment{LimitUSD: 50, ResetCadence: "monthly"}
	stored := &roles.RoleEntry{Role: "engineer", Budget: monthly}
	human := &token.PlatformClaims{Kora: token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, TenantID: "t1"}}

	cases := []struct {
		name         string
		budget       *roles.BudgetAssignment
		budgetsWrite bool
		wantAllowed  bool
	}{
		{"unchanged budget needs only roles write", &roles.BudgetAssignment{LimitUSD: 50, ResetCadence: "monthly"}, false, true},
		{"changed budget without budgets write", &roles.BudgetAssignment{LimitUSD: 500, ResetCadence: "monthly"}, false, false},
		{"scope-only upsert preserves the stored budget without budgets write", nil, false, true},
		{"changed budget with budgets write", &roles.BudgetAssignment{LimitUSD: 500, ResetCadence: "monthly"}, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := budgetTestController(stored, tc.budgetsWrite)
			w := httptest.NewRecorder()
			write, got := c.authorizedRoleBudget(context.Background(), w, human, "t1", "engineer", tc.budget)
			if (write != nil) != tc.budgetsWrite {
				t.Errorf("unexpected budget write: %v", write)
			}
			if got != tc.wantAllowed {
				t.Errorf("allowed = %v, want %v (status %d)", got, tc.wantAllowed, w.Code)
			}
		})
	}

	c := budgetTestController(nil, false)
	if _, ok := c.authorizedRoleBudget(context.Background(), httptest.NewRecorder(), human, "t1", "new-role", nil); !ok {
		t.Error("a new role without a budget needs no budgets write")
	}
}

func TestHandleUpdateRoleBudget_Refusals(t *testing.T) {
	human := &token.PlatformClaims{Kora: token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, TenantID: "t1"}}
	cases := []struct {
		name      string
		role      string
		body      string
		delegated bool
		want      int
	}{
		{"delegated run", "engineer", `{"budget":null}`, true, http.StatusForbidden},
		{"reserved role", "platform-admin", `{"budget":null}`, false, http.StatusBadRequest},
		{"unknown role", "ghost", `{"budget":null}`, false, http.StatusNotFound},
		{"per-run limit on a role", "engineer", `{"budget":{"limit_usd":10,"per_run_limit_usd":1}}`, false, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := budgetTestController(&roles.RoleEntry{Role: "engineer"}, true)
			req := httptest.NewRequest(http.MethodPatch, "/roles/"+tc.role+"/budget", bytes.NewBufferString(tc.body))
			req.SetPathValue("role", tc.role)
			ctx := token.WithClaims(req.Context(), human)
			if tc.delegated {
				ctx = policy.WithDelegation(ctx, &policy.DelegationClaims{})
			}
			w := httptest.NewRecorder()
			c.handleUpdateRoleBudget(w, req.WithContext(ctx))
			if w.Code != tc.want {
				t.Errorf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body)
			}
		})
	}
}

type conflictingRoleRepo struct {
	oneRoleRepo
}

func (conflictingRoleRepo) Upsert(_ context.Context, _ *roles.RoleEntry, condition roles.WriteCondition) error {
	if condition.CreateOnly {
		return roles.ErrRoleExists
	}
	if condition.ExpectedID == "r1" && len(condition.ExpectedScopes) == 1 && condition.ExpectedScopes[0] == "old" {
		return roles.ErrRoleChanged
	}
	return roles.ErrRoleNotFound
}

func TestRoleWriteConditions(t *testing.T) {
	system := &token.PlatformClaims{Kora: token.KoraClaims{PrincipalType: token.PrincipalTypeSystem}}
	c := &Controller{svc: newDeclaredTestService(t, conflictingRoleRepo{}), logger: logging.NewLoggerWithOutput(io.Discard), registry: fakeRegistry{}}
	for _, tt := range []struct {
		condition string
		status    int
	}{
		{`"create_only":true`, http.StatusConflict},
		{`"expected_id":"r1","expected_scopes":["old"]`, http.StatusConflict},
		{`"expected_id":"r1"`, http.StatusBadRequest},
		{`"expected_description":"previous"`, http.StatusBadRequest},
		{`"expected_scopes":[]`, http.StatusBadRequest},
		{`"create_only":true,"expected_id":"r1","expected_scopes":[]`, http.StatusBadRequest},
	} {
		body := `{"tenant_id":"t1","role":"engineer","scopes":["agents:runs:read"],` + tt.condition + `}`
		req := httptest.NewRequest(http.MethodPut, "/roles", bytes.NewBufferString(body))
		w := httptest.NewRecorder()
		c.handleUpsertRole(w, req.WithContext(token.WithClaims(req.Context(), system)))
		if w.Code != tt.status {
			t.Errorf("%s: status %d, want %d (%s)", tt.condition, w.Code, tt.status, w.Body)
		}
	}
}
