package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// integrationStaleAfter is how long an integration's MCP server may go
// without a discovered tool before the integration is failing. The tool
// gateway reports a server as stale after the same interval.
const integrationStaleAfter = 15 * time.Minute

// ErrIntegrationNotFound is returned for a name the tenant has not declared.
var ErrIntegrationNotFound = errors.New("integration not found")

// Integration is one declared integration as the console reads it.
type Integration struct {
	Name           string                    `json:"name"`
	Provider       string                    `json:"provider"`
	DisplayName    string                    `json:"display_name"`
	Repository     string                    `json:"repository"`
	TriggerSource  string                    `json:"trigger_source"`
	Connection     string                    `json:"connection"`
	MCPServer      string                    `json:"mcp_server"`
	WebhookPath    string                    `json:"webhook_path"`
	AccountLinking IntegrationAccountLinking `json:"account_linking"`
	// Triggers and Agents count the triggers and agents that use the integration.
	Triggers int `json:"triggers"`
	Agents   int `json:"agents"`
	// Fault is the one problem an admin must act on. It is omitted on a working integration.
	Fault *IntegrationFault `json:"fault,omitempty"`
}

// IntegrationAccountLinking says whether people can link an account.
type IntegrationAccountLinking struct {
	Enabled       bool `json:"enabled"`
	EmailMatching bool `json:"email_matching"`
}

// IntegrationFault kinds are needs_setup, invalid_manifest, out_of_sync and failing.
type IntegrationFault struct {
	Kind    string `json:"kind"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// integrationRegistryEntry is the part of an integrations.json element this
// service reads. The operator renders the file.
type integrationRegistryEntry struct {
	TenantID       string            `json:"tenant_id"`
	Name           string            `json:"name"`
	Provider       string            `json:"provider"`
	DisplayName    string            `json:"display_name"`
	Repository     string            `json:"repository"`
	TriggerSource  string            `json:"trigger_source"`
	Connection     string            `json:"connection"`
	MCPServer      string            `json:"mcp_server"`
	WebhookPath    string            `json:"webhook_path"`
	ReadySince     *time.Time        `json:"ready_since"`
	Fault          *IntegrationFault `json:"fault"`
	AccountLinking *struct {
		EmailMatching bool `json:"email_matching"`
	} `json:"account_linking"`
}

// integrationUsage is what the tables say about one integration.
type integrationUsage struct {
	Triggers, Agents int
	// ToolsFresh reports a tool of the MCP server discovered within the stale window.
	ToolsFresh bool
}

// integrationUsageReader counts the triggers and agents that use an integration's children.
type integrationUsageReader interface {
	IntegrationUsage(ctx context.Context, tenantID, triggerSource, connection, mcpServer string, staleAfter time.Duration) (integrationUsage, error)
}

// IntegrationService serves the tenant's integrations from the mounted
// registry file. It reads the file on every call, as the connection catalog does.
type IntegrationService struct {
	path   string
	usage  integrationUsageReader
	logger logging.Logger
	now    func() time.Time
}

// NewIntegrationService reads the registry at path. An empty path or a missing file yields no integrations.
func NewIntegrationService(path string, usage integrationUsageReader, logger logging.Logger) *IntegrationService {
	return &IntegrationService{path: path, usage: usage, logger: logger, now: time.Now}
}

// List returns the tenant's integrations in the registry's order, by name.
func (s *IntegrationService) List(ctx context.Context, tenantID string) ([]Integration, error) {
	entries, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	out := []Integration{}
	for _, e := range entries {
		if e.TenantID != tenantID {
			continue
		}
		item, err := s.integration(ctx, e)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// Get returns one of the tenant's integrations, or ErrIntegrationNotFound.
func (s *IntegrationService) Get(ctx context.Context, tenantID, name string) (Integration, error) {
	entries, err := s.load(ctx)
	if err != nil {
		return Integration{}, err
	}
	for _, e := range entries {
		if e.TenantID == tenantID && e.Name == name {
			return s.integration(ctx, e)
		}
	}
	return Integration{}, ErrIntegrationNotFound
}

// integration adds the counts and the failing check to a registry entry.
func (s *IntegrationService) integration(ctx context.Context, e integrationRegistryEntry) (Integration, error) {
	usage, err := s.usage.IntegrationUsage(ctx, e.TenantID, e.TriggerSource, e.Connection, e.MCPServer, integrationStaleAfter)
	if err != nil {
		return Integration{}, err
	}
	out := Integration{
		Name: e.Name, Provider: e.Provider, DisplayName: e.DisplayName, Repository: e.Repository,
		TriggerSource: e.TriggerSource, Connection: e.Connection, MCPServer: e.MCPServer, WebhookPath: e.WebhookPath,
		Triggers: usage.Triggers, Agents: usage.Agents, Fault: e.Fault,
	}
	if e.AccountLinking != nil {
		out.AccountLinking = IntegrationAccountLinking{Enabled: true, EmailMatching: e.AccountLinking.EmailMatching}
	}
	settled := e.ReadySince != nil && s.now().Sub(*e.ReadySince) > integrationStaleAfter
	if out.Fault == nil && e.MCPServer != "" && settled && !usage.ToolsFresh {
		out.Fault = &IntegrationFault{
			Kind:    "failing",
			Reason:  "Tools are not responding",
			Message: fmt.Sprintf("MCP server %s has listed no tools in the last %d minutes.", e.MCPServer, int(integrationStaleAfter.Minutes())),
		}
	}
	return out, nil
}

func (s *IntegrationService) load(ctx context.Context) ([]integrationRegistryEntry, error) {
	if s.path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.logger.Warn(ctx, "integration registry file does not exist", logging.Field{Key: "path", Value: s.path})
			return nil, nil
		}
		return nil, fmt.Errorf("read integration registry %q: %w", s.path, err)
	}
	if len(data) == 0 {
		return nil, nil
	}
	var entries []integrationRegistryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse integration registry %q: %w", s.path, err)
	}
	return entries, nil
}

// IntegrationUsage counts the triggers on the integration's source and the
// live agents that attach its connection or hold a tool scope on its MCP
// server. An empty child name matches nothing.
func (r *PostgresRepository) IntegrationUsage(ctx context.Context, tenantID, triggerSource, connection, mcpServer string, staleAfter time.Duration) (integrationUsage, error) {
	var u integrationUsage
	err := r.pool.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM triggers t JOIN webhook_sources s ON s.id = t.source_id AND s.tenant_id = t.tenant_id
		    WHERE t.tenant_id = $1 AND s.name = $2 AND s.source = 'crd'),
		  (SELECT count(*) FROM agent_types a
		    WHERE a.tenant_id = $1 AND a.deleted_at IS NULL
		      AND (($3 <> '' AND a.connectors @> jsonb_build_array(jsonb_build_object('connection', $3::text)))
		        OR ($4 <> '' AND EXISTS (SELECT 1 FROM unnest(a.mcp_tools) m
		             WHERE split_part(m, ':', 1) = 'mcp' AND split_part(m, ':', 2) = $4 AND m LIKE '%:use')))),
		  EXISTS (SELECT 1 FROM mcp_tools WHERE tenant_id = $1 AND server_slug = $4 AND discovered_at > now() - $5::interval)`,
		tenantID, triggerSource, connection, mcpServer, staleAfter).Scan(&u.Triggers, &u.Agents, &u.ToolsFresh)
	if err != nil {
		return u, fmt.Errorf("query integration usage: %w", err)
	}
	return u, nil
}
