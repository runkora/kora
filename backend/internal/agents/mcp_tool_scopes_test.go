package agents

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

type fakeMCPCatalog struct{ scopes []string }

func (f fakeMCPCatalog) MCPToolCatalogScopes(context.Context, string) ([]string, error) {
	return f.scopes, nil
}

func newMCPToolService() (*AgentTypeService, *mockRepository) {
	repo := newMockRepository()
	svc := newDenyingAgentTypeService(repo, lockedTenants{})
	svc.SetMCPCatalog(fakeMCPCatalog{scopes: []string{
		"mcp:atlassian:getjiraissue:use",
		"mcp:kora:agents:create:use",
		"mcp:kora:agents:list:use",
	}})
	return svc, repo
}

func TestCreateNormalisesMCPTools(t *testing.T) {
	svc, _ := newMCPToolService()
	req := declaredCreateRequest()
	req.MCPTools = []string{"mcp:atlassian:getJiraIssue:use", "mcp:atlassian:getjiraissue:use", "mcp:kora:agents.create:use", "mcp:kora:use", "mcp:atlassian:use"}
	at, err := svc.CreateAgentType(declaredCtx(), req)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	want := []string{"mcp:atlassian:getjiraissue:use", "mcp:kora:agents:create:use", "mcp:kora:use", "mcp:atlassian:use"}
	if !slices.Equal(at.MCPTools, want) {
		t.Errorf("stored mcp_tools = %v, want %v", at.MCPTools, want)
	}
}

func TestCreateRefusesUnknownMCPTool(t *testing.T) {
	svc, _ := newMCPToolService()
	for _, tool := range []string{"mcp:atlassian:getJiraTicket:use", "mcp:nosuch:use", "mcp:kora:agents:create:extra:use", "mcp:invoke", "github:read"} {
		req := declaredCreateRequest()
		req.MCPTools = []string{tool}
		_, err := svc.CreateAgentType(declaredCtx(), req)
		if !errors.Is(err, ErrInvalidMCPTool) || !invalidAgentTypeField(err) {
			t.Errorf("create with %q: err = %v, want ErrInvalidMCPTool", tool, err)
		}
		if err != nil && tool == "mcp:atlassian:getJiraTicket:use" && !strings.Contains(err.Error(), tool) {
			t.Errorf("error %q does not name the scope as submitted", err)
		}
	}
}

func TestUpdateNormalisesAndValidatesMCPTools(t *testing.T) {
	svc, repo := newMCPToolService()
	at, err := svc.CreateAgentType(declaredCtx(), declaredCreateRequest())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	waitActive(t, repo, at.ID)

	tools := []string{"mcp:atlassian:getJiraIssue:use"}
	got, err := svc.UpdateAgentType(declaredCtx(), UpdateAgentTypeRequest{ID: at.ID, MCPTools: tools})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !slices.Equal(got.MCPTools, []string{"mcp:atlassian:getjiraissue:use"}) {
		t.Errorf("stored mcp_tools = %v", got.MCPTools)
	}

	_, err = svc.UpdateAgentType(declaredCtx(), UpdateAgentTypeRequest{ID: at.ID, MCPTools: []string{"mcp:atlassian:nope:use"}})
	if !errors.Is(err, ErrInvalidMCPTool) {
		t.Errorf("update with unknown tool: err = %v", err)
	}
	cleared, err := svc.UpdateAgentType(declaredCtx(), UpdateAgentTypeRequest{ID: at.ID, MCPTools: []string{}})
	if err != nil || len(cleared.MCPTools) != 0 {
		t.Errorf("clear: %v, %v", cleared, err)
	}
}

// A declared Agent builds the dotted wire name into the scope; the same create validates it.
func TestDeclaredAgentDottedMCPTool(t *testing.T) {
	svc, _ := newMCPToolService()
	req := agentCreateRequest("reviewer", specWithTool("agents.create"), nil)
	req.Slug = "reviewer"
	at, err := svc.CreateAgentType(declaredCtx(), req)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !slices.Equal(at.MCPTools, []string{"mcp:kora:agents:create:use"}) {
		t.Errorf("stored mcp_tools = %v", at.MCPTools)
	}
	req = agentCreateRequest("reviewer2", specWithTool("agents.delete"), nil)
	if _, err := svc.CreateAgentType(declaredCtx(), req); !errors.Is(err, ErrInvalidMCPTool) {
		t.Errorf("unknown declared tool: err = %v", err)
	}
}

func specWithTool(tool string) v1alpha1.AgentSpec {
	spec := agentSpec()
	spec.MCPTools = []v1alpha1.MCPTools{{Server: "kora", Tools: []string{tool}}}
	return spec
}

func TestMCPToolScopesNormaliseOnRead(t *testing.T) {
	at := AgentType{MCPTools: []string{"mcp:Atlassian:getJiraIssue:use"}}
	if got := at.MCPToolScopes(); !slices.Equal(got, []string{"mcp:atlassian:getjiraissue:use", "mcp:invoke"}) {
		t.Errorf("MCPToolScopes = %v", got)
	}
	if got := at.MCPServers(); !slices.Equal(got, []string{"atlassian"}) {
		t.Errorf("MCPServers = %v", got)
	}
}
