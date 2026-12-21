package agents

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/mcp"
)

// mcpCatalog lists the scopes of the tools the tool-gateway has discovered for a
// tenant: its own servers' tools and the global ones.
type mcpCatalog interface {
	MCPToolCatalogScopes(ctx context.Context, tenantID string) ([]string, error)
}

// SetMCPCatalog installs the catalog an agent's mcp_tools are checked against.
// When unset, tools are normalised but not checked.
func (s *AgentTypeService) SetMCPCatalog(c mcpCatalog) { s.mcpCatalog = c }

// MCPToolCatalogScopes returns the leaf scope of every tool in the tenant's catalog.
func (r *PostgresRepository) MCPToolCatalogScopes(ctx context.Context, tenantID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT scope FROM mcp_tools WHERE tenant_id = $1 OR tenant_id = ''`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query mcp_tools scopes: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			return nil, fmt.Errorf("scan mcp_tools scope: %w", err)
		}
		out = append(out, scope)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mcp_tools scopes: %w", err)
	}
	return out, nil
}

// normalizeMCPTools returns the tool grants in their vocabulary form, without
// duplicates and in first-seen order. Each entry must be a tool the tenant's
// catalog holds, or a rollup of one (a whole-segment prefix such as
// mcp:<server>:use). The error names the scope as submitted.
func (s *AgentTypeService) normalizeMCPTools(ctx context.Context, tenantID string, tools []string) ([]string, error) {
	out := make([]string, 0, len(tools))
	var known [][]string
	if s.mcpCatalog != nil && len(tools) > 0 {
		scopes, err := s.mcpCatalog.MCPToolCatalogScopes(ctx, tenantID)
		if err != nil {
			return nil, fmt.Errorf("load mcp tool catalog: %w", err)
		}
		for _, sc := range scopes {
			if n, nErr := mcp.NormalizeToolScope(sc); nErr == nil {
				known = append(known, mcpScopeSegments(n))
			}
		}
	}
	for _, raw := range tools {
		n, err := mcp.NormalizeToolScope(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidMCPTool, err)
		}
		if s.mcpCatalog != nil && !mcpScopeInCatalog(mcpScopeSegments(n), known) {
			return nil, fmt.Errorf("%w %q: no such tool or server in the tool catalog", ErrInvalidMCPTool, raw)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// normalizeMCPToolsUpdate is normalizeMCPTools for an update, where nil leaves the grants unchanged.
func (s *AgentTypeService) normalizeMCPToolsUpdate(ctx context.Context, tenantID string, tools []string) ([]string, error) {
	if tools == nil {
		return nil, nil
	}
	return s.normalizeMCPTools(ctx, tenantID, tools)
}

// mcpScopeSegments is the path of a normalised mcp:<seg>...:use scope.
func mcpScopeSegments(scope string) []string {
	return strings.Split(strings.TrimSuffix(strings.TrimPrefix(scope, "mcp:"), ":use"), ":")
}

// mcpScopeInCatalog reports whether path equals a catalog tool's path or is a
// whole-segment prefix of it.
func mcpScopeInCatalog(path []string, catalog [][]string) bool {
	return slices.ContainsFunc(catalog, func(full []string) bool {
		return len(path) <= len(full) && slices.Equal(full[:len(path)], path)
	})
}
