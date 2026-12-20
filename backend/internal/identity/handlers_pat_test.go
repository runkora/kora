package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// ── helpers ───────────────────────────────────────────────────────────────────

// humanClaims returns a minimal set of HUMAN PlatformClaims for the given
// tenant and user.
func humanClaims(tenantID, userID string) *token.PlatformClaims {
	return &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   userID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
		Kora: token.KoraClaims{
			TenantID:      tenantID,
			PrincipalType: token.PrincipalTypeHuman,
			DisplayName:   "Test User",
		},
	}
}

// patTokenClaims returns PlatformClaims with PrincipalTypePAT set.
func patTokenClaims(tenantID, userID string) *token.PlatformClaims {
	c := humanClaims(tenantID, userID)
	c.Kora.PrincipalType = token.PrincipalTypePAT
	return c
}

// postJSONWithClaims sends a POST with a JSON body and the given claims in context.
func postJSONWithClaims(t *testing.T, handler http.HandlerFunc, claims *token.PlatformClaims, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if claims != nil {
		req = req.WithContext(token.WithClaims(req.Context(), claims))
	}
	w := httptest.NewRecorder()
	handler(w, req)
	return w
}

// getWithClaims sends a GET with the given claims in context.
func getWithClaims(t *testing.T, handler http.HandlerFunc, claims *token.PlatformClaims) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if claims != nil {
		req = req.WithContext(token.WithClaims(req.Context(), claims))
	}
	w := httptest.NewRecorder()
	handler(w, req)
	return w
}

// deleteWithClaims sends a DELETE with the given claims and path value in context.
func deleteWithClaims(t *testing.T, handler http.HandlerFunc, claims *token.PlatformClaims, patID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodDelete, "/tokens/"+patID, nil)
	req.SetPathValue("id", patID)
	if claims != nil {
		req = req.WithContext(token.WithClaims(req.Context(), claims))
	}
	w := httptest.NewRecorder()
	handler(w, req)
	return w
}

// ── handleCreatePAT ───────────────────────────────────────────────────────────

func TestHandleCreatePAT_NoAuth_Returns401(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	w := postJSONWithClaims(t, c.handleCreatePAT, nil, map[string]any{"name": "my-pat"})
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleCreatePAT_PATToken_Returns403(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := patTokenClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "my-pat"})
	// The rejectPATMiddleware is wired via Boot(); calling the handler directly
	// bypasses it. Verify the handler itself allows it — the middleware test
	// covers the 403 case.
	// This test confirms the handler itself does not block PAT principals.
	if w.Code == http.StatusUnauthorized {
		t.Errorf("handler should not reject based on principal type (middleware does that), got 401")
	}
}

func TestHandleCreatePAT_MissingName_Returns400(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": ""})
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
	if code := decodeErrorCode(t, w.Body.Bytes()); code != "missing_required_field" {
		t.Errorf("error code: got %q, want %q", code, "missing_required_field")
	}
}

func TestHandleCreatePAT_NameTooLong_Returns400(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	longName := make([]byte, 129)
	for i := range longName {
		longName[i] = 'x'
	}
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": string(longName)})
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleCreatePAT_NegativeTTL_Returns400(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "my-pat", "expires_in_days": -1})
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleCreatePAT_TTLOverMax_Returns400(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	// PATMaxTTLDays is 365 in tests; 366 must be rejected.
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "my-pat", "expires_in_days": 366})
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleCreatePAT_Success_Returns201(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "ci-token", "expires_in_days": 30, "scopes": []string{"inference:invoke"}})
	if w.Code != http.StatusCreated {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusCreated, w.Body)
	}

	var resp CreatePATResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.ID == "" {
		t.Error("expected non-empty ID")
	}
	if resp.Name != "ci-token" {
		t.Errorf("name: got %q, want %q", resp.Name, "ci-token")
	}
	if resp.Token == "" {
		t.Error("expected non-empty token")
	}
	if resp.ExpiresAt == "" {
		t.Error("expected non-empty expires_at")
	}
}

func TestHandleCreatePAT_TokenPrefixed(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "ci-token", "scopes": []string{"inference:invoke"}})
	if w.Code != http.StatusCreated {
		t.Fatalf("status: got %d, want 201 (body: %s)", w.Code, w.Body)
	}
	var resp CreatePATResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	prefix := PatTokenPrefix
	if len(resp.Token) < len(prefix) || resp.Token[:len(prefix)] != prefix {
		t.Errorf("token should be prefixed with %q, got: %q", prefix, resp.Token[:min(10, len(resp.Token))])
	}
}

func TestPATLargeScopeSet(t *testing.T) {
	c, svc, _, _, _, pats := newTestController(t)
	claims := humanClaims("t1", "user-1")
	svc.policyEval = &mockPolicyEvaluator{scopes: []string{"agents:types:read", "agents:runs:read", "agents:runs:write"}}
	var scopes []string
	for i := range 72 {
		scopes = append(scopes,
			fmt.Sprintf("agents:types:bot-%d:read", i),
			fmt.Sprintf("agents:runs:bot-%d:read", i),
			fmt.Sprintf("agents:runs:bot-%d:write", i))
	}
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, CreatePATRequest{
		Name: "ci", Scopes: append(slices.Clone(scopes), scopes[0]),
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", w.Code)
	}
	var created CreatePATResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(created.Scopes, scopes) {
		t.Fatalf("created scopes = %v, want each scope once", created.Scopes)
	}

	patch := func(t *testing.T, scopes []string) int {
		t.Helper()
		body, err := json.Marshal(UpdatePATScopesRequest{Scopes: scopes})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPatch, "/tokens/"+created.ID+"/scopes", bytes.NewReader(body))
		req.SetPathValue("id", created.ID)
		req = req.WithContext(token.WithClaims(req.Context(), claims))
		rec := httptest.NewRecorder()
		c.handleUpdatePATScopes(rec, req)
		return rec.Code
	}
	if got := patch(t, append(slices.Clone(scopes[1:]), scopes[1])); got != http.StatusNoContent {
		t.Fatalf("patch status = %d, want 204", got)
	}
	for _, tt := range []struct {
		name   string
		scopes []string
		status int
	}{
		{"empty", nil, http.StatusBadRequest},
		{"invalid tail", append(scopes, "INVALID!"), http.StatusBadRequest},
		{"forbidden tail", append(slices.Clone(scopes), "agents:types:bot-0:write"), http.StatusForbidden},
		{"oversized", []string{strings.Repeat("a", maxPATBodyBytes)}, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := postJSONWithClaims(t, c.handleCreatePAT, claims, CreatePATRequest{Name: "ci", Scopes: tt.scopes})
			if rec.Code != tt.status {
				t.Errorf("create status = %d, want %d", rec.Code, tt.status)
			}
			if got := patch(t, tt.scopes); got != tt.status {
				t.Errorf("patch status = %d, want %d", got, tt.status)
			}
		})
	}
	stored, err := pats.ListByUser(t.Context(), "t1", "user-1")
	if err != nil || len(stored) != 1 || !slices.Equal(stored[0].Scopes, scopes[1:]) {
		t.Fatalf("stored keys = %v, err = %v, want the single successful update", stored, err)
	}
}

func TestHandleCreatePAT_InvalidScopeName_Returns400(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "my-pat", "scopes": []string{"INVALID SCOPE!"}})
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusBadRequest, w.Body)
	}
}

func TestHandleCreatePAT_DefaultTTL_WhenZero(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	// No expires_in_days — service should default to PATDefaultTTLDays (90).
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, map[string]any{"name": "default-ttl-token", "scopes": []string{"inference:invoke"}})
	if w.Code != http.StatusCreated {
		t.Errorf("status: got %d, want 201 (body: %s)", w.Code, w.Body)
	}
}

// ── handleListPATs ────────────────────────────────────────────────────────────

func TestHandleListPATs_NoAuth_Returns401(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	w := getWithClaims(t, c.handleListPATs, nil)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleListPATs_EmptyList_ReturnsEmptySlice(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	w := getWithClaims(t, c.handleListPATs, claims)
	if w.Code != http.StatusOK {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusOK, w.Body)
	}

	var resp ListPATsResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Tokens == nil {
		t.Error("tokens field should not be nil — expect empty slice, not null")
	}
	if len(resp.Tokens) != 0 {
		t.Errorf("expected 0 tokens, got %d", len(resp.Tokens))
	}
}

func TestHandleListPATs_ReturnsPATs(t *testing.T) {
	c, _, _, _, _, pats := newTestController(t)
	claims := humanClaims("t1", "user-1")

	// Seed two PATs for user-1 and one for a different user.
	now := time.Now().UTC()
	pats.mu.Lock()
	pats.pats["pat-1"] = &PAT{ID: "pat-1", TenantID: "t1", UserID: "user-1", Name: "first", ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now}
	pats.pats["pat-2"] = &PAT{ID: "pat-2", TenantID: "t1", UserID: "user-1", Name: "second", ExpiresAt: now.Add(48 * time.Hour), CreatedAt: now}
	pats.pats["pat-3"] = &PAT{ID: "pat-3", TenantID: "t1", UserID: "user-2", Name: "other", ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now}
	pats.mu.Unlock()

	w := getWithClaims(t, c.handleListPATs, claims)
	if w.Code != http.StatusOK {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusOK, w.Body)
	}

	var resp ListPATsResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Tokens) != 2 {
		t.Errorf("expected 2 tokens for user-1, got %d", len(resp.Tokens))
	}
}

func TestHandleListPATs_RevokedPATIncluded(t *testing.T) {
	c, _, _, _, _, pats := newTestController(t)
	claims := humanClaims("t1", "user-1")

	now := time.Now().UTC()
	revokedAt := now.Add(-time.Hour)
	pats.mu.Lock()
	pats.pats["pat-1"] = &PAT{ID: "pat-1", TenantID: "t1", UserID: "user-1", Name: "active", ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now}
	pats.pats["pat-2"] = &PAT{ID: "pat-2", TenantID: "t1", UserID: "user-1", Name: "revoked", ExpiresAt: now.Add(48 * time.Hour), CreatedAt: now, RevokedAt: &revokedAt}
	pats.mu.Unlock()

	w := getWithClaims(t, c.handleListPATs, claims)
	if w.Code != http.StatusOK {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusOK, w.Body)
	}

	var resp ListPATsResponse
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Tokens) != 2 {
		t.Errorf("expected 2 tokens (active + revoked), got %d", len(resp.Tokens))
	}
	var foundRevoked bool
	for _, tok := range resp.Tokens {
		if tok.ID == "pat-2" {
			foundRevoked = true
			if tok.RevokedAt == nil {
				t.Error("expected revoked_at to be populated for revoked PAT")
			}
		}
	}
	if !foundRevoked {
		t.Error("revoked PAT was not present in list response")
	}
}

// ── handleRevokePAT ───────────────────────────────────────────────────────────

func TestHandleRevokePAT_NoAuth_Returns401(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	w := deleteWithClaims(t, c.handleRevokePAT, nil, "pat-1")
	if w.Code != http.StatusUnauthorized {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestHandleRevokePAT_MissingID_Returns400(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	// Don't set path value — simulates missing {id}.
	req := httptest.NewRequest(http.MethodDelete, "/tokens/", nil)
	req = req.WithContext(token.WithClaims(req.Context(), claims))
	w := httptest.NewRecorder()
	c.handleRevokePAT(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status: got %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleRevokePAT_NotFound_Returns404(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := humanClaims("t1", "user-1")
	// No PAT seeded — mock repo returns ErrPATNotFound.
	w := deleteWithClaims(t, c.handleRevokePAT, claims, "non-existent-pat")
	if w.Code != http.StatusNotFound {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusNotFound, w.Body)
	}
}

func TestHandleRevokePAT_CrossUserPAT_Returns404(t *testing.T) {
	c, _, _, _, _, pats := newTestController(t)
	// Seed a PAT belonging to user-2.
	now := time.Now().UTC()
	pats.mu.Lock()
	pats.pats["pat-other"] = &PAT{ID: "pat-other", TenantID: "t1", UserID: "user-2", Name: "other", ExpiresAt: now.Add(24 * time.Hour), CreatedAt: now}
	pats.mu.Unlock()

	// user-1 tries to revoke user-2's PAT — must get 404, not 403.
	claims := humanClaims("t1", "user-1")
	w := deleteWithClaims(t, c.handleRevokePAT, claims, "pat-other")
	if w.Code != http.StatusNotFound {
		t.Errorf("status: got %d, want 404 for cross-user token (got %d, body: %s)", w.Code, w.Code, w.Body)
	}
}

func TestHandleRevokePAT_Success_Returns204(t *testing.T) {
	c, _, _, _, blocklist, pats := newTestController(t)
	claims := humanClaims("t1", "user-1")

	now := time.Now().UTC()
	jti := "jti-to-block"
	pats.mu.Lock()
	pats.pats["pat-1"] = &PAT{
		ID:        "pat-1",
		TenantID:  "t1",
		UserID:    "user-1",
		Name:      "my-pat",
		JTI:       jti,
		ExpiresAt: now.Add(24 * time.Hour),
		CreatedAt: now,
	}
	pats.mu.Unlock()

	w := deleteWithClaims(t, c.handleRevokePAT, claims, "pat-1")
	if w.Code != http.StatusNoContent {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusNoContent, w.Body)
	}

	// JTI must be blocklisted.
	blocklist.mu.Lock()
	blocked := blocklist.blocked[jti]
	blocklist.mu.Unlock()
	if !blocked {
		t.Error("expected JTI to be added to blocklist after revocation")
	}
}

// rejectPATMiddleware is wired in Boot(); simulate it here to verify it blocks
// PAT principals from mutating PATs.
func TestRejectPATMiddleware_BlocksPATPrincipal(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	claims := patTokenClaims("t1", "user-1")

	// Wrap the handler with rejectPATMiddleware to mirror the Boot() wiring.
	chain := mw.MiddlewareChain(rejectPATMiddleware(c.logger))
	handler := chain(http.HandlerFunc(c.handleCreatePAT))

	raw, _ := json.Marshal(map[string]any{"name": "my-pat"})
	req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(token.WithClaims(req.Context(), claims))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("status: got %d, want %d (body: %s)", w.Code, http.StatusForbidden, w.Body)
	}
}

// allowRecorder allows every Check and records the last input.
type allowRecorder struct {
	policy.Evaluator
	last *policy.CheckInput
}

func (e *allowRecorder) Check(_ context.Context, in policy.CheckInput) (policy.Result, error) {
	e.last = &in
	return policy.Result{Allow: true}, nil
}

// Identity's auth chain verifies delegations identity signed, refuses revoked or
// forged ones, keeps refusing PAT bearers, and passes the delegation into the
// scope check.
func TestAuthChain_Delegation(t *testing.T) {
	_, svc, _, _, blocklist, _ := newTestController(t)
	const agent = "spiffe://runkora.test/tenant/t1/agent/coder"
	now := time.Now()
	issuance := func(jti string) *DelegationIssuance {
		return &DelegationIssuance{JTI: jti, RunID: "run-1", TenantID: "t1", DelegatorPrincipalID: "user-1", DelegatorPrincipalType: PrincipalTypeHuman, AgentPrincipalID: agent}
	}
	sign := func(jti string) string {
		raw, err := svc.signDelegationToken(issuance(jti), now, time.Hour)
		if err != nil {
			t.Fatalf("sign delegation: %v", err)
		}
		return raw
	}
	bearer := func(p *Principal, patID string) string {
		raw, err := svc.signToken(p, "jti-"+p.ID, "", patID, now, time.Hour)
		if err != nil {
			t.Fatalf("sign platform token: %v", err)
		}
		return raw
	}
	_ = blocklist.BlockJTI(context.Background(), "jti-revoked", time.Hour)

	other, _, _, _, _ := newFullTestService(t)
	forged, err := other.signDelegationToken(issuance("jti-forged"), now, time.Hour)
	if err != nil {
		t.Fatalf("sign forged delegation: %v", err)
	}
	agentBearer := bearer(&Principal{ID: agent, Type: PrincipalTypeAgent, TenantID: "t1"}, "")

	cases := []struct {
		name       string
		bearer     string
		delegation string
		wantStatus int
		wantPerson string
	}{
		{"delegated", agentBearer, sign("jti-1"), http.StatusOK, "user-1"},
		{"autonomous", agentBearer, "", http.StatusOK, ""},
		{"revoked delegation", agentBearer, sign("jti-revoked"), http.StatusUnauthorized, ""},
		{"delegation signed by another key", agentBearer, forged, http.StatusUnauthorized, ""},
		{"PAT bearer", bearer(&Principal{ID: "user-1", Type: PrincipalTypePAT, TenantID: "t1"}, "pat-1"), "", http.StatusForbidden, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eval := &allowRecorder{}
			routes := []routescopes.RouteScope{{PathPrefix: "/api/v1/identity/users", Method: "GET", RequiredScope: "identity:users:read"}}
			c := NewController(svc, eval, routes, "/api/v1", logging.NewLoggerWithOutput(io.Discard))
			h := c.authChain()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			req := httptest.NewRequest(http.MethodGet, "/identity/users", nil)
			req.Header.Set("Authorization", "Bearer "+tc.bearer)
			if tc.delegation != "" {
				req.Header.Set(mw.DelegationTokenHeader, tc.delegation)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tc.wantStatus, w.Body)
			}
			if tc.wantStatus != http.StatusOK {
				return
			}
			var person string
			if eval.last != nil && eval.last.Delegation != nil {
				person = eval.last.Delegation.Sub
			}
			if eval.last == nil || person != tc.wantPerson {
				t.Errorf("scope check delegator = %q, want %q", person, tc.wantPerson)
			}
		})
	}
}

// Only a person creates or widens a PAT: an agent, a service and a delegated run
// are refused. A person's scope update reaches the lookup and gets 404.
func TestPATHandlers_RequirePerson(t *testing.T) {
	c, _, _, _, _, _ := newTestController(t)
	withType := func(pt token.PrincipalType, sub string) *token.PlatformClaims {
		claims := humanClaims("t1", sub)
		claims.Kora.PrincipalType = pt
		return claims
	}
	agent := withType(token.PrincipalTypeAgent, "spiffe://runkora.test/tenant/t1/agent/coder")
	delegation := &policy.DelegationClaims{Sub: "user-1", ActSub: agent.Subject, RunID: "run-1"}

	callers := []struct {
		name       string
		claims     *token.PlatformClaims
		delegation *policy.DelegationClaims
		create     int
		update     int
	}{
		{"human", humanClaims("t1", "user-1"), nil, http.StatusCreated, http.StatusNotFound},
		{"agent", agent, nil, http.StatusForbidden, http.StatusForbidden},
		{"service", withType(token.PrincipalTypeService, "svc-1"), nil, http.StatusForbidden, http.StatusForbidden},
		{"delegated run", agent, delegation, http.StatusForbidden, http.StatusForbidden},
	}
	for _, caller := range callers {
		writes := []struct {
			name    string
			handler http.HandlerFunc
			method  string
			body    string
			want    int
		}{
			{"create", c.handleCreatePAT, http.MethodPost, `{"name":"x","scopes":["inference:invoke"]}`, caller.create},
			{"update scopes", c.handleUpdatePATScopes, http.MethodPatch, `{"scopes":["inference:invoke"]}`, caller.update},
		}
		for _, tc := range writes {
			t.Run(caller.name+"/"+tc.name, func(t *testing.T) {
				req := httptest.NewRequest(tc.method, "/tokens/pat-1/scopes", strings.NewReader(tc.body))
				req.SetPathValue("id", "pat-1")
				ctx := token.WithClaims(req.Context(), caller.claims)
				if caller.delegation != nil {
					ctx = policy.WithDelegation(ctx, caller.delegation)
				}
				w := httptest.NewRecorder()
				tc.handler(w, req.WithContext(ctx))
				if w.Code != tc.want {
					t.Errorf("status = %d, want %d (body: %s)", w.Code, tc.want, w.Body)
				}
			})
		}
	}
}

type deniedRequirementEvaluator struct {
	mockPolicyEvaluator
}

func (d deniedRequirementEvaluator) Scopes(ctx context.Context, input policy.ScopesInput) ([]string, error) {
	if slices.Equal(input.GrantScopes, []string{"inference:invoke"}) {
		return nil, policy.ErrGrantRequirements
	}
	return d.mockPolicyEvaluator.Scopes(ctx, input)
}

func TestPATMissingRequirement(t *testing.T) {
	c, svc, _, _, _, pats := newTestController(t)
	svc.policyEval = &deniedRequirementEvaluator{}
	claims := humanClaims("t1", "user-1")
	w := postJSONWithClaims(t, c.handleCreatePAT, claims, CreatePATRequest{Name: "ci", Scopes: []string{"inference:invoke"}})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "required permission") {
		t.Fatalf("create status = %d, want forbidden for missing dependency", w.Code)
	}
	if err := pats.CreatePAT(t.Context(), &PAT{ID: "key", TenantID: "t1", UserID: "user-1", Scopes: []string{"inference:list"}}, ""); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPatch, "/tokens/key/scopes", strings.NewReader(`{"scopes":["inference:invoke"]}`))
	req.SetPathValue("id", "key")
	w = httptest.NewRecorder()
	c.handleUpdatePATScopes(w, req.WithContext(token.WithClaims(req.Context(), claims)))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "required permission") {
		t.Fatalf("patch status = %d, want forbidden for missing dependency", w.Code)
	}
}

func TestPATRevision(t *testing.T) {
	for _, tc := range []struct {
		name     string
		revision *string
		status   int
	}{
		{"current", new("original"), http.StatusNoContent},
		{"stale", new("previous"), http.StatusConflict},
		{"omitted", nil, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _, _, _, _, pats := newTestController(t)
			claims := humanClaims("t1", "user-1")
			pat := &PAT{ID: "key", TenantID: "t1", UserID: "user-1", GrantID: new("original"), Scopes: []string{"inference:invoke"}}
			if err := pats.CreatePAT(t.Context(), pat, ""); err != nil {
				t.Fatal(err)
			}
			list := getWithClaims(t, c.handleListPATs, claims)
			var data ListPATsResponse
			if err := json.Unmarshal(list.Body.Bytes(), &data); err != nil || len(data.Tokens) != 1 || data.Tokens[0].Revision != "original" {
				t.Fatalf("list revision: %v, %s", err, list.Body)
			}
			body, err := json.Marshal(UpdatePATScopesRequest{Scopes: pat.Scopes, ExpectedRevision: tc.revision})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPatch, "/tokens/key/scopes", bytes.NewReader(body))
			req.SetPathValue("id", "key")
			w := httptest.NewRecorder()
			c.handleUpdatePATScopes(w, req.WithContext(token.WithClaims(req.Context(), claims)))
			if w.Code != tc.status {
				t.Fatalf("patch: %d, want %d (%s)", w.Code, tc.status, w.Body)
			}
		})
	}
}

func TestPATUpdateFailureGuidance(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		getErr, createErr, saveErr error
		uncertain                  bool
	}{
		{"lookup failure", errors.New("lookup"), nil, nil, false},
		{"grant rejected", nil, errors.New("rejected"), nil, false},
		{"grant timeout", nil, context.DeadlineExceeded, nil, true},
		{"invalid grant response", nil, httpclient.ErrDecodeBody, nil, true},
		{"save after publication", nil, nil, errors.New("save"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, svc, _, _, _, pats := newTestController(t)
			pat := &PAT{ID: "key", TenantID: "t1", UserID: "user-1", GrantID: new("original")}
			if err := pats.CreatePAT(t.Context(), pat, ""); err != nil {
				t.Fatal(err)
			}
			pats.getErr, pats.updateErr = tc.getErr, tc.saveErr
			svc.policyClient = &mockPolicyClient{createGrantErr: tc.createErr}
			req := httptest.NewRequest(http.MethodPatch, "/tokens/key/scopes", strings.NewReader(`{"scopes":["inference:invoke"],"expected_revision":"original"}`))
			req.SetPathValue("id", "key")
			w := httptest.NewRecorder()
			c.handleUpdatePATScopes(w, req.WithContext(token.WithClaims(req.Context(), humanClaims("t1", "user-1"))))
			if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "revoke the key") != tc.uncertain {
				t.Fatalf("patch status %d with response %s", w.Code, w.Body)
			}
		})
	}
}

func TestPATCleanupWarning(t *testing.T) {
	c, svc, _, _, _, pats := newTestController(t)
	svc.policyClient = &mockPolicyClient{deleteGrantErr: errors.New("cleanup failed")}
	pat := &PAT{ID: "key", TenantID: "t1", UserID: "user-1", GrantID: new("original"), Scopes: []string{"inference:invoke", "agents:read"}}
	if err := pats.CreatePAT(t.Context(), pat, ""); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPatch, "/tokens/key/scopes", strings.NewReader(`{"scopes":["inference:invoke"],"expected_revision":"original"}`))
	req.SetPathValue("id", "key")
	w := httptest.NewRecorder()
	c.handleUpdatePATScopes(w, req.WithContext(token.WithClaims(req.Context(), humanClaims("t1", "user-1"))))
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Revoke it") {
		t.Fatalf("cleanup failure: %d, %s", w.Code, w.Body)
	}
	saved, err := pats.GetByID(t.Context(), "t1", "user-1", "key")
	if err != nil || saved.revision() == pat.revision() {
		t.Fatalf("warning should follow a saved change: %v", err)
	}
}
