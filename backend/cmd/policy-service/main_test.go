package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
	platformmetrics "github.com/runkora/kora/backend/internal/platform/metrics"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token/tokentest"
	"github.com/runkora/kora/backend/internal/policygw"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// TestSelfRegisteredRoutesDeclareTheirScopes guards the two halves of the
// policy service's own registration against drifting apart: a route whose
// required scope is not in the published vocabulary compiles into the bundle
// with nothing able to satisfy it.
func TestSelfRegisteredRoutesDeclareTheirScopes(t *testing.T) {
	declared := make(map[string]struct{})
	for _, s := range selfRegisteredScopes() {
		declared[s.Scope] = struct{}{}
	}

	routeScopes := selfRegisteredRoutes()
	if len(routeScopes) == 0 {
		t.Fatal("the policy service registers no routes for itself")
	}
	for _, r := range routeScopes {
		if r.RequiredScope == "" {
			t.Errorf("route %s %s has no required scope", r.Method, r.PathPrefix)
			continue
		}
		if _, ok := declared[r.RequiredScope]; !ok {
			t.Errorf("route %s %s requires undeclared scope %q", r.Method, r.PathPrefix, r.RequiredScope)
		}
	}
}

// TestPolicyServiceRoutesCoverTheRegisteredTable keeps the locally enforced
// route table (ScopeEnforcementMiddleware) a superset of the table registered
// with the route store, with identical scopes for the shared entries. The two
// enforcement layers disagreeing is how a route ends up guarded in one place
// and open in the other.
func TestPolicyServiceRoutesCoverTheRegisteredTable(t *testing.T) {
	local := make(map[string]string)
	for _, r := range policyServiceRoutes() {
		local[r.Method+" "+r.PathPrefix] = r.RequiredScope
	}

	for _, r := range selfRegisteredRoutes() {
		key := r.Method + " " + r.PathPrefix
		got, ok := local[key]
		if !ok {
			t.Errorf("registered route %q is absent from the local enforcement table", key)
			continue
		}
		if got != r.RequiredScope {
			t.Errorf("route %q: registered scope %q, locally enforced scope %q", key, r.RequiredScope, got)
		}
	}
}

func TestNotTimerPoll_LeavesTimerPollsUntraced(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	chain := mw.MiddlewareChain(mw.TracingMiddleware(notTimerPoll("/api/v1")))
	handler := chain(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))

	tests := []struct {
		method, path string
		wantSpans    int
	}{
		{http.MethodGet, "/api/v1/policy/bundles/tenant-1", 0},
		{http.MethodGet, "/api/v1/policy/bundles/gateway", 0},
		{http.MethodGet, "/api/v1/policy/grants", 1},
		{http.MethodPost, "/api/v1/policy/bundles/tenant-1", 1},
		{http.MethodPost, "/api/v1/policy/routes/register", 0},
		{http.MethodGet, "/api/v1/policy/routes", 1},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			before := len(recorder.Ended())
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tt.method, tt.path, nil))
			if got := len(recorder.Ended()) - before; got != tt.wantSpans {
				t.Errorf("spans = %d, want %d", got, tt.wantSpans)
			}
		})
	}

	t.Run("a poll with a sampled parent stays traced", func(t *testing.T) {
		otel.SetTextMapPropagator(propagation.TraceContext{})
		parentCtx, parent := provider.Tracer("caller").Start(context.Background(), "evaluate")
		defer parent.End()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/policy/bundles/tenant-1", nil)
		otel.GetTextMapPropagator().Inject(parentCtx, propagation.HeaderCarrier(req.Header))

		before := len(recorder.Ended())
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if got := len(recorder.Ended()) - before; got != 1 {
			t.Errorf("spans = %d, want 1", got)
		}
	})
}

func TestNotTimerPoll_UsesTheListenersBasePath(t *testing.T) {
	filter := notTimerPoll("/v1")
	if filter(httptest.NewRequest(http.MethodGet, "/v1/policy/bundles/tenant-1", nil)) {
		t.Error("a bundle poll under the gateway base path is traced")
	}
	if !filter(httptest.NewRequest(http.MethodGet, "/v1/policy/check", nil)) {
		t.Error("a check under the gateway base path is untraced")
	}
}

func TestRun_FailsWhenAListenerCannotBind(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()

	healthy := &http.Server{Addr: "127.0.0.1:0", Handler: http.NewServeMux()}
	blocked := &http.Server{Addr: taken.Addr().String(), Handler: http.NewServeMux()}

	done := make(chan error, 1)
	go func() {
		done <- run(context.Background(), logging.NewLogger(), &platformmetrics.Bootstrap{}, healthy, blocked)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("run returned nil although a listener could not bind")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run kept serving although a listener could not bind")
	}
}

// allowAll is a policy evaluator stub that allows every check.
type allowAll struct{ policy.Evaluator }

func (allowAll) Check(context.Context, policy.CheckInput) (policy.Result, error) {
	return policy.Result{Allow: true}, nil
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

// TestGatewayServer_ServesCheckOnTheSecondPort starts the API server and the
// gateway server through run, as realMain does, and checks that the check route
// answers on the gateway port under its base path and not on the API port.
func TestGatewayServer_ServesCheckOnTheSecondPort(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	logger := logging.NewLogger()
	metrics := &platformmetrics.Bootstrap{}
	signer := tokentest.NewSigner(t)

	apiPort, gwPort := freePort(t), freePort(t)
	apiServer := initServer(ctx, logger, metrics, apiPort, "/api/v1")
	gwServer := initGatewayServer(ctx, logger, metrics, gwPort, "/v1", allowAll{}, signer.Verifier, tokentest.Blocklist{})

	done := make(chan error, 1)
	go func() { done <- run(ctx, logger, metrics, apiServer, gwServer) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("run did not stop after cancel")
		}
	}()

	body, err := json.Marshal(policygw.CheckRequest{
		Token:    signer.Agent(t, "spiffe://runkora.test/tenant/acme/agent/coder", "acme"),
		Resource: policygw.CheckResource{Type: "agents", PathSegments: []string{"types"}},
		Action:   "read",
	})
	if err != nil {
		t.Fatal(err)
	}
	post := func(url string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return -1
		}
		defer func() { _ = resp.Body.Close() }()
		return resp.StatusCode
	}

	gwURL := fmt.Sprintf("http://127.0.0.1:%d/v1/policy/check", gwPort)
	var got int
	deadline := time.Now().Add(10 * time.Second)
	for got = post(gwURL); got == -1 && time.Now().Before(deadline); got = post(gwURL) {
		time.Sleep(50 * time.Millisecond)
	}
	if got != http.StatusOK {
		t.Fatalf("check on the gateway port = %d, want 200", got)
	}
	apiURL := fmt.Sprintf("http://127.0.0.1:%d/api/v1/policy/check", apiPort)
	deadline = time.Now().Add(10 * time.Second)
	for got = post(apiURL); got == -1 && time.Now().Before(deadline); got = post(apiURL) {
		time.Sleep(50 * time.Millisecond)
	}
	if got == -1 {
		t.Fatal("API port never accepted connections")
	}
	if got == http.StatusOK {
		t.Errorf("check on the API port = %d, want it not served", got)
	}
}
