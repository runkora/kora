package identity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
)

// scopeGate allows a scope check when allow is set.
type scopeGate struct {
	policy.Evaluator
	allow bool
}

func (g *scopeGate) Check(context.Context, policy.CheckInput) (policy.Result, error) {
	return policy.Result{Allow: g.allow}, nil
}

func (g *scopeGate) TenantDenied(context.Context, string) (bool, error) { return false, nil }

// linkAPI serves the account link routes through their real chains.
type linkAPI struct {
	*linkHarness
	handler http.Handler
	gate    *scopeGate
	svc     *Service
}

func newLinkAPI(t *testing.T) *linkAPI {
	t.Helper()
	svc, _, _, _, _ := newFullTestService(t)
	logger := logging.NewLoggerWithOutput(io.Discard)
	a := &linkAPI{linkHarness: newLinkHarness(), gate: &scopeGate{allow: true}, svc: svc}
	routes := []routescopes.RouteScope{
		{PathPrefix: "/api/v1/identity/integration-links", Method: "*", RequiredScope: ""},
		{PathPrefix: "/api/v1/identity/integrations/", Method: "GET", RequiredScope: UsersReadScope},
		{PathPrefix: "/api/v1/identity/integration-link-counts", Method: "GET", RequiredScope: UsersReadScope},
	}
	base := NewController(svc, a.gate, routes, "/api/v1", logger)
	mux := api.NewMux(context.Background(), logger)
	mux.SetBasePath("/identity")
	NewLinkController(base, a.linkHarness.svc, logger).Boot(mux)
	a.handler = mux
	return a
}

// call sends one request as the principal and returns the status and the decoded body.
func (a *linkAPI) call(t *testing.T, p *Principal, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if p != nil {
		patID := ""
		if p.Type == PrincipalTypePAT {
			patID = "pat-1"
		}
		raw, err := a.svc.signToken(p, "jti-"+p.ID, "", patID, time.Now(), time.Hour)
		if err != nil {
			t.Fatalf("sign token: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+raw)
	}
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, req)
	var out map[string]any
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: body %q is not JSON: %v", method, path, w.Body, err)
		}
	}
	return w.Code, out
}

func person(id string) *Principal {
	return &Principal{ID: id, Type: PrincipalTypeHuman, TenantID: "t1", DisplayName: "Person " + id}
}

func component(name string) *Principal {
	return &Principal{ID: "spiffe://runkora.test/system/" + name, Type: PrincipalTypeSystem, DisplayName: name}
}

func TestLinkRoutes_LinkFlow(t *testing.T) {
	a := newLinkAPI(t)
	dana := person("usr-dana")

	status, body := a.call(t, dana, http.MethodPost, "/identity/integration-links/slack-engineering/start", `{"return_to":"/profile"}`)
	if status != http.StatusOK {
		t.Fatalf("start = %d %v", status, body)
	}
	authorize, _ := url.Parse(body["authorize_url"].(string))
	status, body = a.call(t, dana, http.MethodPost, "/identity/integration-links/callback", `{"code":"U1","state":"`+authorize.Query().Get("state")+`"}`)
	if status != http.StatusOK || body["state"] != "linked" || body["external_display_name"] != "name-U1" ||
		body["integration"] != "slack-engineering" || body["provider"] != "slack" || body["display_name"] != "Engineering" ||
		body["return_to"] != "/profile" || body["linked_at"] == nil {
		t.Fatalf("callback = %d %v", status, body)
	}

	status, body = a.call(t, dana, http.MethodGet, "/identity/integration-links", "")
	links, _ := body["links"].([]any)
	if status != http.StatusOK || len(links) != 2 {
		t.Fatalf("list = %d %v", status, body)
	}
	github, slack := links[0].(map[string]any), links[1].(map[string]any)
	if github["state"] != "none" || github["integration"] != "github-example-org" || slack["state"] != "linked" || slack["external_display_name"] != "name-U1" {
		t.Errorf("list = %v", links)
	}
	if _, has := github["linked_at"]; has {
		t.Errorf("an unlinked row carries linked_at: %v", github)
	}

	if status, _ = a.call(t, dana, http.MethodDelete, "/identity/integration-links/slack-engineering", ""); status != http.StatusNoContent {
		t.Errorf("unlink = %d", status)
	}
}

func TestLinkRoutes_Errors(t *testing.T) {
	a := newLinkAPI(t)
	dana := person("usr-dana")
	tests := []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"callback with no state", http.MethodPost, "/identity/integration-links/callback", `{"code":"x"}`, http.StatusBadRequest, api.ErrCodeMissingField},
		{"members with an unknown state filter", http.MethodGet, "/identity/integrations/slack-engineering/members?state=email", "", http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a bad page", http.MethodGet, "/identity/integrations/slack-engineering/members?page=0", "", http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a page over the bound", http.MethodGet, "/identity/integrations/slack-engineering/members?page=1000001", "", http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a long search", http.MethodGet, "/identity/integrations/slack-engineering/members?search=" + strings.Repeat("a", 201), "", http.StatusBadRequest, api.ErrCodeInvalidField},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, body := a.call(t, dana, tt.method, tt.path, tt.body)
			if status != tt.status || body["code"] != tt.code {
				t.Errorf("%s %s = %d %v, want %d %s", tt.method, tt.path, status, body, tt.status, tt.code)
			}
		})
	}
}

// Only a signed-in person reads or changes their links.
func TestLinkRoutes_SelfServiceNeedsAPerson(t *testing.T) {
	a := newLinkAPI(t)
	callers := map[string]*Principal{
		"an agent":             {ID: "spiffe://runkora.test/tenant/t1/agent/coder", Type: PrincipalTypeAgent, TenantID: "t1"},
		"a service":            {ID: "trigger-source:abc", Type: PrincipalTypeService, TenantID: "t1"},
		"a platform component": component("kora-triggers"),
	}
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/identity/integration-links", ""},
		{http.MethodPost, "/identity/integration-links/slack-engineering/start", `{}`},
		{http.MethodPost, "/identity/integration-links/callback", `{"code":"U1","state":"s"}`},
		{http.MethodDelete, "/identity/integration-links/slack-engineering", ""},
	}
	for name, p := range callers {
		for _, route := range routes {
			if status, body := a.call(t, p, route.method, route.path, route.body); status != http.StatusForbidden {
				t.Errorf("%s %s as %s = %d %v, want 403", route.method, route.path, name, status, body)
			}
		}
	}
	if status, _ := a.call(t, nil, http.MethodGet, "/identity/integration-links", ""); status != http.StatusUnauthorized {
		t.Errorf("GET /identity/integration-links with no token = %d, want 401", status)
	}
	if len(a.states) != 0 || len(a.store.rows) != 0 {
		t.Errorf("a refused caller stored a state or a row: %v %+v", a.states, a.store.rows)
	}
}

func TestLinkRoutes_Members(t *testing.T) {
	a := newLinkAPI(t)
	dana := person("usr-dana")

	status, body := a.call(t, dana, http.MethodGet, "/identity/integrations/slack-engineering/members?limit=500", "")
	members, _ := body["members"].([]any)
	if status != http.StatusOK || len(members) != 2 || body["total"] != float64(2) || body["linked"] != float64(1) ||
		body["page"] != float64(1) || body["limit"] != float64(maxUserProfileLimit) {
		t.Fatalf("members = %d %v", status, body)
	}
	linked, unlinked := members[0].(map[string]any), members[1].(map[string]any)
	if linked["method"] != "link" || linked["linked_at"] == nil {
		t.Errorf("linked member = %v", linked)
	}
	// A member with no account carries a null method and no account fields.
	if method, has := unlinked["method"]; !has || method != nil || unlinked["linked_at"] != nil || unlinked["external_display_name"] != nil {
		t.Errorf("unlinked member = %v", unlinked)
	}
}

// Each internal route admits one platform component and nobody else.
func TestLinkRoutes_InternalCallers(t *testing.T) {
	a := newLinkAPI(t)
	a.store.rows = []IntegrationLink{{Integration: "slack-engineering", IntegrationUID: "uid-sl", ExternalUserID: "U1", UserID: "usr-dana", Method: LinkMethodLink}}
	const (
		resolve = "/identity/internal/integration-links/resolve"
		sweep   = "/identity/internal/integration-links/sweep"
	)
	resolveBody := `{"tenant_id":"t1","integration":"slack-engineering","external_user_id":"U1"}`
	sweepBody := `{"tenant_id":"t1","integrations":[{"name":"slack-engineering","uid":"uid-sl"}]}`

	// The component name is the token's display name, and a person can choose theirs.
	namedLikeTriggers := &Principal{ID: "usr-x", Type: PrincipalTypeHuman, TenantID: "t1", DisplayName: "kora-triggers"}
	if status, _ := a.call(t, namedLikeTriggers, http.MethodPost, resolve, resolveBody); status != http.StatusForbidden {
		t.Errorf("resolve as a person named after the component = %d, want 403", status)
	}
	if status, _ := a.call(t, component("operator"), http.MethodPost, resolve, resolveBody); status != http.StatusForbidden {
		t.Errorf("resolve as the operator = %d, want 403", status)
	}
	if status, _ := a.call(t, component("kora-triggers"), http.MethodPost, sweep, sweepBody); status != http.StatusForbidden {
		t.Errorf("sweep as kora-triggers = %d, want 403", status)
	}
	if a.store.kept != nil {
		t.Errorf("a refused caller swept: %+v", a.store.kept)
	}

	status, body := a.call(t, component("kora-triggers"), http.MethodPost, resolve, resolveBody)
	if status != http.StatusOK || body["user_id"] != "usr-dana" || body["method"] != "link" || body["display_name"] != "Name of usr-dana" {
		t.Errorf("resolve = %d %v", status, body)
	}
	if status, _ = a.call(t, component("kora-triggers"), http.MethodPost, resolve, `{"tenant_id":"t1"}`); status != http.StatusBadRequest {
		t.Errorf("resolve with no sender = %d, want 400", status)
	}

	const objectKey = "/identity/internal/integration-links/object-key"
	objectKeyBody := `{"tenant_id":"t1","integration":"slack-engineering","object":"86136aa1-f5b1-482d-8d16-258b207118a3"}`
	if status, _ = a.call(t, component("operator"), http.MethodPost, objectKey, objectKeyBody); status != http.StatusForbidden {
		t.Errorf("object-key as the operator = %d, want 403", status)
	}
	if status, _ = a.call(t, namedLikeTriggers, http.MethodPost, objectKey, objectKeyBody); status != http.StatusForbidden {
		t.Errorf("object-key as a person named after the component = %d, want 403", status)
	}
	// Slack's reader reads no keys, so the answer is an empty key.
	if status, body = a.call(t, component("kora-triggers"), http.MethodPost, objectKey, objectKeyBody); status != http.StatusOK || body["key"] != "" {
		t.Errorf("object-key = %d %v", status, body)
	}
	for _, bad := range []string{`{"tenant_id":"t1","integration":"slack-engineering"}`, `{"tenant_id":"t1","integration":"slack-engineering","object":"../x"}`} {
		if status, _ = a.call(t, component("kora-triggers"), http.MethodPost, objectKey, bad); status != http.StatusBadRequest {
			t.Errorf("object-key with %s = %d, want 400", bad, status)
		}
	}

	status, body = a.call(t, component("operator"), http.MethodPost, sweep, sweepBody)
	if status != http.StatusOK || body["removed"] != float64(0) || len(a.store.kept) != 1 || a.store.kept[0].UID != "uid-sl" {
		t.Errorf("sweep = %d %v, kept %+v", status, body, a.store.kept)
	}
	// A body with no list is refused: it would remove every link of the tenant.
	for _, body := range []string{`{"integrations":[]}`, `{"tenant_id":"t1"}`} {
		if status, _ = a.call(t, component("operator"), http.MethodPost, sweep, body); status != http.StatusBadRequest {
			t.Errorf("sweep with %s = %d, want 400", body, status)
		}
	}
	if status, _ = a.call(t, component("operator"), http.MethodPost, sweep, `{"tenant_id":"t1","integrations":[]}`); status != http.StatusOK {
		t.Errorf("sweep of a tenant with no integrations = %d, want 200", status)
	}
}

// Each link error maps to its status and code.
func TestLinkError(t *testing.T) {
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{ErrIntegrationNotFound, http.StatusNotFound, api.ErrCodeResourceNotFound},
		{ErrLinkNotFound, http.StatusNotFound, api.ErrCodeResourceNotFound},
		{ErrLinkingNotSupported, http.StatusConflict, "linking_not_supported"},
		{ErrInvalidReturnTo, http.StatusBadRequest, api.ErrCodeInvalidField},
		{ErrInvalidLinkState, http.StatusBadRequest, "invalid_state"},
		{ErrLinkStateOtherUser, http.StatusForbidden, api.ErrCodeForbidden},
		{ErrAccountAlreadyLinked, http.StatusConflict, "account_already_linked"},
		{integrations.ErrSignInRefused, http.StatusBadGateway, "sign_in_failed"},
		{ErrSenderLookupFailed, http.StatusBadGateway, "sender_lookup_failed"},
		{ErrIntegrationSecretMissing, http.StatusServiceUnavailable, "linking_unavailable"},
		{io.ErrUnexpectedEOF, http.StatusInternalServerError, api.ErrCodeInternalError},
	} {
		if got := linkError(tt.err); got.StatusCode != tt.status || got.Code != tt.code {
			t.Errorf("linkError(%v) = %d %s, want %d %s", tt.err, got.StatusCode, got.Code, tt.status, tt.code)
		}
	}
}
