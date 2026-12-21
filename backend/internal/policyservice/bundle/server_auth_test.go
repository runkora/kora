package bundle

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
)

const authRegistry = `version: v1
tenants:
  - {id: a, state: active, namespace: kora-tenant-a}
  - {id: b, state: active}
  - {id: acme, state: active, namespace: acme-prod}
`

const td = "spiffe://runkora.test"

func newAuthServer(t *testing.T, registryBody string) *Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	if registryBody != "" {
		if err := os.WriteFile(path, []byte(registryBody), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	compiler := NewCompiler(Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, routes.NewStore())
	for _, tid := range []string{"a", "acme"} {
		if _, err := compiler.Compile(tid, nil, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	return &Server{
		compiler: compiler,
		tenants:  declarative.NewRegistry(path),
		logger:   logging.NewLoggerWithOutput(io.Discard),
	}
}

func fetch(s *Server, tenant, xfcc, remote string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/bundles/"+tenant, nil)
	req.SetPathValue("tenant_id", tenant)
	req.RemoteAddr = remote
	if xfcc != "" {
		req.Header.Set("x-forwarded-client-cert", xfcc)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func uri(path string) string { return "By=spiffe://runkora.test/system/envoy;URI=" + td + path }

func TestServeHTTPBindsTenantCallerToItsTenant(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	const pod = "10.0.0.5:4000"
	tests := []struct {
		name, tenant, xfcc string
		want               int
	}{
		{"own tenant", "a", uri("/tenant/kora-tenant-a/agent/x"), 200},
		{"own tenant sandbox run", "a", uri("/tenant/kora-tenant-a/agent/x/sandbox/run-1"), 200},
		{"other tenant", "b", uri("/tenant/kora-tenant-a/agent/x"), 403},
		{"custom namespace own tenant", "acme", uri("/tenant/acme-prod/agent/x"), 200},
		{"custom namespace other tenant", "a", uri("/tenant/acme-prod/agent/x"), 403},
		{"unknown namespace", "a", uri("/tenant/nowhere/agent/x"), 403},
		{"another tenant's default namespace name", "acme", uri("/tenant/kora-tenant-acme/agent/x"), 403},
		{"service principal own tenant", "a", uri("/tenant/kora-tenant-a/service/svc"), 200},
		{"pool pod own tenant", "a", uri("/tenant/kora-tenant-a/pool/pool-abc12"), 200},
		{"pool pod other tenant", "b", uri("/tenant/kora-tenant-a/pool/pool-abc12"), 403},
		{"pool pod unknown namespace", "a", uri("/tenant/nowhere/pool/pool-abc12"), 403},
		{"pool pod trailing segment", "a", uri("/tenant/kora-tenant-a/pool/pool-abc12/extra"), 403},
		{"forged earlier pool element", "a", uri("/tenant/kora-tenant-a/pool/p") + "," + uri("/tenant/kora-tenant-b/pool/p"), 403},
		{"malformed xfcc", "a", "garbage", 403},
		{"no xfcc from pod", "a", "", 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := fetch(s, tc.tenant, tc.xfcc, pod)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == 403 && rec.Header().Get("Content-Type") == "application/vnd.openpolicyagent.bundle" {
				t.Error("403 response carried bundle content type")
			}
		})
	}
}

func TestServeHTTPAllowsSystemComponentsForAnyTenant(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	for _, c := range []string{"identity", "kora-agents", "skills-service", "inference-gateway", "tool-gateway", "kora-triggers", "egress-gateway"} {
		t.Run(c, func(t *testing.T) {
			for _, tenant := range []string{"a", "acme"} {
				if rec := fetch(s, tenant, uri("/system/"+c), "10.0.0.5:4000"); rec.Code != 200 {
					t.Errorf("%s reading %s: status %d", c, tenant, rec.Code)
				}
			}
		})
	}
}

func TestServeHTTPLoopback(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	for remote, want := range map[string]int{
		"127.0.0.1:1234": 200,
		"[::1]:1234":     200,
		"127.0.0.6:1234": 403,
		"10.0.0.5:1234":  403,
		"nonsense":       403,
	} {
		if rec := fetch(s, "a", "", remote); rec.Code != want {
			t.Errorf("remote %s: status %d, want %d", remote, rec.Code, want)
		}
	}
}

func TestServeHTTPUnloadedRegistryDeniesTenantCallers(t *testing.T) {
	s := newAuthServer(t, "")
	if rec := fetch(s, "a", uri("/tenant/kora-tenant-a/agent/x"), "10.0.0.5:1"); rec.Code != 403 {
		t.Errorf("tenant caller: status %d, want 403", rec.Code)
	}
	if rec := fetch(s, "a", uri("/system/identity"), "10.0.0.5:1"); rec.Code != 200 {
		t.Errorf("system caller: status %d, want 200", rec.Code)
	}
}

func TestServeHTTPForbiddenBodyDoesNotRevealBundle(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	xfcc := uri("/tenant/kora-tenant-b/agent/x")
	withBundle := fetch(s, "a", xfcc, "10.0.0.5:1")      // bundle exists
	withoutBundle := fetch(s, "zzz", xfcc, "10.0.0.5:1") // none compiled
	if withBundle.Code != 403 || withoutBundle.Code != 403 {
		t.Fatalf("statuses %d, %d, want 403", withBundle.Code, withoutBundle.Code)
	}
	if withBundle.Body.String() != withoutBundle.Body.String() {
		t.Errorf("403 bodies differ: %q vs %q", withBundle.Body, withoutBundle.Body)
	}
}

// TestServeHTTP_MissDoesNotKick covers a registered tenant with no bundle. The
// request gets 404 and does not ask the loop for a rebuild. A kick per request
// would turn one failing tenant into back-to-back rebuilds of every tenant.
func TestServeHTTP_MissDoesNotKick(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	s.kick = make(chan struct{}, 1)
	s.built.Store(true)

	rec := fetch(s, "b", "", "127.0.0.1:1234")

	if rec.Code != http.StatusNotFound || len(s.kick) != 0 {
		t.Errorf("status = %d, kicks = %d, want 404 and no kick", rec.Code, len(s.kick))
	}
}

func TestStandaloneGatewayBundleAuthorization(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	s.compiler.cfg.Standalone = true
	s.compiler.cfg.TrustDomain = "runkora.test"
	cached, err := s.compiler.CompileGateway([]string{"a"}, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	gateway := uri("/system/opa-gateway")
	agent := uri("/tenant/kora-tenant-a/agent/x")
	current := `"` + cached.Revision + `"`
	for _, tc := range []struct {
		name        string
		headers     []string
		ifNoneMatch string
		want        int
	}{
		{"gateway", []string{gateway}, "", http.StatusOK},
		{"gateway current", []string{gateway}, current, http.StatusNotModified},
		{"missing on loopback", nil, "", http.StatusForbidden},
		{"malformed", []string{"garbage"}, "", http.StatusForbidden},
		{"other trust domain", []string{"URI=spiffe://other.test/system/opa-gateway"}, "", http.StatusForbidden},
		{"other component", []string{uri("/system/ingress-gateway")}, "", http.StatusForbidden},
		{"extra suffix", []string{uri("/system/opa-gateway/extra")}, "", http.StatusForbidden},
		{"agent", []string{agent}, "", http.StatusForbidden},
		{"pool", []string{uri("/tenant/kora-tenant-a/pool/p")}, current, http.StatusForbidden},
		{"tenant service", []string{uri("/tenant/kora-tenant-a/service/opa-gateway")}, "*", http.StatusForbidden},
		{"untrusted earlier element", []string{gateway + "," + agent}, "", http.StatusForbidden},
		{"multiple headers", []string{gateway, agent}, "", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/policy/bundles/gateway", nil)
			r.RemoteAddr = "127.0.0.1:1234"
			for _, v := range tc.headers {
				r.Header.Add("X-Forwarded-Client-Cert", v)
			}
			r.Header.Set("If-None-Match", tc.ifNoneMatch)
			w := httptest.NewRecorder()
			s.ServeGatewayHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
			if tc.want == http.StatusForbidden && (w.Header().Get("ETag") != "" || w.Header().Get("Content-Type") == "application/vnd.openpolicyagent.bundle") {
				t.Fatal("denied response disclosed the gateway bundle or revision")
			}
		})
	}
}
