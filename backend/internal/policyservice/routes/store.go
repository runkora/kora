// Package routes stores route→scope registrations. Services register their
// routes with the policy service, which persists them in Postgres and merges
// global and tenant-specific registrations into each tenant's OPA bundle.
package routes

import (
	"sync"
	"time"
)

// RouteScope maps an HTTP path prefix and method to the scope required to access it.
type RouteScope struct {
	PathPrefix    string `json:"path_prefix"`
	Method        string `json:"method"`
	RequiredScope string `json:"required_scope"`
	// AuthenticatedOnly marks a route that needs a valid token and no scope.
	// The service behind it holds the real check. Set from an empty
	// RequiredScope at registration.
	AuthenticatedOnly bool `json:"authenticated_only,omitempty"`
}

// ScopeDeclaration declares a scope that this service owns. The policy service
// upserts these into the vocabulary so grants and roles can reference them.
// ResourceType, PathSegments, and Action mirror the vocabulary.ScopeEntry fields.
type ScopeDeclaration struct {
	Scope        string   `json:"scope"`
	ResourceType string   `json:"resource_type"`
	PathSegments []string `json:"path"`
	Action       string   `json:"action"`
	Description  string   `json:"description,omitempty"`
	// Requires lists scopes this scope depends on (see vocabulary.ScopeEntry.Requires).
	// Absent or null is unknown and keeps the stored set; [] clears it.
	Requires []string `json:"requires,omitempty"`
}

// Registration is a single service's route and scope declaration.
// TenantID == "" means global — compiled into every tenant bundle.
// TenantID set means tenant-scoped — compiled into that tenant's bundle only.
type Registration struct {
	Service  string             `json:"service"`
	TenantID string             `json:"tenant_id"`
	Routes   []RouteScope       `json:"routes"`
	Scopes   []ScopeDeclaration `json:"scopes,omitempty"`
	// RegisteredAt is the time of the service's latest registration.
	RegisteredAt time.Time `json:"registered_at"`
}

// Store holds a snapshot of the policy_route_registrations table in service and
// tenant order. The fixed order keeps the compiled bundles identical across
// replicas. All methods are safe for concurrent use.
type Store struct {
	mu            sync.RWMutex
	registrations []*Registration
}

// NewStore creates an empty Store.
func NewStore() *Store {
	return &Store{}
}

// Replace swaps in a snapshot of the table. The caller must not modify regs afterwards.
func (s *Store) Replace(regs []*Registration) {
	s.mu.Lock()
	s.registrations = regs
	s.mu.Unlock()
}

// ListAll returns all registrations in the store, regardless of tenant.
// The returned slice is a snapshot — callers must not modify it.
func (s *Store) ListAll() []*Registration {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]*Registration, len(s.registrations))
	copy(result, s.registrations)
	return result
}

// GlobalRoutes returns only the global route scopes (TenantID == "").
// Used by the gateway bundle compiler to build the top-level routes document.
func (s *Store) GlobalRoutes() []RouteScope {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]RouteScope, 0)
	for _, reg := range s.registrations {
		if reg.TenantID == "" {
			result = append(result, reg.Routes...)
		}
	}
	return result
}

// AllTenantRoutes returns all tenant-scoped route registrations grouped by tenant ID.
// Global registrations (TenantID == "") are excluded.
// Used by the gateway bundle compiler to build per-tenant route documents.
func (s *Store) AllTenantRoutes() map[string][]RouteScope {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make(map[string][]RouteScope)
	for _, reg := range s.registrations {
		if reg.TenantID == "" {
			continue
		}
		result[reg.TenantID] = append(result[reg.TenantID], reg.Routes...)
	}
	return result
}

// RouteTenantIDs returns the distinct tenant IDs that have at least one
// tenant-scoped route registration (TenantID != "").
// Used by the gateway bundle compiler to include tenants that have routes but
// no grants, so requests to those routes return deny:invalid_token rather than
// the misleading deny:no_route_match.
func (s *Store) RouteTenantIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	seen := make(map[string]struct{})
	result := make([]string, 0)
	for _, reg := range s.registrations {
		if _, ok := seen[reg.TenantID]; reg.TenantID == "" || ok {
			continue
		}
		seen[reg.TenantID] = struct{}{}
		result = append(result, reg.TenantID)
	}
	return result
}

// RoutesForTenant returns the global route scopes (tenant_id == "") and the
// route scopes registered for that tenant, kept apart so a global route can
// take precedence. Both slices are non-nil so they marshal to JSON [] rather
// than null.
func (s *Store) RoutesForTenant(tenantID string) (global, tenant []RouteScope) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	global, tenant = make([]RouteScope, 0), make([]RouteScope, 0)
	for _, reg := range s.registrations {
		switch reg.TenantID {
		case "":
			global = append(global, reg.Routes...)
		case tenantID:
			tenant = append(tenant, reg.Routes...)
		}
	}
	return global, tenant
}
