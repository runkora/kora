package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// fakeIntegrationUsage answers by MCP server name and records the calls.
type fakeIntegrationUsage struct {
	byServer map[string]integrationUsage
	calls    []string
}

func (f *fakeIntegrationUsage) IntegrationUsage(_ context.Context, tenantID, triggerSource, connection, mcpServer string, _ time.Duration) (integrationUsage, error) {
	f.calls = append(f.calls, tenantID+"|"+triggerSource+"|"+connection+"|"+mcpServer)
	return f.byServer[mcpServer], nil
}

var integrationNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// integrationRegistry is the file the operator renders, in its JSON shape.
const integrationRegistry = `[
  {"tenant_id":"example","name":"github-example-org","uid":"u1","provider":"github","display_name":"example-org",
   "repository":"github.com/example-org/platform-config","trigger_source":"github-example-org","connection":"github-example-org",
   "mcp_server":"github-example-org","webhook_path":"/api/v1/webhooks/s1","ready_since":"2026-12-01T09:00:00Z","fault":null,
   "account_linking":{"client_id":"Iv1.0123","email_matching":false,"external_account":"example-org",
     "authorize_url":"https://github.com/login/oauth/authorize","token_url":"https://github.com/login/oauth/access_token","api_url":"https://api.github.com"}},
  {"tenant_id":"example","name":"slack-engineering","uid":"u2","provider":"slack","display_name":"Engineering","repository":"",
   "trigger_source":"slack-engineering","connection":"","mcp_server":"","webhook_path":"","ready_since":null,
   "fault":{"kind":"needs_setup","reason":"Signing secret is missing","message":"Secret slack-engineering has no key signing-secret."},
   "account_linking":null},
  {"tenant_id":"other","name":"github-other","uid":"u3","provider":"github","display_name":"other","repository":"",
   "trigger_source":"github-other","connection":"github-other","mcp_server":"","webhook_path":"","ready_since":null,"fault":null,"account_linking":null}
]`

func newIntegrationService(t *testing.T, registry string, usage *fakeIntegrationUsage) *IntegrationService {
	t.Helper()
	path := filepath.Join(t.TempDir(), "integrations.json")
	if err := os.WriteFile(path, []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewIntegrationService(path, usage, logging.NewLoggerWithOutput(io.Discard))
	s.now = func() time.Time { return integrationNow }
	return s
}

func TestIntegrationList(t *testing.T) {
	usage := &fakeIntegrationUsage{byServer: map[string]integrationUsage{
		"github-example-org": {Triggers: 5, Agents: 3, ToolsFresh: true},
	}}
	s := newIntegrationService(t, integrationRegistry, usage)
	list, err := s.List(context.Background(), "example")
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(map[string]any{"integrations": list})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"integrations":[` +
		`{"name":"github-example-org","provider":"github","display_name":"example-org","repository":"github.com/example-org/platform-config",` +
		`"trigger_source":"github-example-org","connection":"github-example-org","mcp_server":"github-example-org","webhook_path":"/api/v1/webhooks/s1",` +
		`"account_linking":{"enabled":true,"email_matching":false},"triggers":5,"agents":3},` +
		`{"name":"slack-engineering","provider":"slack","display_name":"Engineering","repository":"",` +
		`"trigger_source":"slack-engineering","connection":"","mcp_server":"","webhook_path":"",` +
		`"account_linking":{"enabled":false,"email_matching":false},"triggers":0,"agents":0,` +
		`"fault":{"kind":"needs_setup","reason":"Signing secret is missing","message":"Secret slack-engineering has no key signing-secret."}}]}`
	if string(got) != want {
		t.Errorf("list JSON =\n%s\nwant\n%s", got, want)
	}
	if len(usage.calls) != 2 || usage.calls[0] != "example|github-example-org|github-example-org|github-example-org" {
		t.Errorf("usage calls = %v, want one per integration of the tenant", usage.calls)
	}

	if list, err := s.List(context.Background(), "nobody"); err != nil || list == nil || len(list) != 0 {
		t.Errorf("List for a tenant with none = %v, %v, want an empty list", list, err)
	}
}

func TestIntegrationGet(t *testing.T) {
	s := newIntegrationService(t, integrationRegistry, &fakeIntegrationUsage{})
	got, err := s.Get(context.Background(), "other", "github-other")
	if err != nil || got.Name != "github-other" {
		t.Errorf("Get = %+v, %v", got, err)
	}
	// Another tenant's integration is not found.
	if _, err := s.Get(context.Background(), "example", "github-other"); !errors.Is(err, ErrIntegrationNotFound) {
		t.Errorf("Get of another tenant's integration = %v, want ErrIntegrationNotFound", err)
	}
	if _, err := s.Get(context.Background(), "example", "ghost"); !errors.Is(err, ErrIntegrationNotFound) {
		t.Errorf("Get of an unknown name = %v, want ErrIntegrationNotFound", err)
	}
}

// failing is reported for a settled integration whose MCP server lists no fresh tool.
func TestIntegrationFailing(t *testing.T) {
	entry := func(mcp string, readySince *time.Time, fault *IntegrationFault) string {
		raw, err := json.Marshal([]integrationRegistryEntry{{
			TenantID: "example", Name: "github-example-org", MCPServer: mcp, ReadySince: readySince, Fault: fault,
		}})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	old, recent := integrationNow.Add(-16*time.Minute), integrationNow.Add(-14*time.Minute)
	operatorFault := &IntegrationFault{Kind: "out_of_sync", Reason: "Name is taken", Message: "m"}
	tests := []struct {
		name     string
		registry string
		fresh    bool
		want     string
	}{
		{"stale tools after the window", entry("srv", &old, nil), false, "failing"},
		{"fresh tools", entry("srv", &old, nil), true, ""},
		{"ready for less than the window", entry("srv", &recent, nil), false, ""},
		{"not ready", entry("srv", nil, nil), false, ""},
		{"no MCP server", entry("", &old, nil), false, ""},
		{"the operator's fault wins", entry("srv", &old, operatorFault), false, "out_of_sync"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := &fakeIntegrationUsage{byServer: map[string]integrationUsage{"srv": {ToolsFresh: tt.fresh}}}
			got, err := newIntegrationService(t, tt.registry, usage).Get(context.Background(), "example", "github-example-org")
			if err != nil {
				t.Fatal(err)
			}
			kind := ""
			if got.Fault != nil {
				kind = got.Fault.Kind
			}
			if kind != tt.want {
				t.Errorf("fault = %+v, want kind %q", got.Fault, tt.want)
			}
		})
	}
}

func TestIntegrationRegistryFile(t *testing.T) {
	logger := logging.NewLoggerWithOutput(io.Discard)
	for _, path := range []string{"", filepath.Join(t.TempDir(), "absent.json")} {
		list, err := NewIntegrationService(path, &fakeIntegrationUsage{}, logger).List(context.Background(), "example")
		if err != nil || len(list) != 0 {
			t.Errorf("path %q: List = %v, %v, want none", path, list, err)
		}
	}
	if _, err := newIntegrationService(t, "{not json", &fakeIntegrationUsage{}).List(context.Background(), "example"); err == nil {
		t.Error("a malformed registry returned no error")
	}
	if list, err := newIntegrationService(t, "", &fakeIntegrationUsage{}).List(context.Background(), "example"); err != nil || len(list) != 0 {
		t.Errorf("an empty registry: List = %v, %v", list, err)
	}
}
