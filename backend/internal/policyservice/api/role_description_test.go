package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
)

type roleDescriptionRepo struct {
	oneRoleRepo
	condition *roles.WriteCondition
}

func (r *roleDescriptionRepo) Upsert(_ context.Context, _ *roles.RoleEntry, condition roles.WriteCondition) error {
	r.condition = &condition
	return nil
}

func TestRoleDescription(t *testing.T) {
	system := &token.PlatformClaims{Kora: token.KoraClaims{PrincipalType: token.PrincipalTypeSystem}}
	limit := strings.Repeat("🌱", maxRoleDescriptionLength)
	for _, tt := range []struct {
		name        string
		description *string
		want        string
		status      int
	}{
		{"omitted", nil, "", http.StatusOK},
		{"clear", new(""), "", http.StatusOK},
		{"trim", new(" \t Auditors \n"), "Auditors", http.StatusOK},
		{"unicode at limit", new(limit), limit, http.StatusOK},
		{"too long", new(limit + "a"), "", http.StatusBadRequest},
		{"trim BOM", new("\ufeffReview"), "Review", http.StatusOK},
		{"control prefix", new("\u0085Review"), "", http.StatusBadRequest},
		{"multiple lines", new("first\nsecond"), "", http.StatusBadRequest},
		{"line separator", new("first\u2028second"), "", http.StatusBadRequest},
		{"null character", new("a\x00b"), "", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &roleDescriptionRepo{}
			c := &Controller{svc: newDeclaredTestService(t, repo), logger: logging.NewLoggerWithOutput(io.Discard), registry: fakeRegistry{}}
			req := upsertRoleRequest{TenantID: "t1", Role: "reviewer", Scopes: []string{"agents:runs:read"}, Description: tt.description,
				WriteCondition: roles.WriteCondition{ExpectedID: "id", ExpectedScopes: []string{"agents:runs:read"}, ExpectedDescription: new("Original")}}
			body, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPut, "/roles", bytes.NewReader(body))
			w := httptest.NewRecorder()
			c.handleUpsertRole(w, r.WithContext(token.WithClaims(r.Context(), system)))
			if w.Code != tt.status {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if tt.status != http.StatusOK {
				if repo.condition != nil {
					t.Fatal("invalid description reached storage")
				}
				return
			}
			if repo.condition == nil || repo.condition.ExpectedDescription == nil || *repo.condition.ExpectedDescription != "Original" || repo.condition.PreserveDescription != (tt.description == nil) {
				t.Fatalf("write condition: %+v", repo.condition)
			}
			var got struct {
				Description *string `json:"description"`
			}
			if err = json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Description == nil || *got.Description != tt.want {
				t.Fatalf("unexpected role response %s: %v", w.Body, err)
			}
		})
	}
}

func TestRoleDescriptionAfterScopePurge(t *testing.T) {
	req := upsertRoleRequest{
		Role: "reviewer", Scopes: []string{}, Description: new("For reviewers"),
		WriteCondition: roles.WriteCondition{ExpectedID: "id", ExpectedScopes: []string{}, ExpectedDescription: new("")},
	}
	if err := validateRoleWrite(req); err != nil {
		t.Fatalf("keeping an empty role: %v", err)
	}
	req.ExpectedScopes = []string{"inference:list"}
	if validateRoleWrite(req) == nil {
		t.Fatal("allowed clearing the role's permissions")
	}
	req.WriteCondition = roles.WriteCondition{CreateOnly: true}
	if validateRoleWrite(req) == nil {
		t.Fatal("allowed creating an empty role")
	}
}
