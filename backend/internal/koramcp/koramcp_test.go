package koramcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/runkora/kora/backend/internal/platform/brand"
	"github.com/runkora/kora/backend/internal/platform/harnesses"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
)

// TestAgentWriteToolsForwardMethodAndBody exercises the write vertical: each
// write tool must hit the right HTTP method + path, carry the caller's token,
// and forward the typed input as the JSON body.
func TestAgentWriteToolsForwardMethodAndBody(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"at-9","slug":"reviewer"}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	t.Run("create POSTs the typed body", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "agents.create", "arguments": map[string]any{"name": "Reviewer", "slug": "reviewer", "model_id": "anthropic/claude-sonnet-5"}})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/agent-types" {
			t.Errorf("create hit %s %s, want POST /api/v1/agent-types", gotMethod, gotPath)
		}
		if gotAuth != "Bearer caller-abc" {
			t.Errorf("create did not forward the caller token; got %q", gotAuth)
		}
		if gotBody["name"] != "Reviewer" || gotBody["slug"] != "reviewer" {
			t.Errorf("create body not forwarded: %v", gotBody)
		}
	})

	t.Run("update PATCHes by id", func(t *testing.T) {
		desc := "now does reviews"
		call("tools/call", map[string]any{"name": "agents.update", "arguments": map[string]any{"agent_type_id": "at-9", "description": desc}})
		if gotMethod != http.MethodPatch || gotPath != "/api/v1/agent-types/at-9" {
			t.Errorf("update hit %s %s, want PATCH /api/v1/agent-types/at-9", gotMethod, gotPath)
		}
		if gotBody["description"] != desc {
			t.Errorf("update body not forwarded: %v", gotBody)
		}
	})

	t.Run("delete DELETEs by id", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "agents.delete", "arguments": map[string]any{"agent_type_id": "at-9"}})
		if gotMethod != http.MethodDelete || gotPath != "/api/v1/agent-types/at-9" {
			t.Errorf("delete hit %s %s, want DELETE /api/v1/agent-types/at-9", gotMethod, gotPath)
		}
	})
}

// TestCreateToolSchemaSurfacesEnumAndModelHint asserts the agents.create input
// schema (a) constrains framework to the closed enum and (b) points model_id at
// the models.list tool — so a client/agent sees valid options up front.
func TestCreateToolSchemaSurfacesEnumAndModelHint(t *testing.T) {
	srv := NewServer(Backends{}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	list := call("tools/list", map[string]any{})
	tools, _ := list["result"].(map[string]any)["tools"].([]any)
	var create map[string]any
	for _, tt := range tools {
		if m, _ := tt.(map[string]any); m["name"] == "agents.create" {
			create = m
		}
	}
	if create == nil {
		t.Fatal("agents.create not in tools/list")
	}
	props, _ := create["inputSchema"].(map[string]any)["properties"].(map[string]any)

	enum, _ := props["framework"].(map[string]any)["enum"].([]any)
	got := make([]string, 0, len(enum))
	for _, v := range enum {
		got = append(got, v.(string))
	}
	if want := strings.Join(harnesses.IDs(), ","); strings.Join(got, ",") != want {
		t.Errorf("framework enum = %v, want [%s]", got, want)
	}

	desc, _ := props["model_id"].(map[string]any)["description"].(string)
	if !strings.Contains(desc, "models.list") {
		t.Errorf("model_id description should point at models.list; got %q", desc)
	}
}

// TestDeriveGrantScopes covers the BFF-mirrored grant-scope derivation.
// TestCreateForwardsModelWithoutDerivingScopes proves the MCP no longer derives
// grant_scopes: agents.create forwards model_id and does NOT inject grant_scopes —
// the agents service is the single source of truth (2026-06-30 amendment).
func TestCreateForwardsModelWithoutDerivingScopes(t *testing.T) {
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"at-1"}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	call("tools/call", map[string]any{"name": "agents.create", "arguments": map[string]any{
		"name": "Reviewer", "slug": "reviewer", "model_id": "anthropic/claude-sonnet-4-6",
	}})

	if gotBody["model_id"] != "anthropic/claude-sonnet-4-6" {
		t.Errorf("model_id not forwarded: %v", gotBody["model_id"])
	}
	if _, ok := gotBody["grant_scopes"]; ok {
		t.Errorf("MCP must not derive grant_scopes; got %v", gotBody["grant_scopes"])
	}
}

// TestGuardrailsForwarded proves agents.create and agents.update pass the
// loop-guard thresholds through, and agents.get returns them as the API does.
func TestGuardrailsForwarded(t *testing.T) {
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"at-1","guardrails":{"repeated_call_warn":3,"repeated_call_pause":5}}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	thresholds := map[string]any{"repeated_call_warn": 3, "repeated_call_pause": 5}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"agents.create", map[string]any{"name": "Reviewer", "slug": "reviewer", "model_id": "m", "guardrails": thresholds}},
		{"agents.update", map[string]any{"agent_type_id": "at-1", "guardrails": thresholds}},
	} {
		call("tools/call", map[string]any{"name": tc.tool, "arguments": tc.args})
		g, _ := gotBody["guardrails"].(map[string]any)
		if g["repeated_call_warn"] != float64(3) || g["repeated_call_pause"] != float64(5) || len(g) != 2 {
			t.Errorf("%s forwarded guardrails %v", tc.tool, gotBody["guardrails"])
		}
	}
	got := call("tools/call", map[string]any{"name": "agents.get", "arguments": map[string]any{"agent_type_id": "at-1"}})
	if raw, _ := json.Marshal(got); !strings.Contains(string(raw), "repeated_call_pause") {
		t.Errorf("agents.get did not return the guardrails: %v", got)
	}
}

// TestTriggerToolsUseTriggersBackend guards the fix for the trigger tools
// 404ing in dev: they must call the kora-triggers backend, not identity. The
// trigger-sources/triggers/deliveries endpoints moved out of the identity binary
// into kora-triggers; wiring them to b.Identity sent every trigger tool to a
// service that no longer serves the path (a plain 404).
func TestTriggerToolsUseTriggersBackend(t *testing.T) {
	var gotPath string
	triggers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sources":[]}`))
	}))
	defer triggers.Close()

	// Identity fails the test if a trigger tool falls back to it.
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("trigger tool hit identity backend at %s; must use the triggers backend", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer identity.Close()

	srv := NewServer(Backends{Identity: identity.URL, Triggers: triggers.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	call("tools/call", map[string]any{"name": "triggers.sources.list", "arguments": map[string]any{}})

	if gotPath != "/api/v1/trigger-sources" {
		t.Errorf("triggers.sources.list hit %q, want /api/v1/trigger-sources on the triggers backend", gotPath)
	}
}

// TestTriggerSourceToolsNeverCarryASigningSecret keeps a secret out of a model's
// context: the source tools neither advertise nor forward signing_secret.
func TestTriggerSourceToolsNeverCarryASigningSecret(t *testing.T) {
	var bodies []map[string]any
	triggers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer triggers.Close()

	srv := NewServer(Backends{Triggers: triggers.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	tools, _ := call("tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	for _, tt := range tools {
		m, _ := tt.(map[string]any)
		if m["name"] != "triggers.sources.create" && m["name"] != "triggers.sources.update" {
			continue
		}
		props, _ := m["inputSchema"].(map[string]any)["properties"].(map[string]any)
		if _, ok := props["signing_secret"]; ok {
			t.Errorf("%s advertises signing_secret", m["name"])
		}
	}

	for name, args := range map[string]map[string]any{
		"triggers.sources.create": {"name": "s", "provider": "github", "signing_secret": "leak"},
		"triggers.sources.update": {"id": "src-1", "rotate_secret": true, "signing_secret": "leak"},
	} {
		res, _ := call("tools/call", map[string]any{"name": name, "arguments": args})["result"].(map[string]any)
		if res["isError"] != true {
			t.Errorf("%s accepted signing_secret: %v", name, res)
		}
	}
	if len(bodies) != 0 {
		t.Errorf("a source tool carrying signing_secret reached the backend: %v", bodies)
	}
}

// TestTriggerProviderToolsAndSenderRestriction covers the provider catalog
// tools and sender_restriction forwarding on trigger create and update.
func TestTriggerProviderToolsAndSenderRestriction(t *testing.T) {
	var gotPath, gotQuery string
	var gotBody map[string]any
	triggers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.RawQuery
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer triggers.Close()

	srv := NewServer(Backends{Triggers: triggers.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	tools, _ := call("tools/list", map[string]any{})["result"].(map[string]any)["tools"].([]any)
	for _, tt := range tools {
		m, _ := tt.(map[string]any)
		if m["name"] != "triggers.create" && m["name"] != "triggers.update" {
			continue
		}
		props, _ := m["inputSchema"].(map[string]any)["properties"].(map[string]any)
		sr, _ := props["sender_restriction"].(map[string]any)["properties"].(map[string]any)
		if len(sr) != 2 || sr["ids"] == nil || sr["roles"] == nil {
			t.Errorf("%s sender_restriction properties = %v, want ids and roles", m["name"], sr)
		}
	}

	call("tools/call", map[string]any{"name": "triggers.providers.event_types", "arguments": map[string]any{"provider": "github"}})
	if gotPath != "/api/v1/trigger-providers/github/event-types" {
		t.Errorf("event_types hit %q", gotPath)
	}

	call("tools/call", map[string]any{"name": "triggers.providers.fields", "arguments": map[string]any{"provider": "github", "event_type": "issue_comment"}})
	if gotPath != "/api/v1/trigger-providers/github/fields" || gotQuery != "event_type=issue_comment" {
		t.Errorf("fields hit %q?%q", gotPath, gotQuery)
	}

	gotPath = ""
	call("tools/call", map[string]any{"name": "triggers.create", "arguments": map[string]any{"source_id": "src-1", "name": "t"}})
	if gotPath != "" {
		t.Errorf("create without event_type reached the backend at %q", gotPath)
	}

	restriction := map[string]any{"ids": []any{"octocat"}, "roles": []any{"MEMBER"}}
	call("tools/call", map[string]any{"name": "triggers.create", "arguments": map[string]any{
		"source_id": "src-1", "name": "t", "event_type": "issue_comment", "sender_restriction": restriction,
	}})
	if gotPath != "/api/v1/triggers" {
		t.Errorf("create hit %q", gotPath)
	}
	if got, _ := gotBody["sender_restriction"].(map[string]any); got["roles"] == nil || got["ids"] == nil {
		t.Errorf("create did not forward sender_restriction: %v", gotBody["sender_restriction"])
	}

	call("tools/call", map[string]any{"name": "triggers.update", "arguments": map[string]any{"id": "t-1", "sender_restriction": restriction}})
	if got, _ := gotBody["sender_restriction"].(map[string]any); got["ids"] == nil {
		t.Errorf("update did not forward sender_restriction: %v", gotBody["sender_restriction"])
	}

	// An empty attribution object is forwarded: it removes the block.
	for _, attribution := range []map[string]any{{"verbs": map[string]any{"issue.created": "created"}}, {}} {
		call("tools/call", map[string]any{"name": "triggers.sources.update", "arguments": map[string]any{"id": "src-1", "attribution": attribution}})
		if got, ok := gotBody["attribution"].(map[string]any); !ok || len(got) != len(attribution) {
			t.Errorf("source update forwarded attribution %v, want %v", gotBody["attribution"], attribution)
		}
	}

	// The legacy keys are refused before the backend, which would refuse them too.
	for _, legacy := range []map[string]any{{"logins": []any{"octocat"}}, {"associations": []any{"MEMBER"}}} {
		gotPath = ""
		res, _ := call("tools/call", map[string]any{"name": "triggers.update", "arguments": map[string]any{"id": "t-1", "sender_restriction": legacy}})["result"].(map[string]any)
		if res["isError"] != true || gotPath != "" {
			t.Errorf("legacy sender_restriction %v was not refused: %v (backend hit %q)", legacy, res, gotPath)
		}
	}

	contains := map[string]any{"comment.body": []any{"@kora-agent"}}
	call("tools/call", map[string]any{"name": "triggers.create", "arguments": map[string]any{
		"source_id": "src-1", "name": "t", "event_type": "issue_comment", "match_contains": contains,
	}})
	if got, _ := gotBody["match_contains"].(map[string]any); got["comment.body"] == nil {
		t.Errorf("create did not forward match_contains: %v", gotBody["match_contains"])
	}
	call("tools/call", map[string]any{"name": "triggers.update", "arguments": map[string]any{"id": "t-1", "match_contains": map[string]any{}}})
	if got, ok := gotBody["match_contains"].(map[string]any); !ok || len(got) != 0 {
		t.Errorf("update did not forward an empty match_contains: %v", gotBody["match_contains"])
	}
}

// TestTriggerKindsCreateUpdateAndPreview covers the per-kind create validation
// and request bodies, the schedule/manual config update mapping, and the
// schedule preview tool.
func TestTriggerKindsCreateUpdateAndPreview(t *testing.T) {
	var gotPath, gotMethod string
	var gotBody map[string]any
	previewStatus := http.StatusOK
	triggers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/triggers/schedule-preview" && previewStatus != http.StatusOK {
			w.WriteHeader(previewStatus)
			_, _ = w.Write([]byte(`{"code":"validation_error","message":"invalid cron expression"}`))
			return
		}
		_, _ = w.Write([]byte(`{"next_fires":[{"at":"2026-01-01T09:00:00Z","label":"Thu 1 Jan 2026, 09:00"}]}`))
	}))
	defer triggers.Close()
	agents := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"agent_types":[{"id":"at-rep","slug":"reporter"},{"id":"at-tri","slug":"triager"}]}`))
	}))
	defer agents.Close()

	srv := NewServer(Backends{Triggers: triggers.URL, Agents: agents.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	callTool := func(name string, args map[string]any) map[string]any {
		t.Helper()
		gotPath, gotMethod, gotBody = "", "", nil
		resp := call("tools/call", map[string]any{"name": name, "arguments": args})
		result, _ := resp["result"].(map[string]any)
		return result
	}
	isToolError := func(result map[string]any) bool {
		isErr, _ := result["isError"].(bool)
		return isErr
	}
	schedule := map[string]any{"cron_expression": "0 9 * * 1-5", "timezone": "Australia/Sydney", "catch_up": true}

	t.Run("create validation per kind", func(t *testing.T) {
		rejected := map[string]map[string]any{
			"webhook without source_id":   {"name": "t", "event_type": "push"},
			"webhook without event_type":  {"name": "t", "source_id": "src-1"},
			"explicit webhook, no source": {"kind": "webhook", "name": "t", "event_type": "push"},
			"scheduled without schedule":  {"kind": "scheduled", "name": "t"},
			"unknown kind":                {"kind": "cron", "name": "t"},
			"manual without name":         {"kind": "manual"},
			"scheduled without name":      {"kind": "scheduled", "schedule_config": schedule},
		}
		for label, args := range rejected {
			result := callTool("triggers.create", args)
			if gotPath != "" {
				t.Errorf("%s: reached the backend at %q", label, gotPath)
			}
			if !isToolError(result) {
				t.Errorf("%s: want a tool error, got %v", label, result)
			}
		}
	})

	t.Run("webhook is the default kind", func(t *testing.T) {
		callTool("triggers.create", map[string]any{"name": "t", "source_id": "src-1", "event_type": "push"})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/triggers" {
			t.Fatalf("create hit %s %q", gotMethod, gotPath)
		}
		if gotBody["kind"] != "webhook" || gotBody["source_id"] != "src-1" || gotBody["event_type"] != "push" {
			t.Errorf("webhook body = %v", gotBody)
		}
		if _, ok := gotBody["schedule_config"]; ok {
			t.Errorf("webhook body carries schedule_config: %v", gotBody)
		}
	})

	t.Run("scheduled needs no source or event type", func(t *testing.T) {
		result := callTool("triggers.create", map[string]any{
			"kind": "scheduled", "name": "nightly", "agent_slug": "reporter", "schedule_config": schedule,
		})
		if isToolError(result) {
			t.Fatalf("scheduled create failed: %v", result)
		}
		if gotPath != "/api/v1/triggers" || gotBody["kind"] != "scheduled" {
			t.Fatalf("create hit %q with %v", gotPath, gotBody)
		}
		sc, _ := gotBody["schedule_config"].(map[string]any)
		if sc["cron_expression"] != "0 9 * * 1-5" || sc["timezone"] != "Australia/Sydney" || sc["catch_up"] != true {
			t.Errorf("schedule_config = %v", gotBody["schedule_config"])
		}
		if _, ok := gotBody["manual_config"]; ok {
			t.Errorf("scheduled body carries manual_config: %v", gotBody)
		}
	})

	t.Run("agent_slug resolves to agent_type_id", func(t *testing.T) {
		result := callTool("triggers.create", map[string]any{
			"kind": "scheduled", "name": "nightly", "agent_slug": "reporter", "schedule_config": schedule,
		})
		if isToolError(result) || gotBody["agent_type_id"] != "at-rep" {
			t.Errorf("scheduled body = %v, result %v", gotBody, result)
		}
		result = callTool("triggers.create", map[string]any{"name": "n", "agent_slug": "ghost", "kind": "manual"})
		if !isToolError(result) || gotPath != "" {
			t.Errorf("unknown slug: want a tool error without a backend call, got %v (path %q)", result, gotPath)
		}
	})

	t.Run("max_parallel is forwarded on create and update", func(t *testing.T) {
		callTool("triggers.create", map[string]any{
			"kind": "scheduled", "name": "n", "agent_type_id": "at-1", "schedule_config": schedule, "max_parallel": 1,
		})
		if gotBody["max_parallel"] != float64(1) {
			t.Errorf("create body = %v", gotBody)
		}
		callTool("triggers.update", map[string]any{"id": "t-1", "max_parallel": 2})
		if gotMethod != http.MethodPatch || gotBody["max_parallel"] != float64(2) {
			t.Errorf("update hit %s with %v", gotMethod, gotBody)
		}
	})

	t.Run("manual forwards its inputs", func(t *testing.T) {
		manual := map[string]any{"inputs": []any{
			map[string]any{"name": "ticket", "type": "text", "required": true},
			map[string]any{"name": "env", "type": "choice", "choices": []any{"dev", "prod"}, "default": "dev"},
		}}
		result := callTool("triggers.create", map[string]any{
			"kind": "manual", "name": "triage", "agent_slug": "triager",
			"prompt_template": "Triage {{ var.ticket }} in {{ var.env }}", "manual_config": manual,
		})
		if isToolError(result) {
			t.Fatalf("manual create failed: %v", result)
		}
		if gotBody["kind"] != "manual" {
			t.Fatalf("kind = %v", gotBody["kind"])
		}
		mc, _ := gotBody["manual_config"].(map[string]any)
		inputs, _ := mc["inputs"].([]any)
		if len(inputs) != 2 {
			t.Fatalf("manual_config = %v", gotBody["manual_config"])
		}
		env, _ := inputs[1].(map[string]any)
		if env["name"] != "env" || env["default"] != "dev" || len(env["choices"].([]any)) != 2 {
			t.Errorf("second input = %v", env)
		}
		if _, ok := gotBody["schedule_config"]; ok {
			t.Errorf("manual body carries schedule_config: %v", gotBody)
		}
	})

	t.Run("routed webhook forwards its routing", func(t *testing.T) {
		result := callTool("triggers.create", map[string]any{
			"name": "mentions", "source_id": "src-1", "event_type": "issue_comment", "target_kind": "routed",
			"routing": map[string]any{"candidates": []any{"at-1", "at-2"}, "model": "liquid/d1", "join_key": "{{ issue.number }}"},
		})
		if isToolError(result) {
			t.Fatalf("routed create failed: %v", result)
		}
		routing, _ := gotBody["routing"].(map[string]any)
		if gotBody["target_kind"] != "routed" || routing["model"] != "liquid/d1" || len(routing["candidates"].([]any)) != 2 ||
			routing["join_key"] != "{{ issue.number }}" {
			t.Errorf("routed body = %v", gotBody)
		}

		callTool("triggers.update", map[string]any{"id": "trig-1", "routing": map[string]any{"candidates": []any{"at-1", "at-3"}, "model": "liquid/d1"}})
		if routing, _ := gotBody["routing"].(map[string]any); gotMethod != http.MethodPatch || len(routing["candidates"].([]any)) != 2 {
			t.Errorf("update body = %v", gotBody)
		}
	})

	t.Run("update maps schedule and manual config", func(t *testing.T) {
		callTool("triggers.update", map[string]any{"id": "t-1", "schedule_config": map[string]any{
			"cron_expression": "30 6 * * *", "timezone": "Europe/London",
		}})
		if gotMethod != http.MethodPatch || gotPath != "/api/v1/triggers/t-1" {
			t.Fatalf("update hit %s %q", gotMethod, gotPath)
		}
		sc, _ := gotBody["schedule_config"].(map[string]any)
		if sc["cron_expression"] != "30 6 * * *" || sc["timezone"] != "Europe/London" {
			t.Errorf("schedule_config = %v", gotBody["schedule_config"])
		}
		if _, ok := gotBody["manual_config"]; ok {
			t.Errorf("update carries an unsupplied manual_config: %v", gotBody)
		}

		callTool("triggers.update", map[string]any{"id": "t-2", "manual_config": map[string]any{
			"inputs": []any{map[string]any{"name": "ticket", "type": "text"}},
		}})
		if _, ok := gotBody["manual_config"].(map[string]any); !ok {
			t.Errorf("update did not forward manual_config: %v", gotBody)
		}
		if _, ok := gotBody["schedule_config"]; ok {
			t.Errorf("update carries an unsupplied schedule_config: %v", gotBody)
		}
	})

	t.Run("update body omits unsupplied configs", func(t *testing.T) {
		name := "renamed"
		body := updateTriggerBody(updateTriggerArgs{ID: "t-1", Name: &name})
		if len(body) != 1 || body["name"] != name {
			t.Errorf("body = %v, want only name", body)
		}
	})

	t.Run("schedule preview", func(t *testing.T) {
		result := callTool("triggers.schedule_preview", map[string]any{"schedule_config": schedule})
		if isToolError(result) {
			t.Fatalf("preview failed: %v", result)
		}
		if gotMethod != http.MethodPost || gotPath != "/api/v1/triggers/schedule-preview" {
			t.Fatalf("preview hit %s %q", gotMethod, gotPath)
		}
		sc, _ := gotBody["schedule_config"].(map[string]any)
		if sc["cron_expression"] != "0 9 * * 1-5" || sc["timezone"] != "Australia/Sydney" {
			t.Errorf("preview body = %v", gotBody)
		}

		result = callTool("triggers.schedule_preview", map[string]any{})
		if gotPath != "" || !isToolError(result) {
			t.Errorf("preview without schedule_config: path %q, result %v", gotPath, result)
		}

		previewStatus = http.StatusBadRequest
		result = callTool("triggers.schedule_preview", map[string]any{"schedule_config": map[string]any{
			"cron_expression": "not a cron", "timezone": "UTC",
		}})
		if !isToolError(result) {
			t.Errorf("invalid expression: want a tool error, got %v", result)
		}
	})
}

// TestConnectorsDiscoveryAndForwarding covers the connectors surface: the
// agents.connectors discovery tool hits the connections catalog, and agents.create
// forwards the nested connectors + connectivity intent for the backend to compile.
func TestConnectorsDiscoveryAndForwarding(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"connections":[{"name":"github"}]}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	call("tools/call", map[string]any{"name": "agents.connectors", "arguments": map[string]any{}})
	if gotPath != "/api/v1/connections" {
		t.Errorf("agents.connectors hit %q, want /api/v1/connections", gotPath)
	}

	call("tools/call", map[string]any{"name": "agents.create", "arguments": map[string]any{
		"name": "C", "slug": "c", "model_id": "anthropic/claude-sonnet-4-6",
		"connectors":   []any{map[string]any{"connection": "github", "actions": []any{"contents:read"}}},
		"connectivity": map[string]any{"mode": "whitelist", "hosts": []any{"api.github.com"}},
	}})
	if gotPath != "/api/v1/agent-types" {
		t.Fatalf("create hit %q, want /api/v1/agent-types", gotPath)
	}
	conns, _ := gotBody["connectors"].([]any)
	if len(conns) != 1 || conns[0].(map[string]any)["connection"] != "github" {
		t.Errorf("connectors not forwarded: %v", gotBody["connectors"])
	}
	if c, _ := gotBody["connectivity"].(map[string]any); c["mode"] != "whitelist" {
		t.Errorf("connectivity not forwarded: %v", gotBody["connectivity"])
	}
}

// TestRunToolsForwardMethodAndPath covers the runs lifecycle: each tool hits the
// right method + path under /api/v1/runs and forwards its body.
func TestRunToolsForwardMethodAndPath(t *testing.T) {
	var gotMethod, gotPath string
	var gotQuery url.Values
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotQuery = r.Method, r.URL.Path, r.URL.Query()
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/agent-types" {
			_, _ = w.Write([]byte(`{"agent_types":[{"id":"at-rep","slug":"reporter","state":"active"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"run-1"}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	t.Run("start by agent_slug forwards the resolved id", func(t *testing.T) {
		gotMethod, gotPath, gotBody = "", "", nil
		resp := call("tools/call", map[string]any{"name": "runs.start", "arguments": map[string]any{"agent_slug": "reporter", "initial_message": "hi"}})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/runs" {
			t.Fatalf("start hit %s %s (%v)", gotMethod, gotPath, resp)
		}
		if gotBody["agent_type_id"] != "at-rep" || gotBody["initial_message"] != "hi" {
			t.Errorf("body = %v", gotBody)
		}
		if _, ok := gotBody["agent_slug"]; ok {
			t.Errorf("slug leaked to backend: %v", gotBody)
		}
	})

	for name, args := range map[string]map[string]any{
		"unknown slug":     {"agent_slug": "ghost"},
		"both arguments":   {"agent_slug": "reporter", "agent_type_id": "at-9"},
		"neither argument": {"initial_message": "hi"},
	} {
		t.Run("start rejects "+name, func(t *testing.T) {
			gotMethod, gotPath = "", ""
			resp := call("tools/call", map[string]any{"name": "runs.start", "arguments": args})
			if res, _ := resp["result"].(map[string]any); res["isError"] != true {
				t.Errorf("want a tool error, got %v", resp)
			}
			if gotMethod == http.MethodPost {
				t.Errorf("start POSTed despite invalid arguments")
			}
		})
	}

	t.Run("start POSTs agent_type_id", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "runs.start", "arguments": map[string]any{"agent_type_id": "at-9", "initial_message": "hi"}})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/runs" {
			t.Errorf("start hit %s %s, want POST /api/v1/runs", gotMethod, gotPath)
		}
		if gotBody["agent_type_id"] != "at-9" || gotBody["initial_message"] != "hi" {
			t.Errorf("start body not forwarded: %v", gotBody)
		}
	})

	t.Run("send_message POSTs content to /messages", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "runs.send_message", "arguments": map[string]any{"run_id": "run-1", "content": "go"}})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/runs/run-1/messages" {
			t.Errorf("send_message hit %s %s", gotMethod, gotPath)
		}
		if gotBody["content"] != "go" {
			t.Errorf("send_message content not forwarded: %v", gotBody)
		}
	})

	t.Run("interrupt POSTs to /interrupt", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "runs.interrupt", "arguments": map[string]any{"run_id": "run-1"}})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/runs/run-1/interrupt" {
			t.Errorf("interrupt hit %s %s", gotMethod, gotPath)
		}
	})

	t.Run("terminate DELETEs the run", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "runs.terminate", "arguments": map[string]any{"run_id": "run-1"}})
		if gotMethod != http.MethodDelete || gotPath != "/api/v1/runs/run-1" {
			t.Errorf("terminate hit %s %s", gotMethod, gotPath)
		}
	})

	t.Run("list forwards filters and the page position", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "runs.list", "arguments": map[string]any{
			"agent_type_id": "at-9", "state": "pending,active", "cursor": "abc", "limit": 20,
		}})
		if gotMethod != http.MethodGet || gotPath != "/api/v1/runs" {
			t.Errorf("list hit %s %s", gotMethod, gotPath)
		}
		want := url.Values{"agent_type_id": {"at-9"}, "state": {"pending,active"}, "cursor": {"abc"}, "limit": {"20"}}
		if !reflect.DeepEqual(gotQuery, want) {
			t.Errorf("list query = %v, want %v", gotQuery, want)
		}
	})

	t.Run("events GETs the paginated event log", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "runs.events", "arguments": map[string]any{"run_id": "run-1", "after_seq": 12, "limit": 25}})
		if gotMethod != http.MethodGet || gotPath != "/api/v1/runs/run-1/events" {
			t.Errorf("events hit %s %s", gotMethod, gotPath)
		}
		if gotQuery.Get("after_seq") != "12" || gotQuery.Get("limit") != "25" {
			t.Errorf("events pagination not forwarded: %v", gotQuery)
		}
	})
}

// TestPolicyWriteToolsForwardMethodAndPath covers the policy grant/role writes:
// grants.create POSTs to /grants, roles.upsert PUTs to /roles, and the grant
// principal_type enum is surfaced.
func TestPolicyWriteToolsForwardMethodAndPath(t *testing.T) {
	var gotMethod, gotPath string
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"grant-1"}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Policy: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	t.Run("grants.create POSTs to /grants", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "policy.grants.create", "arguments": map[string]any{
			"principal_type": "HUMAN", "principal_id": "user-1", "scopes": []any{"inference:invoke"},
		}})
		if gotMethod != http.MethodPost || gotPath != "/api/v1/policy/grants" {
			t.Errorf("grants.create hit %s %s", gotMethod, gotPath)
		}
		if gotBody["principal_type"] != "HUMAN" {
			t.Errorf("principal_type not forwarded: %v", gotBody)
		}
	})

	t.Run("grants.create rejects an invalid principal_type via the enum", func(t *testing.T) {
		got := call("tools/call", map[string]any{"name": "policy.grants.create", "arguments": map[string]any{
			"principal_type": "ROOT", "principal_id": "x", "scopes": []any{"inference:invoke"},
		}})
		res, _ := got["result"].(map[string]any)
		text, _ := res["content"].([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(text, "enum") {
			t.Errorf("expected an enum validation error for principal_type=ROOT, got %q", text)
		}
	})

	t.Run("grants.create refuses AGENT, SERVICE and PAT via the enum", func(t *testing.T) {
		for _, pt := range []string{"AGENT", "SERVICE", "PAT"} {
			got := call("tools/call", map[string]any{"name": "policy.grants.create", "arguments": map[string]any{
				"principal_type": pt, "principal_id": "x", "scopes": []any{"inference:invoke"},
			}})
			res, _ := got["result"].(map[string]any)
			text, _ := res["content"].([]any)[0].(map[string]any)["text"].(string)
			if !strings.Contains(text, "enum") {
				t.Errorf("principal_type=%s: expected an enum validation error, got %q", pt, text)
			}
		}
	})

	t.Run("grants.create principal_type enum is exactly HUMAN", func(t *testing.T) {
		if len(humanPrincipalTypes) != 1 || humanPrincipalTypes[0] != "HUMAN" {
			t.Errorf("humanPrincipalTypes = %v, want [HUMAN]", humanPrincipalTypes)
		}
		got := call("tools/list", map[string]any{})
		res, _ := got["result"].(map[string]any)
		tools, _ := res["tools"].([]any)
		for _, raw := range tools {
			tool, _ := raw.(map[string]any)
			if tool["name"] != "policy.grants.create" {
				continue
			}
			schema, _ := tool["inputSchema"].(map[string]any)
			props, _ := schema["properties"].(map[string]any)
			pt, _ := props["principal_type"].(map[string]any)
			enum, _ := pt["enum"].([]any)
			if len(enum) != 1 || enum[0] != "HUMAN" {
				t.Errorf("policy.grants.create principal_type enum = %v, want [HUMAN]", enum)
			}
			return
		}
		t.Error("policy.grants.create not listed")
	})

	t.Run("roles.upsert PUTs to /roles", func(t *testing.T) {
		call("tools/call", map[string]any{"name": "policy.roles.upsert", "arguments": map[string]any{
			"role": "analyst", "scopes": []any{"agents:types:read"},
		}})
		if gotMethod != http.MethodPut || gotPath != "/api/v1/policy/roles" {
			t.Errorf("roles.upsert hit %s %s, want PUT /api/v1/policy/roles", gotMethod, gotPath)
		}
	})
}

// TestToolForwardsCallerTokenAndReturnsJSON exercises the whole Phase 1 vertical:
// a tools/call over Streamable HTTP → the kit's caller-token passthrough → the
// korajson forwarder → a backend, asserting (a) the backend received the
// caller's bearer, (b) it was the right path, and (c) the backend JSON is
// returned to the caller verbatim.
func TestToolForwardsCallerTokenAndReturnsJSON(t *testing.T) {
	var gotAuth, gotPath string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"agent_types":[{"slug":"reviewer"}]}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()

	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	got := call("tools/call", map[string]any{"name": "agents.list", "arguments": map[string]any{}})

	if gotAuth != "Bearer caller-abc" {
		t.Errorf("backend did not receive the caller's token; got Authorization %q", gotAuth)
	}
	if gotPath != "/api/v1/agent-types" {
		t.Errorf("tool called wrong backend path: %q", gotPath)
	}
	result, _ := got["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("no content in tool result: %v", got)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"reviewer"`) {
		t.Errorf("backend JSON not returned to caller; got %q", text)
	}
	// The payload must live in text content only. If the tool emits a
	// structuredContent object, clients that prefer it (e.g. Claude Code) surface
	// that instead of the text — which for our text-only tools would be empty.
	if sc, ok := result["structuredContent"]; ok {
		t.Errorf("result must not carry structuredContent (clients surface it over text); got %v", sc)
	}
}

// A delegated caller's delegation token reaches every backend with its bearer.
// An autonomous caller sends none.
func TestToolForwardsCallerDelegation(t *testing.T) {
	tools := []string{"agents.list", "models.list", "policy.grants.list", "triggers.list", "identity.users.list"}
	for _, delegation := range []string{"delegation-xyz", ""} {
		for _, tool := range tools {
			t.Run(tool+"/"+delegation, func(t *testing.T) {
				var hit bool
				var gotAuth, gotDelegation string
				backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					hit = true
					gotAuth, gotDelegation = r.Header.Get("Authorization"), r.Header.Get(mw.DelegationTokenHeader)
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{}`))
				}))
				defer backend.Close()

				b := Backends{Agents: backend.URL, Policy: backend.URL, Inference: backend.URL, Identity: backend.URL, Triggers: backend.URL}
				gw := httptest.NewServer(mcpkit.NewController("/mcp", NewServer(b, korajson.NewClient(logging.NewLogger()), testBrand)).Handler())
				defer gw.Close()

				call := mcpCallerAs(t, gw.URL, delegation)
				call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
				call("tools/call", map[string]any{"name": tool, "arguments": map[string]any{}})

				if !hit {
					t.Fatalf("%s did not reach a backend", tool)
				}
				if gotAuth != "Bearer caller-abc" {
					t.Errorf("Authorization = %q, want the caller's bearer", gotAuth)
				}
				if gotDelegation != delegation {
					t.Errorf("delegation = %q, want %q", gotDelegation, delegation)
				}
			})
		}
	}
}

// TestToolsDeclareNoRequires locks that no kora tool confers a platform scope:
// each tool's scope only lets the caller call it, and the platform checks its own
// permission. It also checks every tool names a resource for the no-access error.
func TestToolsDeclareNoRequires(t *testing.T) {
	srv := NewServer(Backends{}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	count := 0
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		resp := call("tools/list", params)
		result, _ := resp["result"].(map[string]any)
		for _, rt := range asSlice(result["tools"]) {
			tm, _ := rt.(map[string]any)
			name, _ := tm["name"].(string)
			count++
			if m, _ := tm["_meta"].(map[string]any); m["kora/requires"] != nil {
				t.Errorf("%s declares _meta requires %v; kora tools must confer nothing", name, m["kora/requires"])
			}
			if text := noAccess(name, nil).Content[0].(*sdk.TextContent).Text; strings.Contains(text, "this resource") {
				t.Errorf("%s has no accessNouns entry: %q", name, text)
			}
		}
		cursor, _ = result["nextCursor"].(string)
		if cursor == "" {
			break
		}
	}
	if count < 50 {
		t.Fatalf("expected the full tool surface (50+ tools), got %d", count)
	}
}

func asSlice(v any) []any { s, _ := v.([]any); return s }

func TestNoAccessCarriesBusinessReasons(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"policy deny", &korajson.ForbiddenError{Message: "deny:no_matching_grant"}, "You do not have access to runs."},
		{"no message", &korajson.ForbiddenError{}, "You do not have access to runs."},
		{"business rule", &korajson.ForbiddenError{Message: "runs can only be started by a person"},
			"You do not have access to runs. The platform said: runs can only be started by a person"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := noAccess("runs.start", tc.err).Content[0].(*sdk.TextContent).Text; got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPlatformForbiddenNamesTheResource locks that a platform 403 surfaces as a
// plain no-access sentence, never an empty list or the upstream body.
func TestPlatformForbiddenNamesTheResource(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"deny:no_matching_grant"}`))
	}))
	defer backend.Close()
	b := Backends{Agents: backend.URL, Triggers: backend.URL, Policy: backend.URL, Identity: backend.URL, Inference: backend.URL, Events: backend.URL, Skills: backend.URL}
	srv := NewServer(b, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	cases := []struct{ tool, want string }{
		{"triggers.list", "You do not have access to triggers."},
		{"agents.environments.list", "You do not have access to agent environments."},
		{"budgets.tenant.get", "You do not have access to budgets."},
		{"policy.roles.list", "You do not have access to policy roles."},
		{"identity.users.list", "You do not have access to the user directory."},
		{"events.list", "You do not have access to platform events."},
		{"skills.marketplaces.list", "You do not have access to skills."},
		{"skills.list", "You do not have access to skills."},
		{"skills.bundles.list", "You do not have access to skill bundles."},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			resp := call("tools/call", map[string]any{"name": tc.tool, "arguments": map[string]any{}})
			result, _ := resp["result"].(map[string]any)
			content := asSlice(result["content"])
			if result["isError"] != true || len(content) != 1 {
				t.Fatalf("result = %v, want one error content", result)
			}
			if text, _ := content[0].(map[string]any)["text"].(string); text != tc.want {
				t.Errorf("text = %q, want %q", text, tc.want)
			}
		})
	}
}

// TestRunsStartSlugLookupForbidden locks that a 403 during the slug lookup gets
// the plain no-access sentence, not the raw policy reason.
func TestRunsStartSlugLookupForbidden(t *testing.T) {
	var posted bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			posted = true
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"deny:no_matching_grant"}`))
	}))
	defer backend.Close()
	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	resp := call("tools/call", map[string]any{"name": "runs.start", "arguments": map[string]any{"agent_slug": "reporter"}})
	result, _ := resp["result"].(map[string]any)
	content := asSlice(result["content"])
	if result["isError"] != true || len(content) != 1 {
		t.Fatalf("result = %v, want one error content", result)
	}
	if text, _ := content[0].(map[string]any)["text"].(string); text != "You do not have access to runs." {
		t.Errorf("text = %q, want the no-access sentence", text)
	}
	if posted {
		t.Error("start POSTed after the lookup was forbidden")
	}
}

// mcpCaller returns a function that issues a JSON-RPC request to the MCP gateway
// over Streamable HTTP with a fixed caller token, parsing the SSE `data:` frame
// (or a bare JSON body) into the response map.
func mcpCaller(t *testing.T, baseURL string) func(method string, params any) map[string]any {
	return mcpCallerAs(t, baseURL, "")
}

// mcpCallerAs is mcpCaller with a delegation token on every request, as the tool
// gateway sends for a delegated run. An empty delegation sends none.
func mcpCallerAs(t *testing.T, baseURL, delegation string) func(method string, params any) map[string]any {
	return func(method string, params any) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer caller-abc")
		if delegation != "" {
			req.Header.Set(mw.DelegationTokenHeader, delegation)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		defer func() { _ = resp.Body.Close() }()
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(resp.Body)
		for line := range strings.SplitSeq(buf.String(), "\n") {
			if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:"); ok {
				var m map[string]any
				if json.Unmarshal([]byte(strings.TrimSpace(data)), &m) == nil && m["id"] != nil {
					return m
				}
			}
		}
		var m map[string]any
		_ = json.Unmarshal(buf.Bytes(), &m)
		return m
	}
}

// TestListToolsMapTimeWindowAndPayloadParams checks runs.list and
// triggers.deliveries.list forward their time bounds and payload option.
func TestListToolsMapTimeWindowAndPayloadParams(t *testing.T) {
	var gotPath string
	var gotQuery url.Values
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL, Triggers: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	call("tools/call", map[string]any{"name": "runs.list", "arguments": map[string]any{
		"created_after": "2026-01-01T00:00:00Z", "created_before": "2026-01-02T00:00:00Z",
	}})
	if gotPath != "/api/v1/runs" || gotQuery.Get("created_after") != "2026-01-01T00:00:00Z" || gotQuery.Get("created_before") != "2026-01-02T00:00:00Z" {
		t.Errorf("runs.list hit %q?%v", gotPath, gotQuery)
	}

	call("tools/call", map[string]any{"name": "triggers.deliveries.list", "arguments": map[string]any{
		"received_after": "2026-01-01T00:00:00Z", "cursor": "next-page", "omit_payload": true,
	}})
	if gotPath != "/api/v1/trigger-deliveries" || gotQuery.Get("received_after") != "2026-01-01T00:00:00Z" ||
		gotQuery.Get("cursor") != "next-page" || gotQuery.Get("omit_payload") != "true" {
		t.Errorf("triggers.deliveries.list hit %q?%v", gotPath, gotQuery)
	}

	call("tools/call", map[string]any{"name": "triggers.deliveries.list", "arguments": map[string]any{}})
	if gotQuery.Has("omit_payload") || gotQuery.Has("received_after") {
		t.Errorf("unset options were forwarded: %v", gotQuery)
	}
}

// The person filters, the Integration reads and the started-by usage read reach their routes.
func TestIntegrationAndPersonTools(t *testing.T) {
	var gotPath string
	var gotQuery url.Values
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL, Triggers: backend.URL, Inference: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	for _, tc := range []struct {
		tool  string
		args  map[string]any
		path  string
		query string
	}{
		{"runs.list", map[string]any{"started_by_user": "me"}, "/api/v1/runs", "started_by_user=me"},
		{"triggers.deliveries.list", map[string]any{"sender_user": "usr-1"}, "/api/v1/trigger-deliveries", "sender_user=usr-1"},
		{"integrations.list", map[string]any{}, "/api/v1/integrations", ""},
		{"integrations.get", map[string]any{"name": "github-example-org"}, "/api/v1/integrations/github-example-org", ""},
		{"analytics.started_by", map[string]any{"days": 7}, "/v1/analytics/started-by", "days=7"},
		{"analytics.started_by", map[string]any{}, "/v1/analytics/started-by", ""},
	} {
		gotPath, gotQuery = "", nil
		call("tools/call", map[string]any{"name": tc.tool, "arguments": tc.args})
		if gotPath != tc.path || gotQuery.Encode() != tc.query {
			t.Errorf("%s %v hit %q?%s, want %q?%s", tc.tool, tc.args, gotPath, gotQuery.Encode(), tc.path, tc.query)
		}
	}
}

// TestTriggerCoalesceForwarding covers coalesce on trigger create and update:
// the setting reaches the triggers backend under the documented names, and an
// empty object, which removes it, is forwarded rather than dropped.
func TestTriggerCoalesceForwarding(t *testing.T) {
	var gotBody map[string]any
	triggers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody = nil
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer triggers.Close()

	srv := NewServer(Backends{Triggers: triggers.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	coalesce := map[string]any{"key": "{{ repository.full_name }}#{{ pull_request.number }}", "window_seconds": 30}
	call("tools/call", map[string]any{"name": "triggers.create", "arguments": map[string]any{
		"source_id": "src-1", "name": "t", "event_type": "pull_request", "coalesce": coalesce,
	}})
	got, _ := gotBody["coalesce"].(map[string]any)
	if got["key"] != coalesce["key"] || got["window_seconds"] != float64(30) {
		t.Errorf("create did not forward coalesce: %v", gotBody["coalesce"])
	}

	gotBody = nil
	call("tools/call", map[string]any{"name": "triggers.update", "arguments": map[string]any{"id": "t-1", "coalesce": coalesce}})
	if got, _ := gotBody["coalesce"].(map[string]any); got["window_seconds"] != float64(30) {
		t.Errorf("update did not forward coalesce: %v", gotBody["coalesce"])
	}

	gotBody = nil
	call("tools/call", map[string]any{"name": "triggers.update", "arguments": map[string]any{"id": "t-1", "coalesce": map[string]any{}}})
	if _, ok := gotBody["coalesce"]; !ok {
		t.Errorf("an empty coalesce object was dropped from the update, so it could not remove the setting: %v", gotBody)
	}

	gotBody = nil
	call("tools/call", map[string]any{"name": "triggers.update", "arguments": map[string]any{"id": "t-1", "name": "renamed"}})
	if _, ok := gotBody["coalesce"]; ok {
		t.Errorf("an update that did not mention coalesce carried it: %v", gotBody["coalesce"])
	}
}

// TestServerReadsTheBrand checks the server name and tool descriptions use the brand.
func TestServerReadsTheBrand(t *testing.T) {
	srv := NewServer(Backends{}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)

	init := call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	info, _ := init["result"].(map[string]any)["serverInfo"].(map[string]any)
	if info["name"] != "Acme" {
		t.Errorf("serverInfo.name = %v, want Acme", info["name"])
	}

	list := call("tools/list", map[string]any{})
	tools, _ := list["result"].(map[string]any)["tools"].([]any)
	descriptions := map[string]string{}
	for _, tt := range tools {
		m, _ := tt.(map[string]any)
		name, _ := m["name"].(string)
		desc, _ := m["description"].(string)
		descriptions[name] = desc
	}
	for _, name := range []string{"agents.create", "agents.sandbox_images.list", "models.list"} {
		if _, ok := descriptions[name]; !ok {
			t.Fatalf("%s not in tools/list", name)
		}
	}
	for _, name := range []string{"agents.create", "agents.sandbox_images.list", "models.list"} {
		if !strings.Contains(descriptions[name], "Acme") {
			t.Errorf("%s description does not name the brand: %q", name, descriptions[name])
		}
	}
}

// testBrand is a name no default produces, so text carrying it proves injection.
var testBrand = brand.MustNew("Acme")

// TestVirtualModelWriteRefusalsSurfaceTheMessage locks that the catalog's
// authoring refusals reach the model with the platform's message.
func TestVirtualModelWriteRefusalsSurfaceTheMessage(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusForbidden, `{"code":"api_authoring_disabled","message":"virtual model authoring through the API is disabled on this platform"}`,
			"The platform said: virtual model authoring through the API is disabled on this platform"},
		{http.StatusConflict, `{"code":"managed_by_resource","message":"virtual model is managed by a VirtualModel resource; change the resource instead"}`,
			"virtual model is managed by a VirtualModel resource; change the resource instead"},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer backend.Close()
			srv := NewServer(Backends{Inference: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
			gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
			defer gw.Close()
			call := mcpCaller(t, gw.URL)
			call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

			resp := call("tools/call", map[string]any{"name": "models.virtual.delete", "arguments": map[string]any{"id": "vm-1"}})
			result, _ := resp["result"].(map[string]any)
			content := asSlice(result["content"])
			if result["isError"] != true || len(content) != 1 {
				t.Fatalf("result = %v, want one error content", result)
			}
			if text, _ := content[0].(map[string]any)["text"].(string); !strings.Contains(text, tc.want) {
				t.Errorf("text = %q, want it to contain %q", text, tc.want)
			}
		})
	}
}

// TestEventToolsForwardFiltersAndPath checks events.list forwards every filter,
// with type, agent and principal repeated, and events.get reads one event by id.
func TestEventToolsForwardFiltersAndPath(t *testing.T) {
	var gotPath, gotAuth string
	var gotQuery url.Values
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery, gotAuth = r.URL.Path, r.URL.Query(), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"events":[],"next_cursor":null}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Events: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	call("tools/call", map[string]any{"name": "events.list", "arguments": map[string]any{
		"category": []string{"agents.run", "policy.grant"}, "type": []string{"agents.run.failed.v1", "agents.run.completed.v1"},
		"agent": []string{"triage", "reviewer"}, "principal": []string{"user-1"},
		"run_id": "7d0f0d7e-2a8e-4f7c-9d55-0a4b8e0c1f00", "before": "90", "after": "2026-11-01T00:00:00Z",
		"q": "triage", "cursor": "next-page", "limit": 20,
	}})
	want := url.Values{
		"category": {"agents.run", "policy.grant"}, "type": {"agents.run.failed.v1", "agents.run.completed.v1"},
		"agent": {"triage", "reviewer"}, "principal": {"user-1"},
		"run_id": {"7d0f0d7e-2a8e-4f7c-9d55-0a4b8e0c1f00"}, "before": {"90"}, "after": {"2026-11-01T00:00:00Z"},
		"q": {"triage"}, "cursor": {"next-page"}, "limit": {"20"},
	}
	if gotPath != "/v1/events" || !reflect.DeepEqual(gotQuery, want) {
		t.Errorf("events.list hit %q?%v, want /v1/events?%v", gotPath, gotQuery, want)
	}
	if gotAuth != "Bearer caller-abc" {
		t.Errorf("events.list did not forward the caller token; got %q", gotAuth)
	}

	call("tools/call", map[string]any{"name": "events.list", "arguments": map[string]any{}})
	if len(gotQuery) != 0 {
		t.Errorf("unset filters were forwarded: %v", gotQuery)
	}

	const id = "0b6f8a52-3c1e-4d7a-9f2b-5e8c1d4a7b90"
	call("tools/call", map[string]any{"name": "events.get", "arguments": map[string]any{"id": id}})
	if gotPath != "/v1/events/"+id {
		t.Errorf("events.get hit %q, want /v1/events/%s", gotPath, id)
	}

	call("tools/call", map[string]any{"name": "events.types", "arguments": map[string]any{}})
	if gotPath != "/v1/events/types" {
		t.Errorf("events.types hit %q, want /v1/events/types", gotPath)
	}
	call("tools/call", map[string]any{"name": "events.types", "arguments": map[string]any{"type": "agents.run.failed.v1"}})
	if gotPath != "/v1/events/types/agents.run.failed.v1" {
		t.Errorf("events.types(type) hit %q, want /v1/events/types/agents.run.failed.v1", gotPath)
	}
	gotPath = ""
	resp := call("tools/call", map[string]any{"name": "events.types", "arguments": map[string]any{"type": "../stream"}})
	if result, _ := resp["result"].(map[string]any); result["isError"] != true || gotPath != "" {
		t.Errorf("events.types(../stream) = %v and hit %q, want an error result and no backend call", result, gotPath)
	}

	// A non-UUID id never reaches the backend, where "stream" would open the event stream.
	for _, bad := range []string{"", "stream"} {
		gotPath = ""
		resp := call("tools/call", map[string]any{"name": "events.get", "arguments": map[string]any{"id": bad}})
		if result, _ := resp["result"].(map[string]any); result["isError"] != true || gotPath != "" {
			t.Errorf("events.get(%q) = %v and hit %q, want an error result and no backend call", bad, result, gotPath)
		}
	}
}

// agents.update forwards a max_concurrent_runs of 0, and the API's refusal reaches the caller.
func TestUpdateSurfacesMaxConcurrentRunsRefusal(t *testing.T) {
	var gotBody map[string]any
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"invalid_field","message":"max_concurrent_runs must be at least 1"}`))
	}))
	defer backend.Close()
	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	resp := call("tools/call", map[string]any{"name": "agents.update", "arguments": map[string]any{"agent_type_id": "at-9", "max_concurrent_runs": 0}})
	if v, ok := gotBody["max_concurrent_runs"]; !ok || v != float64(0) {
		t.Errorf("forwarded body %v, want max_concurrent_runs 0", gotBody)
	}
	result, _ := resp["result"].(map[string]any)
	content := asSlice(result["content"])
	if result["isError"] != true || len(content) != 1 {
		t.Fatalf("result = %v, want one error content", result)
	}
	if text, _ := content[0].(map[string]any)["text"].(string); !strings.Contains(text, "max_concurrent_runs must be at least 1") {
		t.Errorf("text = %q, want the API's refusal", text)
	}
}

// TestGraderToolsForwardToRESTPaths checks graders.list and graders.get return the REST
// bodies unchanged, that runs.list forwards the grade filters, and that a not-found from
// the agents service reaches the caller as a tool error.
func TestGraderToolsForwardToRESTPaths(t *testing.T) {
	var gotPath string
	var gotQuery url.Values
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "at-hidden"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","message":"agent type not found"}`))
		case strings.HasSuffix(r.URL.Path, "/graders"):
			_, _ = w.Write([]byte(`{"graders":[{"name":"quality"}]}`))
		case strings.Contains(r.URL.Path, "/graders/"):
			_, _ = w.Write([]byte(`{"name":"quality","questions":[]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer backend.Close()

	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	text := func(resp map[string]any) (string, bool) {
		res, _ := resp["result"].(map[string]any)
		content, _ := res["content"].([]any)
		if len(content) == 0 {
			return "", true
		}
		first, _ := content[0].(map[string]any)
		s, _ := first["text"].(string)
		isErr, _ := res["isError"].(bool)
		return s, isErr
	}

	body, isErr := text(call("tools/call", map[string]any{"name": "graders.list", "arguments": map[string]any{"agent_type_id": "at-1"}}))
	if gotPath != "/api/v1/agent-types/at-1/graders" || isErr || body != `{"graders":[{"name":"quality"}]}` {
		t.Errorf("graders.list hit %q, err=%v, body %q", gotPath, isErr, body)
	}

	body, isErr = text(call("tools/call", map[string]any{"name": "graders.get", "arguments": map[string]any{"agent_type_id": "at-1", "name": "quality"}}))
	if gotPath != "/api/v1/agent-types/at-1/graders/quality" || isErr || body != `{"name":"quality","questions":[]}` {
		t.Errorf("graders.get hit %q, err=%v, body %q", gotPath, isErr, body)
	}

	call("tools/call", map[string]any{"name": "runs.list", "arguments": map[string]any{"grader": "quality", "question": "q1", "verdict": "fail"}})
	if gotPath != "/api/v1/runs" || gotQuery.Get("grader") != "quality" || gotQuery.Get("question") != "q1" || gotQuery.Get("verdict") != "fail" {
		t.Errorf("runs.list hit %q?%v", gotPath, gotQuery)
	}
	call("tools/call", map[string]any{"name": "runs.list", "arguments": map[string]any{}})
	if gotQuery.Has("grader") || gotQuery.Has("question") || gotQuery.Has("verdict") {
		t.Errorf("unset grade filters were forwarded: %v", gotQuery)
	}

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"graders.list", map[string]any{"agent_type_id": "at-hidden"}},
		{"graders.get", map[string]any{"agent_type_id": "at-hidden", "name": "quality"}},
	} {
		msg, isErr := text(call("tools/call", map[string]any{"name": tc.tool, "arguments": tc.args}))
		if !isErr || !strings.Contains(msg, "not found") {
			t.Errorf("%s for an agent the caller cannot see: isError=%v, %q", tc.tool, isErr, msg)
		}
	}
}

func TestSkillToolsForwardMethodPathAndQuery(t *testing.T) {
	var gotMethod, gotPath, gotAuth string
	var gotQuery url.Values
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotQuery, gotAuth = r.Method, r.URL.Path, r.URL.Query(), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer backend.Close()

	srv := NewServer(Backends{Skills: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	cases := []struct {
		tool  string
		args  map[string]any
		path  string
		query url.Values
	}{
		{"skills.marketplaces.list", map[string]any{}, "/v1/marketplaces", url.Values{}},
		{"skills.list", map[string]any{}, "/v1/marketplaces/skills", url.Values{}},
		{"skills.list", map[string]any{"marketplace": "team-skills", "search": "pdf", "offset": 20, "limit": 5},
			"/v1/marketplaces/skills", url.Values{"marketplace": {"team-skills"}, "search": {"pdf"}, "offset": {"20"}, "limit": {"5"}}},
		{"skills.list", map[string]any{"limit": 100}, "/v1/marketplaces/skills", url.Values{"limit": {"20"}}},
		{"skills.get", map[string]any{"marketplace": "team-skills", "path": "skills/pdf"},
			"/v1/marketplaces/team-skills/skills/skills/pdf", url.Values{}},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			call("tools/call", map[string]any{"name": tc.tool, "arguments": tc.args})
			if gotMethod != http.MethodGet || gotPath != tc.path || !reflect.DeepEqual(gotQuery, tc.query) {
				t.Errorf("%s hit %s %s?%v, want GET %s?%v", tc.tool, gotMethod, gotPath, gotQuery, tc.path, tc.query)
			}
			if gotAuth != "Bearer caller-abc" {
				t.Errorf("%s did not forward the caller token; got %q", tc.tool, gotAuth)
			}
		})
	}
}

func TestSkillGetRouteRejectsDotSegments(t *testing.T) {
	for _, a := range []skillsGetArgs{
		{Marketplace: "m", Path: "../../../internal/v1/bundles"},
		{Marketplace: "m", Path: "skills/./pdf"},
		{Marketplace: "..", Path: "skills/pdf"},
		{Marketplace: "", Path: "skills/pdf"},
		{Marketplace: "m", Path: "skills//pdf"},
		{Marketplace: "m", Path: ""},
	} {
		if _, _, err := skillGetRoute(a); err == nil {
			t.Errorf("skillGetRoute(%+v) = nil error, want refusal", a)
		}
	}
	tmpl, params, err := skillGetRoute(skillsGetArgs{Marketplace: "m", Path: "/skills/pdf/"})
	if err != nil || tmpl != "/v1/marketplaces/{marketplace}/skills/{segment}/{segment}" || !reflect.DeepEqual(params, []string{"m", "skills", "pdf"}) {
		t.Errorf("got %q %v %v", tmpl, params, err)
	}
}

func TestSkillsGetRefusesDotSegmentsWithoutBackendCall(t *testing.T) {
	var hits int
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()
	srv := NewServer(Backends{Skills: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	resp := call("tools/call", map[string]any{"name": "skills.get", "arguments": map[string]any{"marketplace": "m", "path": "../../../internal/v1/bundles"}})
	result, _ := resp["result"].(map[string]any)
	if result["isError"] != true {
		t.Errorf("result = %v, want an error result", result)
	}
	if hits != 0 {
		t.Errorf("backend got %d requests, want none", hits)
	}
}

func TestSkillsGetForbiddenNamesTheResource(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"deny:no_matching_grant"}`))
	}))
	defer backend.Close()
	srv := NewServer(Backends{Skills: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	resp := call("tools/call", map[string]any{"name": "skills.get", "arguments": map[string]any{"marketplace": "m", "path": "skills/pdf"}})
	result, _ := resp["result"].(map[string]any)
	content := asSlice(result["content"])
	if result["isError"] != true || len(content) != 1 {
		t.Fatalf("result = %v, want one error content", result)
	}
	if text, _ := content[0].(map[string]any)["text"].(string); text != "You do not have access to skills." {
		t.Errorf("text = %q", text)
	}
}

func bundleToolCaller(t *testing.T, h http.HandlerFunc) func(string, map[string]any) map[string]any {
	t.Helper()
	backend := httptest.NewServer(h)
	t.Cleanup(backend.Close)
	srv := NewServer(Backends{Skills: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	t.Cleanup(gw.Close)
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	return func(tool string, args map[string]any) map[string]any {
		return call("tools/call", map[string]any{"name": tool, "arguments": args})
	}
}

func TestSkillBundleToolsForwardMethodPathAndBody(t *testing.T) {
	var gotMethod, gotPath, gotBody, gotAuth string
	call := bundleToolCaller(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotMethod, gotPath, gotBody, gotAuth = r.Method, r.URL.Path, strings.TrimSpace(string(b)), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	ref := map[string]any{"marketplace": "team-skills", "path": "skills/pdf"}
	cases := []struct {
		name   string
		tool   string
		args   map[string]any
		method string
		path   string
		body   string
	}{
		{"list", "skills.bundles.list", map[string]any{}, "GET", "/v1/bundles", ""},
		{"get", "skills.bundles.get", map[string]any{"slug": "docs"}, "GET", "/v1/bundles/docs", ""},
		{"create", "skills.bundles.create", map[string]any{"slug": "docs", "name": "Docs", "description": "d", "skills": []any{ref}},
			"POST", "/v1/bundles", `{"slug":"docs","name":"Docs","description":"d","skills":[{"marketplace":"team-skills","path":"skills/pdf"}]}`},
		{"update name", "skills.bundles.update", map[string]any{"slug": "docs", "name": "New"}, "PATCH", "/v1/bundles/docs", `{"name":"New"}`},
		{"update replace", "skills.bundles.update", map[string]any{"slug": "docs", "skills": []any{ref}},
			"PATCH", "/v1/bundles/docs", `{"skills":[{"marketplace":"team-skills","path":"skills/pdf"}]}`},
		{"update add remove", "skills.bundles.update", map[string]any{"slug": "docs", "add_skills": []any{ref}, "remove_skills": []any{ref}},
			"PATCH", "/v1/bundles/docs",
			`{"add_skills":[{"marketplace":"team-skills","path":"skills/pdf"}],"remove_skills":[{"marketplace":"team-skills","path":"skills/pdf"}]}`},
		{"delete", "skills.bundles.delete", map[string]any{"slug": "docs"}, "DELETE", "/v1/bundles/docs", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := call(tc.tool, tc.args)
			if r, _ := resp["result"].(map[string]any); r["isError"] == true {
				t.Fatalf("result = %v", r)
			}
			if gotMethod != tc.method || gotPath != tc.path {
				t.Errorf("hit %s %s, want %s %s", gotMethod, gotPath, tc.method, tc.path)
			}
			if gotBody != tc.body {
				t.Errorf("body = %s, want %s", gotBody, tc.body)
			}
			if gotAuth != "Bearer caller-abc" {
				t.Errorf("auth = %q", gotAuth)
			}
		})
	}
}

func TestSkillBundleToolsRefuseBadInputWithoutBackendCall(t *testing.T) {
	var hits int
	call := bundleToolCaller(t, func(w http.ResponseWriter, _ *http.Request) { hits++ })
	ref := []any{map[string]any{"marketplace": "m", "path": "p"}}
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"skills.bundles.get", map[string]any{"slug": ".."}},
		{"skills.bundles.get", map[string]any{"slug": "a/b"}},
		{"skills.bundles.delete", map[string]any{"slug": ""}},
		{"skills.bundles.create", map[string]any{"slug": "Bad", "name": "x"}},
		{"skills.bundles.create", map[string]any{"slug": "ok"}},
		{"skills.bundles.create", map[string]any{"slug": "ok", "name": "x", "skills": []any{}}},
		{"skills.bundles.update", map[string]any{"slug": "ok"}},
		{"skills.bundles.update", map[string]any{"slug": "ok", "add_skills": []any{}}},
		{"skills.bundles.update", map[string]any{"slug": "ok", "skills": []any{}}},
		{"skills.bundles.update", map[string]any{"slug": "ok", "skills": ref, "remove_skills": ref}},
		{"skills.bundles.update", map[string]any{"slug": "ok", "skills": []any{}, "add_skills": ref}},
		{"skills.bundles.update", map[string]any{"slug": "ok", "skills": ref, "add_skills": ref}},
	} {
		resp := call(tc.tool, tc.args)
		if r, _ := resp["result"].(map[string]any); r["isError"] != true {
			t.Errorf("%s %v: result = %v, want error", tc.tool, tc.args, r)
		}
	}
	if hits != 0 {
		t.Errorf("backend got %d requests, want none", hits)
	}
}

func TestSkillBundleToolsDeclaredRefusalIsToolError(t *testing.T) {
	call := bundleToolCaller(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":"managed_by_resource","message":"this item is managed by a declarative resource; change the resource instead"}`))
	})
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"skills.bundles.update", map[string]any{"slug": "docs", "name": "x"}},
		{"skills.bundles.delete", map[string]any{"slug": "docs"}},
	} {
		resp := call(tc.tool, tc.args)
		result, _ := resp["result"].(map[string]any)
		content := asSlice(result["content"])
		if result["isError"] != true || len(content) != 1 {
			t.Fatalf("%s: result = %v, want one error content", tc.tool, result)
		}
		if text, _ := content[0].(map[string]any)["text"].(string); !strings.Contains(text, "managed by a declarative resource") {
			t.Errorf("%s: text = %q", tc.tool, text)
		}
	}
}

func TestSkillBundleToolsForbiddenNamesTheResource(t *testing.T) {
	call := bundleToolCaller(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"deny:no_matching_grant"}`))
	})
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"skills.bundles.list", map[string]any{}},
		{"skills.bundles.get", map[string]any{"slug": "docs"}},
		{"skills.bundles.create", map[string]any{"slug": "docs", "name": "Docs", "skills": []any{map[string]any{"marketplace": "m", "path": "p"}}}},
		{"skills.bundles.update", map[string]any{"slug": "docs", "name": "x"}},
		{"skills.bundles.delete", map[string]any{"slug": "docs"}},
	} {
		resp := call(tc.tool, tc.args)
		result, _ := resp["result"].(map[string]any)
		content := asSlice(result["content"])
		if result["isError"] != true || len(content) != 1 {
			t.Fatalf("%s: result = %v, want one error content", tc.tool, result)
		}
		if text, _ := content[0].(map[string]any)["text"].(string); text != "You do not have access to skill bundles." {
			t.Errorf("%s: text = %q", tc.tool, text)
		}
	}
}

func TestShapeBundleList(t *testing.T) {
	var bs []string
	for i := range 130 {
		bs = append(bs, fmt.Sprintf(`{"slug":"b%d","name":"B%d","description":"long","source":"api","skills":[{"name":"a"},{"name":"b"}]}`, i, i))
	}
	body := json.RawMessage(`{"bundles":[` + strings.Join(bs, ",") + `]}`)
	cases := []struct {
		name            string
		offset, limit   int
		wantLen         int
		wantLimit       int
		wantErr         bool
		raw             json.RawMessage
		wantFailuresKey bool
	}{
		{name: "defaults", wantLen: 20, wantLimit: 20},
		{name: "clamped", limit: 500, wantLen: 100, wantLimit: 100},
		{name: "offset past end", offset: 200, limit: 5, wantLen: 0, wantLimit: 5},
		{name: "partial last page", offset: 125, limit: 10, wantLen: 5, wantLimit: 10},
		{name: "negative offset", offset: -1, wantErr: true},
		{name: "negative limit", limit: -1, wantErr: true},
		{name: "malformed", raw: json.RawMessage(`not json`), wantErr: true},
		{name: "null failures omitted", raw: json.RawMessage(`{"bundles":[],"failures":null}`), wantLimit: 20},
		{name: "failures kept", raw: json.RawMessage(`{"bundles":[],"failures":[{"marketplace":"m"}]}`), wantLimit: 20, wantFailuresKey: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := body
			if tc.raw != nil {
				in = tc.raw
			}
			out, err := shapeBundleList(in, tc.offset, tc.limit)
			if tc.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]json.RawMessage
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			var page []map[string]any
			if err := json.Unmarshal(got["bundles"], &page); err != nil {
				t.Fatal(err)
			}
			if len(page) != tc.wantLen {
				t.Fatalf("page len = %d, want %d", len(page), tc.wantLen)
			}
			for _, b := range page {
				if _, ok := b["description"]; ok {
					t.Fatal("summary carries description")
				}
				if b["skill_count"] != float64(2) {
					t.Fatalf("skill_count = %v", b["skill_count"])
				}
			}
			if string(got["limit"]) != fmt.Sprint(tc.wantLimit) {
				t.Fatalf("limit = %s, want %d", got["limit"], tc.wantLimit)
			}
			if _, ok := got["failures"]; ok != tc.wantFailuresKey {
				t.Fatalf("failures present = %v, want %v", ok, tc.wantFailuresKey)
			}
		})
	}
}
