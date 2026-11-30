package agents

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// IntegrationUsage counts the triggers on the declared source and the live
// agents that hold the connection or a tool scope on the MCP server, and
// reports whether the server listed a tool within the window.
func TestPostgres_IntegrationUsage(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	const name = "github-example-org"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := r.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	t.Cleanup(func() {
		for _, table := range []string{"triggers", "webhook_sources", "mcp_tools", "agent_types"} {
			_, _ = r.pool.Exec(ctx, `DELETE FROM `+table+` WHERE tenant_id = ANY($1)`, []string{tenant, tenant + "-other"})
		}
	})

	source := func(tenantID, sourceName, origin string) string {
		id := uuid.NewString()
		exec(`INSERT INTO webhook_sources (id, tenant_id, name, provider, principal_id, secret_ciphertext, source) VALUES ($1, $2, $3, 'github', $4, 'x', $5)`,
			id, tenantID, sourceName, "trigger-source:"+id, origin)
		return id
	}
	trigger := func(tenantID, sourceID string) {
		exec(`INSERT INTO triggers (id, tenant_id, source_id, name, agent_type_id, agent_slug, event_type, prompt_template) VALUES ($1, $2, $3, $4, 'at', 'a', 'push', 'p')`,
			uuid.NewString(), tenantID, sourceID, "t-"+uuid.NewString()[:8])
	}
	declared := source(tenant, name, "crd")
	trigger(tenant, declared)
	trigger(tenant, declared)
	// Not counted: another source of the tenant, and the same name in another tenant.
	trigger(tenant, source(tenant, "alertmanager", "crd"))
	trigger(tenant+"-other", source(tenant+"-other", name, "crd"))
	// Not counted: a source made through the API is not an integration's.
	trigger(tenant, source(tenant, "console-made", "api"))

	agent := func(tenantID string, connectors []Connector, tools []string) AgentType {
		at := testAgentType(tenantID)
		at.Connectors, at.MCPTools = connectors, append([]string{}, tools...)
		if err := r.CreateAgentType(ctx, at); err != nil {
			t.Fatalf("CreateAgentType: %v", err)
		}
		return at
	}
	agent(tenant, []Connector{{Connection: name, Actions: []string{"contents:read"}}}, nil)
	agent(tenant, nil, []string{"mcp:" + name + ":create_issue:use"})
	// Counted once: it holds both the connection and a tool.
	agent(tenant, []Connector{{Connection: "kube", Actions: []string{"read"}}, {Connection: name, Actions: []string{"issues:write"}}}, []string{"mcp:" + name + ":get_file:use"})
	// Not counted: another connection, another server whose name starts the same, another tenant's agent and a deleted agent.
	agent(tenant, []Connector{{Connection: name + "-2", Actions: []string{"contents:read"}}}, []string{"mcp:" + name + "-2:create_issue:use"})
	agent(tenant+"-other", []Connector{{Connection: name, Actions: []string{"contents:read"}}}, []string{"mcp:" + name + ":create_issue:use"})
	// Not fresh for this tenant: another tenant's server of the same name lists a tool now.
	exec(`INSERT INTO mcp_tools (tenant_id, server_slug, tool_name, scope) VALUES ($1, $2, 'create_issue', 'mcp:x:create_issue:use')`, tenant+"-other", name)
	gone := agent(tenant, []Connector{{Connection: name, Actions: []string{"contents:read"}}}, nil)
	if err := r.SoftDeleteAgentType(ctx, gone.ID); err != nil {
		t.Fatalf("SoftDeleteAgentType: %v", err)
	}

	usage, err := r.IntegrationUsage(ctx, tenant, name, name, name, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Triggers != 2 || usage.Agents != 3 || usage.ToolsFresh {
		t.Errorf("usage = %+v, want 2 triggers, 3 agents and no fresh tool", usage)
	}

	exec(`INSERT INTO mcp_tools (tenant_id, server_slug, tool_name, scope, discovered_at) VALUES ($1, $2, 'create_issue', 'mcp:x:create_issue:use', now() - interval '16 minutes')`, tenant, name)
	if usage, _ = r.IntegrationUsage(ctx, tenant, name, name, name, 15*time.Minute); usage.ToolsFresh {
		t.Error("a tool discovered 16 minutes ago counts as fresh")
	}
	exec(`UPDATE mcp_tools SET discovered_at = now() - interval '14 minutes' WHERE tenant_id = $1`, tenant)
	if usage, _ = r.IntegrationUsage(ctx, tenant, name, name, name, 15*time.Minute); !usage.ToolsFresh {
		t.Error("a tool discovered 14 minutes ago does not count as fresh")
	}

	if usage, _ = r.IntegrationUsage(ctx, tenant, "console-made", "", "", 15*time.Minute); usage.Triggers != 0 {
		t.Errorf("an API source counts %d triggers, want none", usage.Triggers)
	}

	// A Slack integration projects no connection and no MCP server: empty names match nothing.
	usage, err = r.IntegrationUsage(ctx, tenant, name, "", "", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Triggers != 2 || usage.Agents != 0 || usage.ToolsFresh {
		t.Errorf("usage with no connection and no MCP server = %+v, want the 2 triggers only", usage)
	}
}
