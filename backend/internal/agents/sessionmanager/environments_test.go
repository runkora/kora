package sessionmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// A 409 from kora-agents is a refused environment choice that carries its message.
func TestHTTPNotifier_EnvironmentRejected(t *testing.T) {
	var gotQuery, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":"conflict","message":"environment is not attached to this agent: \"rust\""}`))
	}))
	defer srv.Close()
	n := NewHTTPNotifier(srv.URL, logging.NewLoggerWithOutput(io.Discard))

	_, err := n.ProvisionSandbox(context.Background(), "run-1", "rust", false)
	if !errors.Is(err, ErrEnvironmentRejected) || !strings.Contains(err.Error(), "not attached") {
		t.Fatalf("err = %v, want ErrEnvironmentRejected with the message", err)
	}
	if gotQuery != "" || gotBody != `{"environment":"rust","replace":false}` {
		t.Errorf("query %q body %s, want no query and the environment in the body", gotQuery, gotBody)
	}

	_, err = n.ProvisionSandbox(context.Background(), "run-1", "node", true)
	if !errors.Is(err, ErrEnvironmentRejected) {
		t.Fatalf("replace err = %v, want ErrEnvironmentRejected", err)
	}
	if gotBody != `{"environment":"node","replace":true}` {
		t.Errorf("replace body = %s", gotBody)
	}
}

// A 503 marked sandbox_unschedulable carries the scheduler's reason.
func TestHTTPNotifier_SandboxUnschedulable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"sandbox_unschedulable","message":"0/3 nodes are available: 3 Insufficient cpu."}`))
	}))
	defer srv.Close()
	n := NewHTTPNotifier(srv.URL, logging.NewLoggerWithOutput(io.Discard))

	_, err := n.ProvisionSandbox(context.Background(), "run-1", "", false)
	if !errors.Is(err, ErrSandboxUnschedulable) || unschedulableReason(err) != "0/3 nodes are available: 3 Insufficient cpu." {
		t.Fatalf("err = %v, reason %q, want ErrSandboxUnschedulable with the scheduler's reason", err, unschedulableReason(err))
	}
}

// envNotifier refuses every provision and answers a replacement with a sandbox at a dead address.
type envNotifier struct {
	NoopNotifier
	mu          sync.Mutex
	calls       int
	replaced    string
	runErrors   int
	environment string
	// replaceCtxErr is the replacement context's error when the call began.
	replaceCtxErr error
}

func (n *envNotifier) ProvisionSandbox(ctx context.Context, _ string, env string, replace bool) (Sandbox, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if replace {
		n.replaced = env
		n.replaceCtxErr = ctx.Err()
		return Sandbox{Endpoint: "127.0.0.1:1", ExecToken: "tok-new"}, nil
	}
	n.calls++
	n.environment = env
	return Sandbox{}, fmt.Errorf("%w: not attached", ErrEnvironmentRejected)
}

func (n *envNotifier) Notify(_ context.Context, _ string, ev Event) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if ev.Type == EventTypeRunError {
		n.runErrors++
	}
	return nil
}

// A refused choice is not retried and does not lose the sandbox.
func TestProvisionSandbox_RefusedEnvironmentIsNotALoss(t *testing.T) {
	n := &envNotifier{}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")

	_, err := reg.ProvisionSandbox(context.Background(), "run-1", "rust", false)
	if !errors.Is(err, ErrEnvironmentRejected) {
		t.Fatalf("err = %v, want ErrEnvironmentRejected", err)
	}
	if n.calls != 1 || n.environment != "rust" {
		t.Errorf("calls = %d with %q, want one call naming rust", n.calls, n.environment)
	}
	if n.runErrors != 0 || reg.sessions["run-1"].sandboxLost.Load() {
		t.Error("a refused environment marked the sandbox lost")
	}
}

// A replacement writes the new sandbox's descriptor for kora-shell.
func TestReplaceEnvironment_WritesDescriptor(t *testing.T) {
	n := &envNotifier{}
	reg, ws := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")
	if err := os.MkdirAll(filepath.Join(ws, "run-1"), 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := reg.ProvisionSandbox(context.Background(), "run-1", "node", true); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if n.replaced != "node" {
		t.Errorf("replaced into %q, want node", n.replaced)
	}
	token, err := os.ReadFile(filepath.Join(ws, "run-1", ".sandbox-exec", "exec-token"))
	if err != nil || string(token) != "tok-new" {
		t.Errorf("exec token = %q (%v), want the new sandbox's", token, err)
	}
}

// The provision route takes the environment from the body. An empty body keeps
// the current one.
func TestHandleProvisionSandbox_PassesEnvironment(t *testing.T) {
	n := &envNotifier{}
	c, ws := sandboxTestController(t)
	c.registry.notifier = n
	setGuardrails(c.registry, fastGuardrails())
	hostSession(c.registry, "run-1")
	tok, err := mintRunToken(ws, "run-1")
	if err != nil {
		t.Fatal(err)
	}

	for body, want := range map[string]string{`{"environment":"go"}`: "go", "{}": ""} {
		req := httptest.NewRequest(http.MethodPost, "/internal/session/run-1/provision-sandbox", strings.NewReader(body))
		req.SetPathValue("runID", "run-1")
		req.Header.Set(runTokenHeader, tok)
		w := httptest.NewRecorder()
		c.handleProvisionSandbox(w, req)
		if w.Code != http.StatusConflict || n.environment != want {
			t.Errorf("body %q: status %d, environment %q; want 409 and %q", body, w.Code, n.environment, want)
		}
		var apiErr struct{ Message string }
		_ = json.Unmarshal(w.Body.Bytes(), &apiErr)
		if apiErr.Message != "not attached" {
			t.Errorf("message = %q, want kora-agents' message alone", apiErr.Message)
		}
	}
}

// A non-JSON 409 and a 500 both keep the status and body in the error.
func TestHTTPNotifier_SandboxCallErrorBody(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{{http.StatusConflict, "plain conflict"}, {http.StatusInternalServerError, "boom"}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		n := NewHTTPNotifier(srv.URL, logging.NewLoggerWithOutput(io.Discard))
		_, err := n.ProvisionSandbox(context.Background(), "run-1", "", false)
		srv.Close()
		if errors.Is(err, ErrEnvironmentRejected) || err == nil || !strings.Contains(err.Error(), tc.body) || !strings.Contains(err.Error(), fmt.Sprint(tc.status)) {
			t.Errorf("status %d: err = %v, want the status and body", tc.status, err)
		}
	}
}

// A replacement outlives the agent's request like a provision does.
func TestReplaceEnvironment_OutlivesTheRequest(t *testing.T) {
	n := &envNotifier{}
	reg, _ := newTestRegistry(t, n)
	hostSession(reg, "run-1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = reg.ProvisionSandbox(ctx, "run-1", "node", true)
	if n.replaceCtxErr != nil {
		t.Errorf("replacement ran on the cancelled request context: %v", n.replaceCtxErr)
	}
}

// A replacement shares the provision retries and the sandbox-lost handling.
func TestReplaceEnvironment_RetriesThenLosesTheSandbox(t *testing.T) {
	n := &failingNotifier{failures: 100}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")

	_, err := reg.ProvisionSandbox(context.Background(), "run-1", "node", true)
	if !errors.Is(err, ErrSandboxLost) {
		t.Fatalf("err = %v, want ErrSandboxLost", err)
	}
	if n.calls != fastGuardrails().SandboxProvisionAttempts {
		t.Errorf("calls = %d, want %d attempts", n.calls, fastGuardrails().SandboxProvisionAttempts)
	}
}

// A 503 marked sandbox_not_ready carries the pod's state.
func TestHTTPNotifier_SandboxNotReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":"sandbox_not_ready","message":"phase Pending; container istio-init waiting: PodInitializing "}`))
	}))
	defer srv.Close()
	n := NewHTTPNotifier(srv.URL, logging.NewLoggerWithOutput(io.Discard))

	_, err := n.ProvisionSandbox(context.Background(), "run-1", "", false)
	if !errors.Is(err, ErrSandboxNotReady) || !strings.Contains(notReadyDetail(err), "PodInitializing") {
		t.Fatalf("err = %v, detail %q, want ErrSandboxNotReady with the pod's state", err, notReadyDetail(err))
	}
}

// A LIMIT_EXCEEDED refusal from kora-agents is a terminal ErrSandboxLimit that carries its message.
func TestHTTPNotifier_SandboxLimitExceeded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"LIMIT_EXCEEDED","message":"the tenant limit of 3 concurrent sandboxes is reached","details":{"limit":"concurrent_sandboxes","max":3,"current":3}}`))
	}))
	defer srv.Close()
	n := NewHTTPNotifier(srv.URL, logging.NewLoggerWithOutput(io.Discard))

	_, err := n.ProvisionSandbox(context.Background(), "run-1", "", false)
	if !errors.Is(err, ErrSandboxLimit) || !strings.Contains(err.Error(), "3 concurrent sandboxes") {
		t.Fatalf("err = %v, want ErrSandboxLimit with the message", err)
	}
	if errors.Is(err, ErrEnvironmentRejected) {
		t.Error("a limit refusal is not a refused environment")
	}
}

// A 403 without the limit code is not a limit refusal.
func TestHTTPNotifier_ForbiddenWithoutLimitCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"no"}`))
	}))
	defer srv.Close()
	n := NewHTTPNotifier(srv.URL, logging.NewLoggerWithOutput(io.Discard))

	if _, err := n.ProvisionSandbox(context.Background(), "run-1", "", false); errors.Is(err, ErrSandboxLimit) || err == nil {
		t.Fatalf("err = %v, want an unexpected-status error", err)
	}
}

// limitNotifier refuses every provision as a tenant at its sandbox limit.
type limitNotifier struct {
	envNotifier
}

func (n *limitNotifier) ProvisionSandbox(_ context.Context, _ string, _ string, _ bool) (Sandbox, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
	return Sandbox{}, fmt.Errorf("%w: the tenant limit of 3 concurrent sandboxes is reached", ErrSandboxLimit)
}

// A limit refusal is not retried and does not lose the sandbox.
func TestProvisionSandbox_LimitIsNotRetriedOrALoss(t *testing.T) {
	n := &limitNotifier{}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")

	_, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false)
	if !errors.Is(err, ErrSandboxLimit) {
		t.Fatalf("err = %v, want ErrSandboxLimit", err)
	}
	if n.calls != 1 {
		t.Errorf("calls = %d, want one: a limit does not lift on a retry", n.calls)
	}
	if n.runErrors != 0 || reg.sessions["run-1"].sandboxLost.Load() {
		t.Error("a limit refusal marked the sandbox lost")
	}
}

// The provision route answers a limit refusal with 403 and the message alone, so the agent reads it.
func TestHandleProvisionSandbox_LimitIsForbidden(t *testing.T) {
	n := &limitNotifier{}
	c, ws := sandboxTestController(t)
	c.registry.notifier = n
	setGuardrails(c.registry, fastGuardrails())
	hostSession(c.registry, "run-1")
	tok, err := mintRunToken(ws, "run-1")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/internal/session/run-1/provision-sandbox", strings.NewReader(`{}`))
	req.SetPathValue("runID", "run-1")
	req.Header.Set(runTokenHeader, tok)
	w := httptest.NewRecorder()
	c.handleProvisionSandbox(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	var apiErr struct{ Code, Message string }
	_ = json.Unmarshal(w.Body.Bytes(), &apiErr)
	if apiErr.Code != "LIMIT_EXCEEDED" || apiErr.Message != "the tenant limit of 3 concurrent sandboxes is reached" {
		t.Errorf("body = %+v, want LIMIT_EXCEEDED and the message alone", apiErr)
	}
}
