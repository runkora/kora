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
	dana, kim := person("usr-dana"), person("usr-kim")

	status, body := a.call(t, dana, http.MethodPost, "/identity/integration-links/slack-engineering/start", `{"return_to":"/profile"}`)
	if status != http.StatusOK {
		t.Fatalf("start = %d %v", status, body)
	}
	authorize, _ := url.Parse(body["authorize_url"].(string))
	state := authorize.Query().Get("state")

	// Another person who gets hold of the state cannot complete the link.
	status, body = a.call(t, kim, http.MethodPost, "/identity/integration-links/callback", `{"code":"U1","state":"`+state+`"}`)
	if status != http.StatusForbidden || len(a.store.rows) != 0 {
		t.Fatalf("callback with another person's state = %d %v, rows %+v", status, body, a.store.rows)
	}
	// The refused callback used the state up.
	status, body = a.call(t, dana, http.MethodPost, "/identity/integration-links/callback", `{"code":"U1","state":"`+state+`"}`)
	if status != http.StatusBadRequest || body["code"] != "invalid_state" {
		t.Fatalf("callback with a used state = %d %v", status, body)
	}

	link := func(p *Principal, account string) (int, map[string]any) {
		_, started := a.call(t, p, http.MethodPost, "/identity/integration-links/slack-engineering/start", `{}`)
		u, _ := url.Parse(started["authorize_url"].(string))
		return a.call(t, p, http.MethodPost, "/identity/integration-links/callback", `{"code":"`+account+`","state":"`+u.Query().Get("state")+`"}`)
	}
	status, body = link(dana, "U1")
	if status != http.StatusOK || body["state"] != "linked" || body["external_display_name"] != "name-U1" ||
		body["integration"] != "slack-engineering" || body["provider"] != "slack" || body["display_name"] != "Engineering" ||
		body["return_to"] != "/profile" || body["linked_at"] == nil {
		t.Fatalf("callback = %d %v", status, body)
	}
	if status, body = link(kim, "U1"); status != http.StatusConflict || body["code"] != "account_already_linked" {
		t.Errorf("link of a held account = %d %v", status, body)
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
	if status, _ = a.call(t, dana, http.MethodDelete, "/identity/integration-links/slack-engineering", ""); status != http.StatusNotFound {
		t.Errorf("second unlink = %d, want 404", status)
	}
}

func TestLinkRoutes_Errors(t *testing.T) {
	a := newLinkAPI(t)
	dana := person("usr-dana")
	tests := []struct {
		name, method, path, body string
		arrange                  func()
		status                   int
		code                     string
	}{
		{"start on an unknown integration", http.MethodPost, "/identity/integration-links/missing/start", `{}`, nil, http.StatusNotFound, api.ErrCodeResourceNotFound},
		{"start with linking off", http.MethodPost, "/identity/integration-links/no-linking/start", `{}`, nil, http.StatusConflict, "linking_not_supported"},
		{"start with an absolute return_to", http.MethodPost, "/identity/integration-links/slack-engineering/start", `{"return_to":"https://evil.example"}`, nil, http.StatusBadRequest, api.ErrCodeInvalidField},
		{"callback with no state", http.MethodPost, "/identity/integration-links/callback", `{"code":"x"}`, nil, http.StatusBadRequest, api.ErrCodeMissingField},
		{"callback with an unknown state", http.MethodPost, "/identity/integration-links/callback", `{"code":"x","state":"y"}`, nil, http.StatusBadRequest, "invalid_state"},
		{"callback the outside system refuses", http.MethodPost, "/identity/integration-links/callback", `{"code":"x","state":"held"}`, func() {
			a.states["held"] = LinkState{TenantID: "t1", UserID: "usr-dana", Integration: "slack-engineering", IntegrationUID: "uid-sl"}
			a.slack.refuse = true
		}, http.StatusBadGateway, "sign_in_failed"},
		{"members of an unknown integration", http.MethodGet, "/identity/integrations/missing/members", "", nil, http.StatusNotFound, api.ErrCodeResourceNotFound},
		{"members with an unknown state filter", http.MethodGet, "/identity/integrations/slack-engineering/members?state=email", "", nil, http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a bad page", http.MethodGet, "/identity/integrations/slack-engineering/members?page=0", "", nil, http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a page that overflows the offset", http.MethodGet, "/identity/integrations/slack-engineering/members?page=9223372036854775807&limit=100", "", nil, http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a page over the bound", http.MethodGet, "/identity/integrations/slack-engineering/members?page=1000001", "", nil, http.StatusBadRequest, api.ErrCodeInvalidField},
		{"members with a long search", http.MethodGet, "/identity/integrations/slack-engineering/members?search=" + strings.Repeat("a", 201), "", nil, http.StatusBadRequest, api.ErrCodeInvalidField},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.arrange != nil {
				tt.arrange()
			}
			status, body := a.call(t, dana, tt.method, tt.path, tt.body)
			if status != tt.status || body["code"] != tt.code {
				t.Errorf("%s %s = %d %v, want %d %s", tt.method, tt.path, status, body, tt.status, tt.code)
			}
			// The outside system's answer and the client secret stay out of the body.
			if raw, _ := json.Marshal(body); strings.Contains(string(raw), "secret") {
				t.Errorf("error body mentions a secret: %s", raw)
			}
		})
	}
}

// Only a signed-in person reads or changes their links.
func TestLinkRoutes_SelfServiceNeedsAPerson(t *testing.T) {
	a := newLinkAPI(t)
	agent := &Principal{ID: "spiffe://runkora.test/tenant/t1/agent/coder", Type: PrincipalTypeAgent, TenantID: "t1"}
	service := &Principal{ID: "trigger-source:abc", Type: PrincipalTypeService, TenantID: "t1"}
	pat := &Principal{ID: "usr-dana", Type: PrincipalTypePAT, TenantID: "t1"}
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/identity/integration-links", ""},
		{http.MethodPost, "/identity/integration-links/slack-engineering/start", `{}`},
		{http.MethodPost, "/identity/integration-links/callback", `{"code":"U1","state":"s"}`},
		{http.MethodDelete, "/identity/integration-links/slack-engineering", ""},
	}
	for _, route := range routes {
		for name, tc := range map[string]struct {
			p    *Principal
			want int
		}{
			"no token": {nil, http.StatusUnauthorized}, "agent": {agent, http.StatusForbidden}, "service": {service, http.StatusForbidden},
			"personal access token": {pat, http.StatusForbidden}, "platform component": {component("kora-triggers"), http.StatusForbidden},
		} {
			if status, body := a.call(t, tc.p, route.method, route.path, route.body); status != tc.want {
				t.Errorf("%s %s as %s = %d %v, want %d", route.method, route.path, name, status, body, tc.want)
			}
		}
	}
	if len(a.states) != 0 || len(a.store.rows) != 0 {
		t.Errorf("a refused caller stored a state or a row: %v %+v", a.states, a.store.rows)
	}
}

func TestLinkRoutes_MembersAndCountsNeedTheUsersScope(t *testing.T) {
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

	status, body = a.call(t, dana, http.MethodGet, "/identity/integration-link-counts", "")
	if status != http.StatusOK || body["members"] != float64(2) || body["linked"].(map[string]any)["slack-engineering"] != float64(1) {
		t.Errorf("counts = %d %v", status, body)
	}

	a.gate.allow = false
	for _, path := range []string{"/identity/integrations/slack-engineering/members", "/identity/integration-link-counts"} {
		if status, body := a.call(t, dana, http.MethodGet, path, ""); status != http.StatusForbidden {
			t.Errorf("GET %s without %s = %d %v, want 403", path, UsersReadScope, status, body)
		}
	}
	// A person's own links need no scope.
	if status, _ := a.call(t, dana, http.MethodGet, "/identity/integration-links", ""); status != http.StatusOK {
		t.Errorf("GET /identity/integration-links without a scope = %d, want 200", status)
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

	for name, p := range map[string]*Principal{
		"no token": nil, "a person": person("usr-dana"), "an agent": {ID: "agent", Type: PrincipalTypeAgent, TenantID: "t1"},
		"another component": component("kora-agents"),
		// The component name is the token's display name, and a person can choose theirs.
		"a person named after the component": {ID: "usr-x", Type: PrincipalTypeHuman, TenantID: "t1", DisplayName: "kora-triggers"},
	} {
		for _, route := range []struct{ path, body string }{{resolve, resolveBody}, {sweep, sweepBody}} {
			status, body := a.call(t, p, http.MethodPost, route.path, route.body)
			if status != http.StatusUnauthorized && status != http.StatusForbidden {
				t.Errorf("POST %s as %s = %d %v, want 401 or 403", route.path, name, status, body)
			}
		}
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
	status, body = a.call(t, component("kora-triggers"), http.MethodPost, resolve, `{"tenant_id":"t1","integration":"missing","external_user_id":"U1"}`)
	if status != http.StatusOK || len(body) != 1 || body["method"] != "none" {
		t.Errorf("resolve in an unknown integration = %d %v, want only method none", status, body)
	}
	if status, _ = a.call(t, component("kora-triggers"), http.MethodPost, resolve, `{"tenant_id":"t1"}`); status != http.StatusBadRequest {
		t.Errorf("resolve with no sender = %d, want 400", status)
	}

	status, body = a.call(t, component("operator"), http.MethodPost, sweep, sweepBody)
	if status != http.StatusOK || body["removed"] != float64(0) || len(a.store.kept) != 1 || a.store.kept[0].UID != "uid-sl" {
		t.Errorf("sweep = %d %v, kept %+v", status, body, a.store.kept)
	}
	// A body with no list is refused: it would remove every link of the tenant.
	for _, body := range []string{`{"integrations":[]}`, `{"tenant_id":"t1"}`, `{"tenant_id":"t1","integrations":null}`} {
		if status, _ = a.call(t, component("operator"), http.MethodPost, sweep, body); status != http.StatusBadRequest {
			t.Errorf("sweep with %s = %d, want 400", body, status)
		}
	}
	if status, _ = a.call(t, component("operator"), http.MethodPost, sweep, `{"tenant_id":"t1","integrations":[]}`); status != http.StatusOK {
		t.Errorf("sweep of a tenant with no integrations = %d, want 200", status)
	}
}

func TestLinkError_HidesTheCause(t *testing.T) {
	apiErr := linkError(integrations.ErrSignInRefused)
	if apiErr.StatusCode != http.StatusBadGateway || apiErr.Code != "sign_in_failed" {
		t.Errorf("linkError(ErrSignInRefused) = %+v", apiErr)
	}
	if got := linkError(ErrIntegrationSecretMissing); got.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("linkError(ErrIntegrationSecretMissing) = %+v", got)
	}
	if got := linkError(io.ErrUnexpectedEOF); got.StatusCode != http.StatusInternalServerError {
		t.Errorf("linkError of an unknown error = %+v", got)
	}
}
