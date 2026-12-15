package sessionmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	smclient "github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"go.opentelemetry.io/otel/trace"
)

// ── helpers ───────────────────────────────────────────────────────────────────

func postSessionRaw(t *testing.T, ctrl *Controller, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/session", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	ctrl.handleCreateSession(rec, req)
	return rec
}

func newBareController(t *testing.T, cfg ControllerConfig) *Controller {
	t.Helper()
	logger := logging.NewLoggerWithOutput(io.Discard)
	// nil registry — these tests never reach registry.Create, so it's safe.
	return &Controller{logger: logger, cfg: cfg, skills: newSkillStore(t.TempDir(), nil, logger)}
}

// ── unsupported framework error code ──────────────────────────────────────────

func TestHandleCreateSession_UnsupportedFrameworkReturnsInvalidField(t *testing.T) {
	ctrl := newBareController(t, ControllerConfig{})

	rec := postSessionRaw(t, ctrl, map[string]any{
		"run_id":        "run-bad-1",
		"agent_type_id": "at-1",
		"tenant_id":     "tenant-1",
		"model":         "anthropic/claude-sonnet-5",
		"framework":     "unknown-framework",
	})

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "invalid_field") {
		t.Errorf("body = %q, want error code 'invalid_field'", rec.Body.String())
	}
}

// The model comes only from the agent type; a request without one is refused
// rather than run on a fallback.
func TestHandleCreateSession_RequiresModel(t *testing.T) {
	ctrl := newBareController(t, ControllerConfig{})

	rec := postSessionRaw(t, ctrl, map[string]any{
		"run_id":        "run-1",
		"agent_type_id": "at-1",
		"tenant_id":     "tenant-1",
		"framework":     "claude-code",
	})

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "missing_required_field") {
		t.Errorf("body = %q, want error code 'missing_required_field'", rec.Body.String())
	}
}

// ── InferenceURL per-run path unit tests ──────────────────────────────────────
//
// The per-run URL is constructed inside handleCreateSession then stored in
// SessionConfig.InferenceURL. We verify the formula by inspecting the URL
// that a minimal stub runner would receive — but since registry.Create calls
// runner.Start which needs a real binary, we instead test the URL formula
// directly via the helper that server.go already uses: fmt.Sprintf.

func TestCodexInferenceURLFormula(t *testing.T) {
	tests := []struct {
		base  string
		runID string
		want  string
	}{
		{"http://gateway.test", "run-abc", "http://gateway.test/run/run-abc"},
		{"http://gateway.test/", "run-xyz", "http://gateway.test/run/run-xyz"},
		{"http://gw.svc.cluster.local:8081", "run-1", "http://gw.svc.cluster.local:8081/run/run-1"},
	}
	for _, tc := range tests {
		got := inferenceURLForRun(tc.base, tc.runID)
		if got != tc.want {
			t.Errorf("inferenceURLForRun(%q, %q) = %q, want %q", tc.base, tc.runID, got, tc.want)
		}
	}
}

// The tool-gateway base URL adopts the same /run/{run_id} prefix convention so
// MCP traffic carries run identity for delegation binding (delegated-agent-
// identity ADR, Decision 4). acpGatewayServers then appends /v1/mcp/<server>,
// yielding {gw}/run/{run_id}/v1/mcp/<server>.
func TestToolGatewayURLForRun(t *testing.T) {
	tests := []struct {
		name  string
		base  string
		runID string
		want  string
	}{
		{"plain", "http://tool-gw.test", "run-abc", "http://tool-gw.test/run/run-abc"},
		{"trailing slash trimmed", "http://tool-gw.test/", "run-xyz", "http://tool-gw.test/run/run-xyz"},
		{"cluster dns", "http://kora-tool-gateway.kora-system.svc.cluster.local", "run-1", "http://kora-tool-gateway.kora-system.svc.cluster.local/run/run-1"},
		{"empty base stays empty (no governed entries)", "", "run-1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolGatewayURLForRun(tc.base, tc.runID); got != tc.want {
				t.Errorf("toolGatewayURLForRun(%q, %q) = %q, want %q", tc.base, tc.runID, got, tc.want)
			}
		})
	}
}

// ── run_id must stay inside the workspaces directory ─────────────────────────

func TestHandleCreateSession_RejectsPathTraversalRunID(t *testing.T) {
	ctrl := newBareController(t, ControllerConfig{})
	for _, id := range []string{"../escape", "a/b", "..", ".", "run id", "run\\x"} {
		rec := postSessionRaw(t, ctrl, map[string]any{
			"run_id": id, "agent_type_id": "at", "tenant_id": "t", "model": "anthropic/claude-sonnet-5",
		})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("run_id %q: status = %d, want 400", id, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "path-safe") {
			t.Errorf("run_id %q: body = %s, want the run_id validation message", id, rec.Body.String())
		}
	}
}

func TestClaudeTelemetryEnv_NoEndpointAddsNothing(t *testing.T) {
	if env := claudeTelemetryEnv(context.Background(), "", "grpc", "run-1", "tenant-1", "agent-1", "triage"); env != nil {
		t.Fatalf("want no env without an endpoint, got %v", env)
	}
}

func TestClaudeTelemetryEnv_ParentsToRequestSpan(t *testing.T) {
	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: trace.FlagsSampled,
	}))

	env := claudeTelemetryEnv(ctx, "http://collector:4317", "grpc", "run-1", "tenant-1", "agent-1", "triage")

	for _, want := range []string{
		"TRACEPARENT=00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4317",
		"OTEL_EXPORTER_OTLP_PROTOCOL=grpc",
		"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE=cumulative",
		"CLAUDE_CODE_PROPAGATE_TRACEPARENT=1",
		"OTEL_RESOURCE_ATTRIBUTES=kora.run.id=run-1,kora.tenant.id=tenant-1,kora.agent.id=agent-1,kora.agent.slug=triage",
	} {
		if !slices.Contains(env, want) {
			t.Errorf("env missing %q: %v", want, env)
		}
	}
}

func TestClaudeTelemetryEnv_NoSpanOmitsTraceparent(t *testing.T) {
	env := claudeTelemetryEnv(context.Background(), "http://collector:4317", "grpc", "run-1", "tenant-1", "agent-1", "triage")
	for _, e := range env {
		if strings.HasPrefix(e, "TRACEPARENT=") {
			t.Fatalf("want no TRACEPARENT without a span, got %q", e)
		}
	}
}

func TestResourceAttributes_OmitsEmptySlug(t *testing.T) {
	want := "kora.run.id=run-1,kora.tenant.id=tenant-1,kora.agent.id=agent-1"
	if got := resourceAttributes("run-1", "tenant-1", "agent-1", ""); got != want {
		t.Errorf("resourceAttributes = %q, want %q", got, want)
	}
}

// Each framework gets its profile and log label. Claude's environment carries
// the run-prefixed ANTHROPIC_BASE_URL and the telemetry env; an unknown
// framework gets no profile.
func TestProfileFor(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "http://gateway/")
	c := newBareController(t, ControllerConfig{WorkspacesBasePath: "/workspaces", InferenceGatewayURL: "http://gateway", OTLPEndpoint: "http://collector:4317"})
	for _, tc := range []struct{ framework, label, profile, inferenceURL string }{
		{"claude-code", "claude-code", "*sessionmanager.claudeProfile", "http://gateway/run/run-1"},
		{"", "claude-code", "*sessionmanager.claudeProfile", "http://gateway/run/run-1"},
		{"codex", "codex", "*sessionmanager.codexProfile", "http://gateway/run/run-1"},
		{"opencode", "opencode", "*sessionmanager.openCodeProfile", "http://gateway/run/run-1"},
	} {
		req := CreateSessionRequest{RunID: "run-1", TenantID: "tenant-1", AgentTypeID: "agent-1", AgentSlug: "triage", Model: "m", Framework: tc.framework}
		profile, label, url, ok := c.profileFor(context.Background(), req, "tok")
		if !ok || label != tc.label || fmt.Sprintf("%T", profile) != tc.profile || url != tc.inferenceURL {
			t.Errorf("%q: profile %T, label %q, url %q, ok %v", tc.framework, profile, label, url, ok)
		}
		if p, isClaude := profile.(*claudeProfile); isClaude {
			for _, want := range []string{"ANTHROPIC_BASE_URL=http://gateway/run/run-1", "KORA_RUN_TOKEN=tok",
				"OTEL_RESOURCE_ATTRIBUTES=kora.run.id=run-1,kora.tenant.id=tenant-1,kora.agent.id=agent-1,kora.agent.slug=triage"} {
				if !slices.Contains(p.cfg.ExtraEnv, want) {
					t.Errorf("%q: env lacks %q: %v", tc.framework, want, p.cfg.ExtraEnv)
				}
			}
		}
	}
	if _, _, _, ok := c.profileFor(context.Background(), CreateSessionRequest{RunID: "run-1", Framework: "bogus"}, "tok"); ok {
		t.Error("an unknown framework got a profile")
	}
}

// An answer for a tool-use id with no pending request is accepted.
func TestHandleSendToolResult_UnknownIDIsAccepted(t *testing.T) {
	reg := NewRegistry(logging.NewLoggerWithOutput(io.Discard), t.TempDir(), NoopNotifier{}, 0, testBrand)
	reg.sessions["run-1"] = &session{runID: "run-1", runner: newACPRunner(testACPConfig(newFakeACPAgent(t), &fakeACPProfile{})), done: make(chan struct{})}
	ctrl := &Controller{logger: logging.NewLoggerWithOutput(io.Discard), registry: reg}
	req := httptest.NewRequest(http.MethodPost, "/session/run-1/tool-results", strings.NewReader(`{"tool_use_id":"stale","content":"x"}`))
	req.SetPathValue("runID", "run-1")
	rec := httptest.NewRecorder()
	ctrl.handleSendToolResult(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Errorf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
}

// A Claude subprocess gets only the OTEL_* env the run sets. The session-manager's
// own pod identity, endpoint and metric exporters do not reach it.
func TestClaudeSubprocessTelemetryEnv(t *testing.T) {
	pod := []string{
		"PATH=/usr/bin",
		"POD_UID=pod-uid-1",
		"OTEL_RESOURCE_ATTRIBUTES=service.instance.id=pod-uid-1,k8s.pod.name=sm-0,k8s.namespace.name=kora-tenant-acme",
		"OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4317",
		"OTEL_EXPORTER_OTLP_PROTOCOL=grpc",
		"OTEL_METRICS_EXPORTER=prometheus,otlp",
	}
	otelEnv := func(env []string) map[string]string {
		got := map[string]string{}
		for _, e := range env {
			if k, v, _ := strings.Cut(e, "="); strings.HasPrefix(k, "OTEL_") {
				got[k] = v
			}
		}
		return got
	}

	env := withRunEnv(pod, claudeTelemetryEnv(context.Background(), "http://collector:4317", "grpc", "run-1", "tenant-1", "agent-1", "triage"))
	want := map[string]string{
		"OTEL_TRACES_EXPORTER":                              "otlp",
		"OTEL_METRICS_EXPORTER":                             "otlp",
		"OTEL_LOGS_EXPORTER":                                "otlp",
		"OTEL_EXPORTER_OTLP_PROTOCOL":                       "grpc",
		"OTEL_EXPORTER_OTLP_ENDPOINT":                       "http://collector:4317",
		"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE": "cumulative",
		"OTEL_RESOURCE_ATTRIBUTES":                          "kora.run.id=run-1,kora.tenant.id=tenant-1,kora.agent.id=agent-1,kora.agent.slug=triage",
	}
	if got := otelEnv(env); !maps.Equal(got, want) {
		t.Errorf("Claude OTEL env = %v, want %v", got, want)
	}
	if !slices.Contains(env, "PATH=/usr/bin") {
		t.Error("the subprocess lost the inherited PATH")
	}

	if got := otelEnv(withRunEnv(pod, claudeTelemetryEnv(context.Background(), "", "grpc", "run-1", "tenant-1", "agent-1", "triage"))); len(got) != 0 {
		t.Errorf("without an endpoint the subprocess inherits %v, want no OTEL_ env", got)
	}
}

func TestCreateSessionConflictRecord(t *testing.T) {
	ctrl := newBareController(t, ControllerConfig{})
	record := &StartRecord{Digest: "original", Skills: json.RawMessage(`{"skills":[]}`)}
	ctrl.registry = &Registry{sessions: map[string]*session{"run-1": {tenantID: "tenant", agentTypeID: "agent", record: record}}}
	server := httptest.NewServer(http.HandlerFunc(ctrl.handleCreateSession))
	defer server.Close()
	client := smclient.NewClient(ctrl.logger, func(context.Context) (string, error) { return "token", nil })
	for _, tc := range []struct {
		tenant, agent string
		want          bool
	}{
		{"tenant", "agent", true}, {"other", "agent", false}, {"tenant", "other", false},
	} {
		req := smclient.CreateSessionRequest{RunID: "run-1", TenantID: tc.tenant, AgentTypeID: tc.agent, Model: "model", Record: &StartRecord{Digest: "retry"}}
		err := client.CreateSession(t.Context(), smclient.Pod{URL: server.URL}, req)
		if !errors.Is(err, smclient.ErrSessionConflict) {
			t.Fatalf("create: %v", err)
		}
		conflict, ok := errors.AsType[*smclient.SessionConflict](err)
		if ok != tc.want || ok && (conflict.Record.Digest != record.Digest || !bytes.Equal(conflict.Record.Skills, record.Skills)) {
			t.Errorf("conflict for %+v = %#v", tc, conflict)
		}
	}
}
