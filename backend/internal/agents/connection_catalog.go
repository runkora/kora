package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	platformconns "github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ConnectionCatalogEntry is one tenant-scoped connection in the read-only
// catalog the frontend connector picker consumes. actions is derived from the
// adapter type via the shared internal/platform/connections metadata table; it
// serializes as [] (never null) for any adapter without a declared vocabulary.
// qualifier carries the adapter's grant-time resource dimension (nil when the
// adapter has none) so the attachment picker can render the resource-scope
// block; see docs/adr/2026-07-22-connection-scope-qualifiers.md.
type ConnectionCatalogEntry struct {
	Name      string                    `json:"name"`
	Adapter   string                    `json:"adapter"`
	Actions   []string                  `json:"actions"`
	Baseline  []string                  `json:"baseline"`
	Qualifier *ConnectionQualifierEntry `json:"qualifier,omitempty"`
	// Integration names the Integration that owns the connection. It is absent for a standalone connection.
	Integration string `json:"integration,omitempty"`
}

// ConnectionQualifierEntry describes a connection's resource-qualifier
// dimension for the picker: the dimension's name ("repository", "namespace")
// an attachment narrows to. Which resources an agent may reach is settled by
// its attachment, so the connection declares the dimension and nothing more.
type ConnectionQualifierEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// connectionRegistryEntry is the wire shape of one element of connections.json,
// the registry the operator's ConnectionAggregator renders into the
// kora-tenant-connections ConfigMap. secret_ref is intentionally ignored.
// base_host IS read: it is the upstream authority, not a secret, and the grant
// compiler needs it to derive a connector's auto-egress hosts via the shared
// adapter metadata table. Adapter config is read only for an apikey
// connection's placeholderEnv (see Config below).
type connectionRegistryEntry struct {
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	Adapter  string `json:"adapter"`
	BaseHost string `json:"base_host"`
	// Config is read only for an apikey connection's placeholderEnv, a variable
	// name. The token never appears here: it is mounted from secret_ref.
	Config json.RawMessage `json:"config,omitempty"`
	// Integration names the Integration that projects the connection, as the operator verified it.
	Integration string `json:"integration,omitempty"`
}

// ConnectionCatalog serves the read-only, tenant-filtered connection catalog
// from the mounted connections.json ConfigMap. It reads the file fresh on every
// request (os.ReadFile + json.Unmarshal): the registry is small and reads are
// infrequent (admin UI only), so a per-request read is the simplest correct
// design and avoids a watch goroutine. A missing or empty file yields an empty
// catalog, never an error — the operator may not have rendered the ConfigMap yet.
type ConnectionCatalog struct {
	path   string
	logger logging.Logger
}

// NewConnectionCatalog constructs a catalog reader over the connections.json at
// path. An empty path is permitted and yields an always-empty catalog.
func NewConnectionCatalog(path string, logger logging.Logger) *ConnectionCatalog {
	return &ConnectionCatalog{path: path, logger: logger}
}

// ListByTenant returns the catalog entries for tenantID. It reads and parses
// connections.json on each call, filters to the tenant, and derives actions from
// the adapter type. An empty path or absent file returns an empty (non-nil)
// slice; a parse error is returned wrapped.
func (c *ConnectionCatalog) ListByTenant(ctx context.Context, tenantID string) ([]ConnectionCatalogEntry, error) {
	entries, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ConnectionCatalogEntry, 0, len(entries))
	for _, e := range entries {
		if e.TenantID != tenantID {
			continue
		}
		entry := ConnectionCatalogEntry{
			Name:        e.Name,
			Adapter:     e.Adapter,
			Actions:     platformconns.ActionNames(e.Adapter),
			Baseline:    platformconns.BaselineActions(e.Adapter),
			Integration: e.Integration,
		}
		if qm := platformconns.Qualifier(e.Adapter); qm != nil {
			entry.Qualifier = &ConnectionQualifierEntry{
				Name:        qm.Name,
				Description: qm.Description,
			}
		}
		out = append(out, entry)
	}
	return out, nil
}

// ResolveConnection returns the adapter type and base host for the named
// connection within tenantID, reading connections.json fresh. ok is false when
// no such connection is registered (not yet rendered, or a typo) — callers
// derive auto-egress only for connections that resolve, never failing grant
// reconciliation on a missing one. A parse error is returned wrapped.
func (c *ConnectionCatalog) ResolveConnection(ctx context.Context, tenantID, name string) (adapter, baseHost string, ok bool, err error) {
	entries, err := c.load(ctx)
	if err != nil {
		return "", "", false, err
	}
	for _, e := range entries {
		if e.TenantID == tenantID && e.Name == name {
			return e.Adapter, e.BaseHost, true, nil
		}
	}
	return "", "", false, nil
}

// PlaceholderEnv returns the sandbox env var an apikey connection names in
// config.placeholderEnv. ok is false when the connection is not registered, is
// not an apikey connection, sets none, or its config or placeholderEnv name is
// invalid: a bad connection is logged by name and skipped, so it cannot take
// the other connections' placeholders down with it. err is non-nil only when
// the registry itself cannot be read. Only the variable name is read; the
// secret behind the connection is never loaded here.
func (c *ConnectionCatalog) PlaceholderEnv(ctx context.Context, tenantID, name string) (env string, ok bool, err error) {
	entries, err := c.load(ctx)
	if err != nil {
		return "", false, err
	}
	for _, e := range entries {
		if e.TenantID != tenantID || e.Name != name {
			continue
		}
		if e.Adapter != platformconns.AdapterAPIKey || len(e.Config) == 0 {
			return "", false, nil
		}
		var cfg struct {
			PlaceholderEnv string `json:"placeholderEnv"`
		}
		if err := json.Unmarshal(e.Config, &cfg); err != nil {
			c.logger.Warn(ctx, "skipping placeholderEnv: connection config is not valid JSON",
				logging.Field{Key: "connection", Value: name},
				logging.Field{Key: "error", Value: err.Error()},
			)
			return "", false, nil
		}
		if cfg.PlaceholderEnv != "" && !platformconns.ValidPlaceholderEnvName(cfg.PlaceholderEnv) {
			c.logger.Warn(ctx, "skipping placeholderEnv: invalid or reserved environment variable name",
				logging.Field{Key: "connection", Value: name},
				logging.Field{Key: "placeholder_env", Value: cfg.PlaceholderEnv},
			)
			return "", false, nil
		}
		return cfg.PlaceholderEnv, cfg.PlaceholderEnv != "", nil
	}
	return "", false, nil
}

// load reads and unmarshals connections.json. An empty path or a missing file is
// tolerated as an empty registry (the ConfigMap may not be rendered yet).
func (c *ConnectionCatalog) load(ctx context.Context) ([]connectionRegistryEntry, error) {
	if c.path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		if os.IsNotExist(err) {
			c.logger.Warn(ctx, "connection registry file does not exist; empty catalog until it is mounted",
				logging.Field{Key: "path", Value: c.path},
			)
			return nil, nil
		}
		return nil, fmt.Errorf("read connection registry %q: %w", c.path, err)
	}
	if strings.TrimSpace(string(data)) == "" {
		return nil, nil
	}
	var entries []connectionRegistryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("parse connection registry %q: %w", c.path, err)
	}
	return entries, nil
}
