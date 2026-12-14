// Package bundle compiles per-tenant OPA policy bundles and serves them
// to enforcement points (OPA sidecars and the in-process evaluator) via a polling endpoint.
//
// Each pod compiles every bundle from Postgres on a timer and after a write it
// handles, and caches them in memory. Identical inputs give identical bytes.
// The bundle contains:
//   - policy/authz.rego         — the kora authorisation rules
//   - policy/budget.rego        — the kora.budget enforcement rules
//   - data/grants/data.json     — this tenant's grants only
//   - data/vocabulary/data.json — the scope vocabulary (shared, but bundled per-tenant)
//   - data/roles/data.json      — OIDC role → platform scope mappings
//   - data/routes/data.json     — route→scope mappings (global + tenant-specific)
//   - data/config/data.json     — cluster config (JWKS URL, issuer, audience)
//   - data/budgets/data.json    — per-principal budget assignments (inline JSONB, MAX resolved)
//   - .manifest                 — OPA bundle metadata
package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

//go:embed authz.rego
var authzRego string

//go:embed authz_gateway.rego
var authzGatewayRego string

//go:embed budget.rego
var budgetRego string

// PlatformAdminRole is the reserved admin role. Its scopes are not stored: they
// are the vocabulary's covering set, derived at every compile, so a scope a
// service registers is held by the admin with no further edit.
const PlatformAdminRole = "platform-admin"

// AdminScopes returns the covering scopes of the vocabulary: a scope is kept
// unless a broader registered scope already implies it, so the admin holds
// inference:use and not each model under it. Requires expansion happens
// later, as for any role.
func AdminScopes(vocab []*vocabulary.ScopeEntry) []string {
	registered := make(map[string]struct{}, len(vocab))
	for _, e := range vocab {
		registered[e.Scope] = struct{}{}
	}
	var out []string
	for _, e := range vocab {
		covered := false
		// The first covering scope is the entry itself.
		for _, o := range policy.CoveringScopes(e.Scope)[1:] {
			if _, ok := registered[o]; ok {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, e.Scope)
		}
	}
	sort.Strings(out)
	return out
}

// ExpandRequires returns scopes plus every scope they transitively require in
// vocab, the effective set the bundle grants.
func ExpandRequires(scopes []string, vocab []*vocabulary.ScopeEntry) []string {
	return expandRequires(scopes, requiresFromVocab(vocab))
}

// Config holds cluster-specific values that are compiled into every bundle's
// data/config/data.json document so that authz.rego can read them without
// being cluster-specific itself.
type Config struct {
	JWKSURL  string
	Issuer   string
	Audience string
	// FrontendHost is the hostname (without port) of the frontend service as
	// seen by the Istio IngressGateway `:authority` header. Used only by the
	// gateway bundle to bypass OPA enforcement for browser UI traffic.
	FrontendHost string
	// TelemetryCollector is the platform collector's host:port. Tenant pods may
	// send OTLP export calls to it without a grant. Empty disables the rule.
	TelemetryCollector string
}

// grantsDocument is the JSON structure of data/grants/data.json.
type grantsDocument struct {
	Grants []grantEntry `json:"grants"`
	// ByPrincipal maps principal type, then principal id, to the positions of
	// that principal's grants in Grants. The rego reads a principal's grants through it.
	ByPrincipal map[string]map[string][]int `json:"by_principal"`
	// Denied marks a tenant that has failed closed. The rego denies its
	// authenticated-only routes too, so it gets no request through on a token alone.
	Denied bool `json:"denied,omitempty"`
}

// add appends a grant and indexes it under its principal.
func (d *grantsDocument) add(e grantEntry) {
	ids := d.ByPrincipal[e.PrincipalType]
	if ids == nil {
		ids = map[string][]int{}
		d.ByPrincipal[e.PrincipalType] = ids
	}
	ids[e.PrincipalID] = append(ids[e.PrincipalID], len(d.Grants))
	d.Grants = append(d.Grants, e)
}

type grantEntry struct {
	ID            string   `json:"id"`
	PrincipalType string   `json:"principal_type"`
	PrincipalID   string   `json:"principal_id"`
	Scopes        []string `json:"scopes"`
	// DelegationRequired is the delegated-agent fail-closed marker
	// (delegated-agent-identity ADR, Decision 2). Both rego layers deny every
	// autonomous allow path to a principal holding a marked grant, so a
	// delegated agent without valid delegation context can do nothing.
	DelegationRequired bool `json:"delegation_required,omitempty"`
}

// vocabularyDocument is the JSON structure of data/vocabulary/data.json.
type vocabularyDocument struct {
	ScopeVocabulary map[string]scopeEntry `json:"scope_vocabulary"`
}

type scopeEntry struct {
	ResourceType string   `json:"resource_type"`
	Path         []string `json:"path"`
	Action       string   `json:"action"`
	// Requires carries the vocabulary requires edges into the bundle so both
	// rego layers can resolve the delegator-leg scope projection offline: a
	// required scope a person cannot hold (an MCP tool scope) is satisfied on
	// the delegator leg when the person covers its requires expansion
	// (docs/adr/2026-07-23-delegated-agent-identity.md, Decision 5).
	Requires []string `json:"requires,omitempty"`
}

// principalRolesDocument is the JSON structure of data/principal_roles/data.json:
// user principal ID → current role names, from the user_profiles snapshot. The
// rego delegator leg reads it to resolve a delegator's role-derived access
// offline (delegated-agent-identity ADR, Decision 5) — the compile-time
// counterpart of the request-time role lookup PATs already use.
type principalRolesDocument struct {
	PrincipalRoles map[string][]string `json:"principal_roles"`
}

// rolesDocument is the JSON structure of data/roles/data.json.
type rolesDocument struct {
	// RoleScopes is left out of the gateway bundle, whose policy reads only the index.
	RoleScopes map[string][]string `json:"role_scopes,omitempty"`
	// RoleScopeIndex holds each role's scopes grouped by scopeIndexKey: the only
	// scopes that can cover a required scope with that key.
	RoleScopeIndex map[string]map[string][]string `json:"role_scope_index"`
}

// newRolesDocument builds the roles document and its index from role scopes.
func newRolesDocument(roleScopes map[string][]string) rolesDocument {
	index := make(map[string]map[string][]string, len(roleScopes))
	for role, scopes := range roleScopes {
		byKey := map[string][]string{}
		for _, sc := range scopes {
			k := scopeIndexKey(sc)
			byKey[k] = append(byKey[k], sc)
		}
		index[role] = byKey
	}
	return rolesDocument{RoleScopes: roleScopes, RoleScopeIndex: index}
}

// scopeIndexKey returns "<resource type>|<action>", the first and last segments
// of a scope, which scope_covers requires to be equal. A one-segment scope keys
// on that segment twice, and covers only itself.
func scopeIndexKey(scope string) string {
	first, _, _ := strings.Cut(scope, ":")
	last := scope[strings.LastIndex(scope, ":")+1:]
	return first + "|" + last
}

// routesDocument is the JSON structure of data/routes/data.json.
// It maps HTTP method + path prefix to the required OAuth scope.
// The OPA Envoy plugin sidecar (Layer 1) reads this to derive the required
// scope for a request without any Go code involvement.
//
// In a tenant bundle RouteScopes holds the global routes and TenantRouteScopes
// the tenant's own. The gateway bundle keeps tenant routes under tenants/.
type routesDocument struct {
	RouteScopes       []routes.RouteScope `json:"route_scopes"`
	TenantRouteScopes []routes.RouteScope `json:"tenant_route_scopes,omitempty"`
}

// configDocument is the JSON structure of data/config/data.json.
// It holds cluster-specific values so that authz.rego remains cluster-agnostic.
type configDocument struct {
	JWKSURL            string `json:"jwks_url"`
	Issuer             string `json:"issuer"`
	Audience           string `json:"audience"`
	TelemetryCollector string `json:"telemetry_collector,omitempty"`
}

// gatewayConfigDocument is the JSON structure of data/config/data.json in the
// gateway bundle. Extends configDocument with frontend_host so authz_gateway.rego
// can bypass enforcement for browser UI traffic.
type gatewayConfigDocument struct {
	JWKSURL      string `json:"jwks_url"`
	Issuer       string `json:"issuer"`
	Audience     string `json:"audience"`
	FrontendHost string `json:"frontend_host"`
}

// roleBudgetEntry is a single role's budget configuration in the flat role_budgets map.
// The gateway reads this at request time to construct role-budget categories from JWT claims.
// Pooled budgets are shared pots (one counter for all members) and never merge
// into the per-principal MAX; per-member budgets apply to each member individually.
type roleBudgetEntry struct {
	LimitUSD     float64 `json:"limit_usd"`
	ResetCadence string  `json:"reset_cadence"`
	Pooled       bool    `json:"pooled"`
}

// roleBudgetsDocument is the JSON structure of data/role_budgets/data.json.
// The map key is the OIDC role name. Only roles with a configured budget appear.
type roleBudgetsDocument struct {
	RoleBudgets map[string]roleBudgetEntry `json:"role_budgets"`
}

// buildRoleBudgets computes data/role_budgets/data.json from the tenant's role entries.
// Only roles with a non-nil budget are included.
func buildRoleBudgets(roleEntries []*roles.RoleEntry) roleBudgetsDocument {
	doc := roleBudgetsDocument{RoleBudgets: make(map[string]roleBudgetEntry)}
	for _, e := range roleEntries {
		if e.Budget == nil {
			continue
		}
		if IsReservedRole(e.Role) {
			continue // reserved roles cannot carry a budget
		}
		doc.RoleBudgets[e.Role] = roleBudgetEntry{
			LimitUSD:     e.Budget.LimitUSD,
			ResetCadence: normalizeCadence(e.Budget.ResetCadence),
			Pooled:       e.Budget.Pooled,
		}
	}
	return doc
}

type principalBudget struct {
	// EffectiveLimits maps window ("weekly"/"monthly") → MAX limit across the
	// principal's grant assignments carrying that cadence.
	EffectiveLimits map[string]float64 `json:"effective_limits"`
	// EffectivePerRunLimitUSD is MAX across the principal's grant assignments
	// carrying a per-run limit. 0 = no per-run ceiling.
	EffectivePerRunLimitUSD float64          `json:"effective_per_run_limit_usd,omitempty"`
	Categories              []budgetCategory `json:"categories"`
}

// budgetCategory is a single budget assignment source (role or grant).
type budgetCategory struct {
	Source         string  `json:"source"` // "role" or "grant"
	ID             string  `json:"id"`     // role name or grant ID
	LimitUSD       float64 `json:"limit_usd"`
	ResetCadence   string  `json:"reset_cadence"`
	PerRunLimitUSD float64 `json:"per_run_limit_usd,omitempty"`
}

// normalizeCadence maps unknown cadences to monthly (quarterly/yearly reserved).
func normalizeCadence(c string) string {
	if c == "weekly" {
		return "weekly"
	}
	return "monthly"
}

// buildBudgets computes the data/budgets/data.json document from the current
// grants. Per-window effective limits are MAX across all assignments carrying
// that cadence (consistent with UNION for scopes); the per-run effective limit
// is MAX across assignments carrying one.
//
// The returned map serializes directly to {"<TYPE>:<principal_id>": {...}} so that
// OPA mounts it at data.budgets and budget.rego can read data.budgets["TYPE:id"].
// Keys are policy.BudgetKey{Type, ID}.String(): keying by ID alone let a grant of
// one principal type change the budget of another type sharing the ID (#720).
func buildBudgets(tenantGrants []*grants.Grant, _ []*roles.RoleEntry) map[string]principalBudget {
	doc := make(map[string]principalBudget)

	// For each grant-holding principal, collect all applicable budget categories.
	// All principal types carry enforceable budgets — agents and services
	// authenticate with platform tokens bearing their principal ID, so the
	// same enforcement path applies to them as to humans.
	for _, g := range tenantGrants {
		if g.Budget == nil {
			continue
		}
		key := policy.BudgetKey{Type: string(g.PrincipalType), ID: g.PrincipalID}.String()
		pb, exists := doc[key]
		if !exists {
			pb = principalBudget{EffectiveLimits: make(map[string]float64)}
		}

		cadence := normalizeCadence(g.Budget.ResetCadence)
		pb.Categories = append(pb.Categories, budgetCategory{
			Source:         "grant",
			ID:             g.ID,
			LimitUSD:       g.Budget.LimitUSD,
			ResetCadence:   cadence,
			PerRunLimitUSD: g.Budget.PerRunLimitUSD,
		})
		if g.Budget.LimitUSD > pb.EffectiveLimits[cadence] {
			pb.EffectiveLimits[cadence] = g.Budget.LimitUSD
		}
		if g.Budget.PerRunLimitUSD > pb.EffectivePerRunLimitUSD {
			pb.EffectivePerRunLimitUSD = g.Budget.PerRunLimitUSD
		}

		doc[key] = pb
	}

	// Role-level budgets: we can't resolve which principals hold which OIDC roles
	// from inside the policy service (roles are asserted by the IDP at login time).
	// Role budgets are compiled into data/role_budgets/data.json (buildRoleBudgets)
	// and resolved per request by budget.rego against input.principal.roles —
	// the caller's JWT roles, supplied by the inference gateway at check time.

	// Drop zero-valued window entries (per-run-only grants) so OPA does not see
	// a "0 limit" ceiling.
	for pid, pb := range doc {
		for w, l := range pb.EffectiveLimits {
			if l <= 0 {
				delete(pb.EffectiveLimits, w)
			}
		}
		doc[pid] = pb
	}

	return doc
}

// tenantBudgetEntry is the tenant rollup cap in data/tenant_budget/data.json.
type tenantBudgetEntry struct {
	LimitUSD     float64 `json:"limit_usd"`
	ResetCadence string  `json:"reset_cadence"`
}

// tenantBudgetDocument is the JSON structure of data/tenant_budget/data.json.
// TenantBudget is nil (JSON null) when the tenant has no cap configured.
type tenantBudgetDocument struct {
	TenantBudget *tenantBudgetEntry `json:"tenant_budget"`
}

// buildTenantBudget computes data/tenant_budget/data.json.
func buildTenantBudget(tb *tenantbudget.TenantBudget) tenantBudgetDocument {
	if tb == nil || tb.LimitUSD <= 0 {
		return tenantBudgetDocument{}
	}
	return tenantBudgetDocument{TenantBudget: &tenantBudgetEntry{
		LimitUSD:     tb.LimitUSD,
		ResetCadence: normalizeCadence(tb.ResetCadence),
	}}
}

type manifest struct {
	Revision string    `json:"revision"`
	Roots    []string  `json:"roots"`
	Metadata *metadata `json:"metadata,omitempty"`
}

type metadata struct {
	TenantID string `json:"tenant_id"`
}

// Compiler compiles and caches per-tenant OPA bundles.
type Compiler struct {
	mu      sync.RWMutex
	bundles map[string]*CachedBundle // tenant_id → bundle
	cfg     Config
	routes  *routes.Store

	gatewayMu     sync.RWMutex
	gatewayBundle *CachedBundle
}

// CachedBundle holds a compiled bundle and its metadata.
type CachedBundle struct {
	Data       []byte
	Revision   string
	CompiledAt time.Time
	// hasPolicyRoutes belongs to the published gateway snapshot, not the next rebuild.
	hasPolicyRoutes bool
}

// NewCompiler creates a Compiler with an empty cache.
// cfg provides cluster-specific values compiled into every bundle's config document.
// routeStore provides the merged global + tenant-specific route→scope mappings.
func NewCompiler(cfg Config, routeStore *routes.Store) *Compiler {
	return &Compiler{
		bundles: make(map[string]*CachedBundle),
		cfg:     cfg,
		routes:  routeStore,
	}
}

// Compile builds the OPA bundle for a single tenant from the provided grants,
// vocabulary entries, role→scope mappings, tenant budget cap (nil when none is
// configured), and the tenant's user→role membership snapshot (nil when no
// user carries roles). The result is cached and replaces any prior bundle for
// that tenant. Returns the compiled bundle bytes.
func (c *Compiler) Compile(tenantID string, tenantGrants []*grants.Grant, vocabEntries []*vocabulary.ScopeEntry, roleEntries []*roles.RoleEntry, tenantBudget *tenantbudget.TenantBudget, principalRoles map[string][]string) (*CachedBundle, error) {
	return c.compile(tenantID, tenantGrants, vocabEntries, roleEntries, tenantBudget, principalRoles, false)
}

// CompileDenyAll builds and caches a bundle for the tenant that denies every
// request. It keeps the policy files and routes, holds no grants, no role
// mappings (reserved roles included), no memberships and no budgets, and marks
// the tenant denied for its authenticated-only routes.
func (c *Compiler) CompileDenyAll(tenantID string, vocabEntries []*vocabulary.ScopeEntry) (*CachedBundle, error) {
	return c.compile(tenantID, nil, vocabEntries, nil, nil, nil, true)
}

func (c *Compiler) compile(tenantID string, tenantGrants []*grants.Grant, vocabEntries []*vocabulary.ScopeEntry, roleEntries []*roles.RoleEntry, tenantBudget *tenantbudget.TenantBudget, principalRoles map[string][]string, denied bool) (*CachedBundle, error) {
	globalRoutes, tenantRoutes := c.routes.RoutesForTenant(tenantID)
	routesDoc := routesDocument{RouteScopes: globalRoutes, TenantRouteScopes: tenantRoutes}
	data, revision, err := buildBundle(tenantID, tenantGrants, vocabEntries, roleEntries, tenantBudget, principalRoles, denied, routesDoc, c.cfg)
	if err != nil {
		return nil, fmt.Errorf("build bundle for tenant %s: %w", tenantID, err)
	}

	cached := &CachedBundle{
		Data:       data,
		Revision:   revision,
		CompiledAt: time.Now().UTC(),
	}

	c.mu.Lock()
	c.bundles[tenantID] = cached
	c.mu.Unlock()

	return cached, nil
}

// Get returns the current cached bundle for a tenant, or nil if none exists.
func (c *Compiler) Get(tenantID string) *CachedBundle {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.bundles[tenantID]
}

func (c *Compiler) evict(tenantID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.bundles, tenantID)
}

// CachedTenantIDs returns the tenants with a cached bundle, in no particular order.
func (c *Compiler) CachedTenantIDs() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Collect(maps.Keys(c.bundles))
}

// GetGateway returns the current cached gateway bundle, or nil if not yet compiled.
func (c *Compiler) GetGateway() *CachedBundle {
	c.gatewayMu.RLock()
	defer c.gatewayMu.RUnlock()
	return c.gatewayBundle
}

// GatewayReady waits for the in-process publisher. External publishers
// need a ready endpoint before they can register their own routes.
func (c *Compiler) GatewayReady() bool {
	gateway := c.GetGateway()
	return gateway != nil && gateway.hasPolicyRoutes
}

// CompileGateway builds the cross-tenant OPA gateway bundle. The bundle
// contains the shared global routes, the shared scope vocabulary, and
// per-tenant grants/roles/routes/principal-role membership so that
// authz_gateway.rego can enforce access for any external caller without
// knowing the tenant at compile time. The result is cached and replaces any
// prior gateway bundle. A tenant in denied gets no grants, no role mappings
// (reserved roles included), no memberships and the denied flag, whatever rows are passed for it.
func (c *Compiler) CompileGateway(
	tenantIDs []string,
	allGrants map[string][]*grants.Grant,
	allRoles map[string][]*roles.RoleEntry,
	vocabEntries []*vocabulary.ScopeEntry,
	allPrincipalRoles map[string]map[string][]string,
	denied map[string]bool,
) (*CachedBundle, error) {
	tenantRoutes := c.routes.AllTenantRoutes()
	globalRoutes := c.routes.GlobalRoutes()

	data, revision, err := buildGatewayBundle(tenantIDs, allGrants, allRoles, vocabEntries, allPrincipalRoles, denied, globalRoutes, tenantRoutes, c.cfg)
	if err != nil {
		return nil, fmt.Errorf("build gateway bundle: %w", err)
	}

	cached := &CachedBundle{
		hasPolicyRoutes: slices.ContainsFunc(c.routes.ListAll(), func(reg *routes.Registration) bool {
			return reg.Service == "policy-service" && reg.TenantID == "" && len(reg.Routes) > 0
		}),
		Data:       data,
		Revision:   revision,
		CompiledAt: time.Now().UTC(),
	}

	c.gatewayMu.Lock()
	c.gatewayBundle = cached
	c.gatewayMu.Unlock()

	return cached, nil
}

// marshalBudgetDocs builds and marshals the budget data documents:
// data/budgets (per-principal grant budgets), data/role_budgets (flat
// role → budget map for request-time role enforcement), and
// data/tenant_budget (rollup cap; null when unconfigured).
func marshalBudgetDocs(tenantGrants []*grants.Grant, roleEntries []*roles.RoleEntry, tenantBudget *tenantbudget.TenantBudget) (budgetsJSON, roleBudgetsJSON, tenantBudgetJSON []byte, err error) {
	budgetsJSON, err = json.Marshal(buildBudgets(tenantGrants, roleEntries))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal budgets: %w", err)
	}
	roleBudgetsJSON, err = json.Marshal(buildRoleBudgets(roleEntries))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal role budgets: %w", err)
	}
	tenantBudgetJSON, err = json.Marshal(buildTenantBudget(tenantBudget))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("marshal tenant budget: %w", err)
	}
	return budgetsJSON, roleBudgetsJSON, tenantBudgetJSON, nil
}

// requiresFromVocab builds the scope→requires index used to expand grants.
// A grant holding a scope with requires confers those scopes in the compiled
// effective set (never the stored grant), for example a GitHub category scope
// conferring the metadata read. Empty for ordinary scopes.
func requiresFromVocab(vocabEntries []*vocabulary.ScopeEntry) requiresIndex {
	m := make(map[string][]string)
	for _, e := range vocabEntries {
		if len(e.Requires) > 0 {
			m[e.Scope] = e.Requires
		}
	}
	return newRequiresIndex(m)
}

// requiresIndex holds the requires edges and the leaves each scope covers.
// A compile builds it once and expands every grant and role with it.
type requiresIndex struct {
	requires map[string][]string
	// coveredBy lists each scope's covered leaves in sorted order, which keeps the bundle hash deterministic.
	coveredBy map[string][]string
}

func newRequiresIndex(requiresMap map[string][]string) requiresIndex {
	coveredBy := make(map[string][]string, len(requiresMap))
	for _, leaf := range slices.Sorted(maps.Keys(requiresMap)) {
		for _, c := range policy.CoveringScopes(leaf) {
			coveredBy[c] = append(coveredBy[c], leaf)
		}
	}
	return requiresIndex{requires: requiresMap, coveredBy: coveredBy}
}

// expandRequires returns scopes plus, transitively, every scope required by a
// granted scope via the vocabulary "requires" edges. Deduplicated and cycle-safe.
//
// Expansion is prefix-aware: a scope confers the requires of every vocabulary leaf
// it *covers* (via the same ScopeCovers hierarchy the edge authorizes with), not
// only the leaf whose key matches it exactly. So a family/parent grant or role
// such as mcp:<server>:use confers each covered tool's requires.
func expandRequires(scopes []string, idx requiresIndex) []string {
	seen := make(map[string]struct{}, len(scopes))
	out := make([]string, 0, len(scopes))
	queue := append([]string(nil), scopes...)
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
		// A leaf's covering scopes include the leaf, so this also handles the exact-leaf case.
		for _, leaf := range idx.coveredBy[s] {
			queue = append(queue, idx.requires[leaf]...)
		}
	}
	return out
}

// mergeRoles builds the roles document: the derived reserved roles plus the
// tenant's stored roles. A stored row under a reserved name cannot override a
// reserved role. Every role except the built-ins takes its transitive requires,
// as grants do, for a role bundling an MCP tool scope to confer the tool's upstream scope.
func mergeRoles(reserved map[string][]string, stored []*roles.RoleEntry, requires requiresIndex) map[string][]string {
	merged := maps.Clone(reserved)
	for _, e := range stored {
		if !IsReservedRole(e.Role) {
			merged[e.Role] = e.Scopes
		}
	}
	for role, scopes := range merged {
		if !IsBuiltinRole(role) {
			merged[role] = expandRequires(scopes, requires)
		}
	}
	return merged
}

// marshalVocabulary builds the vocabulary data document, carrying the requires
// edges so both rego layers can resolve the delegator-leg scope projection.
func marshalVocabulary(vocabEntries []*vocabulary.ScopeEntry) ([]byte, error) {
	vocabDoc := vocabularyDocument{ScopeVocabulary: make(map[string]scopeEntry, len(vocabEntries))}
	for _, e := range vocabEntries {
		path := e.PathSegments
		if path == nil {
			path = []string{}
		}
		vocabDoc.ScopeVocabulary[e.Scope] = scopeEntry{
			ResourceType: e.ResourceType,
			Path:         path,
			Action:       e.Action,
			Requires:     e.Requires,
		}
	}
	vocabJSON, err := json.Marshal(vocabDoc)
	if err != nil {
		return nil, fmt.Errorf("marshal vocabulary: %w", err)
	}
	return vocabJSON, nil
}

// marshalPrincipalRoles builds the principal_roles data document. A nil map
// serializes to an empty document so rego lookups are undefined-safe.
func marshalPrincipalRoles(principalRoles map[string][]string) ([]byte, error) {
	if principalRoles == nil {
		principalRoles = map[string][]string{}
	}
	out, err := json.Marshal(principalRolesDocument{PrincipalRoles: principalRoles})
	if err != nil {
		return nil, fmt.Errorf("marshal principal roles: %w", err)
	}
	return out, nil
}

func buildBundle(tenantID string, tenantGrants []*grants.Grant, vocabEntries []*vocabulary.ScopeEntry, roleEntries []*roles.RoleEntry, tenantBudget *tenantbudget.TenantBudget, principalRoles map[string][]string, denied bool, routesDoc routesDocument, cfg Config) ([]byte, string, error) {
	// Build grants data document, expanding each grant's scopes with their
	// transitive requires (from the vocabulary) so both the edge OPA and upstream
	// services authorize on the effective set.
	requires := requiresFromVocab(vocabEntries)
	grantDoc := grantsDocument{Grants: make([]grantEntry, 0, len(tenantGrants)), ByPrincipal: map[string]map[string][]int{}, Denied: denied}
	reserved := ReservedRoles(vocabEntries)
	if denied {
		reserved = map[string][]string{}
	}
	for _, g := range tenantGrants {
		grantDoc.add(grantEntry{
			ID:                 g.ID,
			PrincipalType:      string(g.PrincipalType),
			PrincipalID:        g.PrincipalID,
			Scopes:             expandRequires(g.Scopes, requires),
			DelegationRequired: g.DelegationRequired,
		})
	}
	grantsJSON, err := json.Marshal(grantDoc)
	if err != nil {
		return nil, "", fmt.Errorf("marshal grants: %w", err)
	}

	// Build vocabulary data document (including requires edges).
	vocabJSON, err := marshalVocabulary(vocabEntries)
	if err != nil {
		return nil, "", err
	}

	// Build principal_roles data document (delegator-leg role resolution).
	principalRolesJSON, err := marshalPrincipalRoles(principalRoles)
	if err != nil {
		return nil, "", err
	}

	rolesDoc := newRolesDocument(mergeRoles(reserved, roleEntries, requires))
	rolesJSON, err := json.Marshal(rolesDoc)
	if err != nil {
		return nil, "", fmt.Errorf("marshal roles: %w", err)
	}

	// Build routes data document (method+path → required scope for OPA Envoy plugin).
	routesJSON, err := json.Marshal(routesDoc)
	if err != nil {
		return nil, "", fmt.Errorf("marshal routes: %w", err)
	}

	// Build config data document (cluster-specific values for authz.rego).
	cfgJSON, err := json.Marshal(configDocument{
		JWKSURL:            cfg.JWKSURL,
		Issuer:             cfg.Issuer,
		Audience:           cfg.Audience,
		TelemetryCollector: cfg.TelemetryCollector,
	})
	if err != nil {
		return nil, "", fmt.Errorf("marshal config: %w", err)
	}

	// Build the three budget data documents (role_budgets, budgets, tenant_budget).
	budgetsJSON, roleBudgetsJSON, tenantBudgetJSON, err := marshalBudgetDocs(tenantGrants, roleEntries, tenantBudget)
	if err != nil {
		return nil, "", err
	}

	files := []tarEntry{
		{"policy/authz.rego", []byte(authzRego)},
		{"policy/budget.rego", []byte(budgetRego)},
		{"grants/data.json", grantsJSON},
		{"vocabulary/data.json", vocabJSON},
		{"roles/data.json", rolesJSON},
		{"principal_roles/data.json", principalRolesJSON},
		{"routes/data.json", routesJSON},
		{"config/data.json", cfgJSON},
		{"budgets/data.json", budgetsJSON},
		{"role_budgets/data.json", roleBudgetsJSON},
		{"tenant_budget/data.json", tenantBudgetJSON},
	}
	revision := contentRevision(tenantID, files)
	mf := manifest{
		Revision: revision,
		Roots:    []string{"kora/authz", "kora/budget", "grants", "vocabulary", "roles", "principal_roles", "routes", "config", "budgets", "role_budgets", "tenant_budget"},
		Metadata: &metadata{TenantID: tenantID},
	}
	manifestJSON, err := json.Marshal(mf)
	if err != nil {
		return nil, "", fmt.Errorf("marshal manifest: %w", err)
	}

	bundleBytes, err := writeTarGz(append([]tarEntry{{".manifest", manifestJSON}}, files...))
	if err != nil {
		return nil, "", err
	}
	return bundleBytes, revision, nil
}

// contentRevision returns prefix plus a SHA-256 of the bundle files. Pods with
// the same inputs compute the same revision.
func contentRevision(prefix string, files []tarEntry) string {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s\x00%d\x00", f.name, len(f.data))
		h.Write(f.data)
	}
	return prefix + "-" + hex.EncodeToString(h.Sum(nil)[:16])
}

// tarModTime is the modification time of every bundle entry. A fixed time keeps the bytes identical across compiles.
var tarModTime = time.Unix(0, 0).UTC()

type tarEntry struct {
	name string
	data []byte
}

func writeTarGz(files []tarEntry) ([]byte, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	for _, f := range files {
		hdr := &tar.Header{
			Name:    f.name,
			Mode:    0o644,
			Size:    int64(len(f.data)),
			ModTime: tarModTime,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("write tar header %s: %w", f.name, err)
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, fmt.Errorf("write tar entry %s: %w", f.name, err)
		}
	}

	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("close tar: %w", err)
	}
	if err := gw.Close(); err != nil {
		return nil, fmt.Errorf("close gzip: %w", err)
	}
	return buf.Bytes(), nil
}

// buildGatewayBundle constructs the cross-tenant gateway bundle tar.gz.
//
// Layout:
//
//	.manifest
//	policy/authz_gateway.rego
//	config/data.json                       — jwks_url, issuer, audience, frontend_host
//	routes/data.json                       — global (SYSTEM) route→scope mappings
//	vocabulary/data.json                   — the shared scope vocabulary (requires edges
//	                                         for the delegator-leg scope projection)
//	tenants/<tenantID>/grants/data.json    — grants for that tenant
//	tenants/<tenantID>/roles/data.json     — roles for that tenant
//	tenants/<tenantID>/routes/data.json    — tenant-specific route→scope mappings
//	tenants/<tenantID>/principal_roles/data.json — user→role membership snapshot
func buildGatewayBundle(
	tenantIDs []string,
	allGrants map[string][]*grants.Grant,
	allRoles map[string][]*roles.RoleEntry,
	vocabEntries []*vocabulary.ScopeEntry,
	allPrincipalRoles map[string]map[string][]string,
	denied map[string]bool,
	globalRoutes []routes.RouteScope,
	tenantRoutes map[string][]routes.RouteScope,
	cfg Config,
) ([]byte, string, error) {
	cfgJSON, err := json.Marshal(gatewayConfigDocument{
		JWKSURL:      cfg.JWKSURL,
		Issuer:       cfg.Issuer,
		Audience:     cfg.Audience,
		FrontendHost: cfg.FrontendHost,
	})
	if err != nil {
		return nil, "", fmt.Errorf("marshal gateway config: %w", err)
	}

	globalRoutesDoc := routesDocument{RouteScopes: globalRoutes}
	globalRoutesJSON, err := json.Marshal(globalRoutesDoc)
	if err != nil {
		return nil, "", fmt.Errorf("marshal global routes: %w", err)
	}

	vocabJSON, err := marshalVocabulary(vocabEntries)
	if err != nil {
		return nil, "", err
	}

	files := []tarEntry{
		{"policy/authz_gateway.rego", []byte(authzGatewayRego)},
		{"config/data.json", cfgJSON},
		{"routes/data.json", globalRoutesJSON},
		{"vocabulary/data.json", vocabJSON},
	}

	// Expand requires here as the per-tenant bundle does; edge and sidecar
	// must authorize on the same effective set.
	requires := requiresFromVocab(vocabEntries)
	reservedRoles := ReservedRoles(vocabEntries)
	for _, tenantID := range tenantIDs {
		tenantGrants, tenantRoles, tenantPrincipalRoles, tenantReserved := allGrants[tenantID], allRoles[tenantID], allPrincipalRoles[tenantID], reservedRoles
		if denied[tenantID] {
			tenantGrants, tenantRoles, tenantPrincipalRoles, tenantReserved = nil, nil, nil, map[string][]string{}
		}
		grantDoc := grantsDocument{Grants: make([]grantEntry, 0), ByPrincipal: map[string]map[string][]int{}, Denied: denied[tenantID]}
		for _, g := range tenantGrants {
			grantDoc.add(grantEntry{
				ID:                 g.ID,
				PrincipalType:      string(g.PrincipalType),
				PrincipalID:        g.PrincipalID,
				Scopes:             expandRequires(g.Scopes, requires),
				DelegationRequired: g.DelegationRequired,
			})
		}
		var grantJSON, rolesJSON, tRoutesJSON []byte
		grantJSON, err = json.Marshal(grantDoc)
		if err != nil {
			return nil, "", fmt.Errorf("marshal grants for tenant %s: %w", tenantID, err)
		}

		gatewayRoles := newRolesDocument(mergeRoles(tenantReserved, tenantRoles, requires))
		gatewayRoles.RoleScopes = nil
		rolesJSON, err = json.Marshal(gatewayRoles)
		if err != nil {
			return nil, "", fmt.Errorf("marshal roles for tenant %s: %w", tenantID, err)
		}

		tRoutes := tenantRoutes[tenantID]
		tRoutesJSON, err = json.Marshal(routesDocument{RouteScopes: tRoutes})
		if err != nil {
			return nil, "", fmt.Errorf("marshal routes for tenant %s: %w", tenantID, err)
		}

		principalRolesJSON, prErr := marshalPrincipalRoles(tenantPrincipalRoles)
		if prErr != nil {
			return nil, "", fmt.Errorf("tenant %s: %w", tenantID, prErr)
		}

		prefix := "tenants/" + tenantID + "/"
		files = append(files,
			tarEntry{prefix + "grants/data.json", grantJSON},
			tarEntry{prefix + "roles/data.json", rolesJSON},
			tarEntry{prefix + "routes/data.json", tRoutesJSON},
			tarEntry{prefix + "principal_roles/data.json", principalRolesJSON},
		)
	}

	revision := contentRevision("gateway", files)
	mf := manifest{
		Revision: revision,
		Roots:    []string{"kora/authz_gateway", "routes", "config", "vocabulary", "tenants"},
	}
	manifestJSON, err := json.Marshal(mf)
	if err != nil {
		return nil, "", fmt.Errorf("marshal gateway manifest: %w", err)
	}
	files = append([]tarEntry{{".manifest", manifestJSON}}, files...)

	bundleBytes, err := writeTarGz(files)
	if err != nil {
		return nil, "", err
	}
	return bundleBytes, revision, nil
}
