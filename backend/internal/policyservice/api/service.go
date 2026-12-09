package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// ErrInvalidPrincipalType is returned when principal_type is not a known value.
var ErrInvalidPrincipalType = errors.New("principal_type must be AGENT, HUMAN, PAT, or SERVICE")

// ErrTenantScopeDeclaration is returned when a tenant-scoped registration
// declares scopes. The vocabulary is global and only SYSTEM services write it.
var ErrTenantScopeDeclaration = errors.New("tenant route registrations cannot declare scopes")

// ErrInvalidRegistration is returned for a registration the policy service
// refuses outright: an empty scope declaration, or a tenant route with no
// scope or no path prefix.
var ErrInvalidRegistration = errors.New("invalid route registration")

// ScopeVocabularyError is returned when a grant includes a scope that is not
// registered in the scope vocabulary.
type ScopeVocabularyError struct {
	Scope string
}

func (e *ScopeVocabularyError) Error() string {
	return fmt.Sprintf("scope %q is not in the scope vocabulary", e.Scope)
}

// isStructurallyValidEgressScope reports whether scope is a well-formed egress
// connectivity-posture scope. Egress scopes name a destination HOST (data, not
// a catalog capability), so the grant path validates them structurally instead
// of against the bounded scope vocabulary. Accepted shapes (see ADR
// 2026-06-06-jit-credential-brokering-egress-gateway, Amendment 2026-06-07):
//
//	egress:connect              open — any host (no host segment)
//	egress:<host>:connect       exact host, or wildcard "*" / "*.suffix"
//	egress:<host>:connector     a host a connector reaches (Amendment 5)
//
// The host segment must be non-empty and free of whitespace, "/", and ":" — a
// colon would denote an IPv6 literal (a v1 non-goal) or a malformed scope. The
// host's DNS validity is not enforced here: a host that never matches simply
// authorizes nothing, and the rego matcher (_host_matches) is the runtime gate.
func isStructurallyValidEgressScope(scope string) bool {
	if scope == "egress:connect" {
		return true
	}
	rest, ok := strings.CutPrefix(scope, "egress:")
	if !ok {
		return false
	}
	host, ok := strings.CutSuffix(rest, ":connect")
	if !ok {
		host, ok = strings.CutSuffix(rest, ":connector")
	}
	if !ok {
		return false
	}
	return host != "" && !strings.ContainsAny(host, " \t:/")
}

// qualifiedConnectionScopeBase recognizes a repository/resource-qualified
// connection scope — connection:<name>:<category>:<qualifier>:<verb> — and
// returns its unqualified base (the qualifier segment removed). Qualifiers are
// grant data, not vocabulary (they name upstream resources — repositories,
// namespaces — an open set), so the grant path validates them structurally: the
// scope is grantable when its base exists in the vocabulary and the qualifier
// segment is a well-formed, lowercase resource name. See
// docs/adr/2026-07-22-connection-scope-qualifiers.md.
func qualifiedConnectionScopeBase(scope string) (string, bool) {
	parts := strings.Split(scope, ":")
	if len(parts) < 5 || parts[0] != "connection" {
		return "", false
	}
	qualifier := parts[len(parts)-2]
	if qualifier == "" || qualifier != strings.ToLower(qualifier) || strings.ContainsAny(qualifier, " \t/*") {
		return "", false
	}
	base := make([]string, 0, len(parts)-1)
	base = append(base, parts[:len(parts)-2]...)
	base = append(base, parts[len(parts)-1])
	return strings.Join(base, ":"), true
}

// isTriggerFireScope reports whether scope is trigger:<trigger-id>:fire for a canonical UUID trigger id.
// Trigger ids are data, so the vocabulary holds only trigger:fire and grants accept the per-trigger form by shape.
func isTriggerFireScope(scope string) bool {
	rest, ok := strings.CutPrefix(scope, "trigger:")
	if !ok {
		return false
	}
	id, ok := strings.CutSuffix(rest, ":fire")
	if !ok {
		return false
	}
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

// bundleSlug is a skill bundle slug: a DNS label, as skills-service requires.
var bundleSlug = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// isBundleUseScope reports whether scope is skills:bundle:<slug>:use. Bundle
// slugs are tenant data, so the vocabulary holds only skills:bundle:use and
// grants accept the per-bundle form by shape, as per-trigger fire scopes.
func isBundleUseScope(scope string) bool {
	rest, ok := strings.CutPrefix(scope, "skills:bundle:")
	if !ok {
		return false
	}
	slug, ok := strings.CutSuffix(rest, ":use")
	return ok && bundleSlug.MatchString(slug)
}

// validateScopes checks every scope against the vocabulary. A resource-qualified
// connection scope is valid when its unqualified base is in the vocabulary.
// For a grant, per-host egress, per-trigger fire and per-bundle use scopes name
// data and are checked by shape (ADR 2026-06-06, Amendment 2026-06-07). A role
// can qualify a registered bundle scope by slug. Per-host egress and
// per-trigger fire remain grant-only.
func validateScopes(ctx context.Context, exists func(context.Context, string) (bool, error), scopes []string, grant bool) error {
	for _, scope := range scopes {
		if grant && (isStructurallyValidEgressScope(scope) || isTriggerFireScope(scope) || isBundleUseScope(scope)) {
			continue
		}
		lookup := scope
		if isBundleUseScope(scope) {
			lookup = "skills:bundle:use"
		}
		ok, err := exists(ctx, lookup)
		if err != nil {
			return fmt.Errorf("vocabulary check: %w", err)
		}
		if base, qualified := qualifiedConnectionScopeBase(scope); !ok && qualified {
			if ok, err = exists(ctx, base); err != nil {
				return fmt.Errorf("vocabulary check: %w", err)
			}
		}
		if !ok {
			return &ScopeVocabularyError{Scope: scope}
		}
	}
	return nil
}

// recompileDebounce is the delay before a bundle recompilation fires. Multiple
// writes within this window are coalesced into a single recompilation.
const recompileDebounce = 500 * time.Millisecond

// gatewayRecompileDebounce is slightly longer than per-tenant debounce because
// the gateway bundle loads all tenant data and is more expensive to compile.
const gatewayRecompileDebounce = 1 * time.Second

// RebuildInterval is how often every pod rebuilds every bundle from Postgres.
// It bounds how long a pod serves a bundle that misses another pod's write.
const RebuildInterval = 5 * time.Second

// routeRegistrationTTL is how long a registration outlives its service's last registration call.
const routeRegistrationTTL = 5 * time.Minute

// routeRegistrations is the Postgres table of route registrations shared by every pod.
type routeRegistrations interface {
	Upsert(ctx context.Context, reg *routes.Registration) (bool, error)
	List(ctx context.Context) ([]*routes.Registration, error)
	DeleteStale(ctx context.Context, ttl time.Duration) (int64, error)
}

// tenantLister names every tenant a global policy change affects. The bundle
// server implements it by unioning the tenant registry with the tenants that
// hold grants and the tenants that hold routes.
type tenantLister interface {
	KnownTenantIDs(ctx context.Context) ([]string, error)
}

// Service orchestrates grant, role, vocabulary, and bundle management, including the
// bundle recompilation side-effect triggered on every write.
type Service struct {
	grantRepo        grants.Repository
	vocabRepo        vocabulary.Repository
	roleRepo         roles.Repository
	tenantBudgetRepo tenantbudget.Repository
	bundleSrv        *bundle.Server
	tenants          tenantLister
	routeStore       *routes.Store
	routeRepo        routeRegistrations
	logger           logging.Logger

	// routesMu orders route store refreshes. The last refresh always holds the latest table read.
	routesMu sync.Mutex

	// recompileMu protects every field below from concurrent access.
	recompileMu     sync.Mutex
	recompileTimers map[string]*time.Timer
	lastWriteAt     map[string]time.Time

	// lastKnownTenants is the tenant set a global registration last compared
	// itself against. A registry-only tenant (no grants, no routes of its own)
	// moves this set without moving anything upsertDeclaredScopes or
	// pruneOwnedScopes would notice, so it is tracked separately.
	lastKnownTenants []string
	// recompileAllHealthy and gatewayRecompileHealthy report whether the most
	// recent asynchronous recompile of that kind confirmed success.
	// scheduleRecompileAll and scheduleGatewayRecompile are fire-and-forget:
	// a transient failure there is otherwise invisible to the next
	// registration, and once that registration finds nothing new to compile
	// it would never retry.
	recompileAllHealthy     bool
	gatewayRecompileHealthy bool

	gatewayRecompileTimer *time.Timer
}

// NewService creates a Service wired to the provided repositories and bundle server.
func NewService(
	grantRepo grants.Repository,
	vocabRepo vocabulary.Repository,
	roleRepo roles.Repository,
	tenantBudgetRepo tenantbudget.Repository,
	bundleSrv *bundle.Server,
	routeStore *routes.Store,
	routeRepo routeRegistrations,
	logger logging.Logger,
) *Service {
	return &Service{
		grantRepo:        grantRepo,
		vocabRepo:        vocabRepo,
		roleRepo:         roleRepo,
		tenantBudgetRepo: tenantBudgetRepo,
		bundleSrv:        bundleSrv,
		tenants:          bundleSrv,
		routeStore:       routeStore,
		routeRepo:        routeRepo,
		logger:           logger,
		recompileTimers:  make(map[string]*time.Timer),
		lastWriteAt:      make(map[string]time.Time),
		// Nothing has failed yet. The startup rebuild sets both flags before any service registers.
		recompileAllHealthy:     true,
		gatewayRecompileHealthy: true,
	}
}

// BundleHandler returns the HTTP handler that serves compiled OPA bundles to
// enforcement points. Registered by the Controller at GET /bundles/{tenant_id}.
func (s *Service) BundleHandler() http.Handler {
	return s.bundleSrv
}

// GatewayBundleHandler returns the HTTP handler that serves the cross-tenant
// gateway bundle. Registered by the Controller at GET /bundles/gateway.
func (s *Service) GatewayBundleHandler() http.HandlerFunc {
	return s.bundleSrv.ServeGatewayHTTP
}

// CreateGrant persists a grant after validating principal type and scopes.
// delegationRequired stamps the fail-closed delegated-agent marker on the grant
// (delegated-agent-identity ADR, Decision 2); false for ordinary grants.
func (s *Service) CreateGrant(ctx context.Context, tenantID string, principalType grants.PrincipalType, principalID string, scopes []string, budget *grants.BudgetAssignment, delegationRequired bool) (*grants.Grant, error) {
	switch principalType {
	case grants.PrincipalTypeAgent, grants.PrincipalTypeHuman, grants.PrincipalTypePAT, grants.PrincipalTypeService:
	default:
		return nil, ErrInvalidPrincipalType
	}

	if err := validateScopes(ctx, s.vocabRepo.Exists, scopes, true); err != nil {
		return nil, err
	}

	g := &grants.Grant{
		TenantID:           tenantID,
		PrincipalType:      principalType,
		PrincipalID:        principalID,
		Scopes:             scopes,
		Budget:             budget,
		DelegationRequired: delegationRequired,
	}
	if err := s.grantRepo.Create(ctx, g); err != nil {
		return nil, fmt.Errorf("create grant: %w", err)
	}

	s.recordWrite(g.TenantID)
	s.scheduleRecompile(ctx, g.TenantID)
	s.scheduleGatewayRecompile(ctx)
	return g, nil
}

func (s *Service) GetGrant(ctx context.Context, id string) (*grants.Grant, error) {
	return s.grantRepo.GetByID(ctx, id)
}

// UpsertTenantBudget creates or replaces the tenant's rollup spending cap and
// schedules a bundle recompile so enforcement picks it up.
func (s *Service) UpsertTenantBudget(ctx context.Context, tenantID string, limitUSD float64, cadence string) (*tenantbudget.TenantBudget, error) {
	tb := &tenantbudget.TenantBudget{TenantID: tenantID, LimitUSD: limitUSD, ResetCadence: cadence}
	if err := s.tenantBudgetRepo.Upsert(ctx, tb); err != nil {
		return nil, err
	}
	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	return tb, nil
}

// GetTenantBudget returns the tenant's rollup spending cap.
func (s *Service) GetTenantBudget(ctx context.Context, tenantID string) (*tenantbudget.TenantBudget, error) {
	return s.tenantBudgetRepo.Get(ctx, tenantID)
}

// DeleteTenantBudget removes the tenant's rollup spending cap and schedules a
// bundle recompile.
func (s *Service) DeleteTenantBudget(ctx context.Context, tenantID string) error {
	if err := s.tenantBudgetRepo.Delete(ctx, tenantID); err != nil {
		return err
	}
	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	return nil
}

// UpdateGrantBudget replaces the budget assignment on an existing grant in
// place. The grant ID is preserved so the period's spend-attribution counters
// remain attached. A nil budget removes the assignment.
func (s *Service) UpdateGrantBudget(ctx context.Context, id, tenantID string, budget *grants.BudgetAssignment) (*grants.Grant, error) {
	if err := s.grantRepo.UpdateBudget(ctx, id, tenantID, budget); err != nil {
		return nil, err
	}
	g, err := s.grantRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	s.scheduleGatewayRecompile(ctx)
	return g, nil
}

func (s *Service) DeleteGrant(ctx context.Context, id string, tenantID string) error {
	if err := s.grantRepo.Delete(ctx, id, tenantID); err != nil {
		return err
	}
	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	s.scheduleGatewayRecompile(ctx)
	return nil
}

func (s *Service) ListGrants(ctx context.Context, tenantID string, principalType grants.PrincipalType, principalID string, limit, offset int) ([]*grants.Grant, int, error) {
	return s.grantRepo.List(ctx, tenantID, principalType, principalID, limit, offset)
}

func (s *Service) ListVocabulary(ctx context.Context, resourceType string) ([]*vocabulary.ScopeEntry, error) {
	return s.vocabRepo.List(ctx, resourceType)
}

// ListVocabularyWithUsage returns all scopes with grant and role usage counts
// scoped to a specific tenant. Reserved roles are derived and never stored:
// role_count is raised here for each reserved role holding the scope.
func (s *Service) ListVocabularyWithUsage(ctx context.Context, resourceType, tenantID string) ([]*vocabulary.ScopeEntryWithUsage, error) {
	entries, err := s.vocabRepo.ListWithUsage(ctx, resourceType, tenantID)
	if err != nil {
		return nil, err
	}
	reserved, err := s.reservedRoles(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		for _, scopes := range reserved {
			if slices.Contains(scopes, e.Scope) {
				e.RoleCount++
			}
		}
	}
	return entries, nil
}

// reservedRoles derives the reserved roles' scopes from the current vocabulary.
func (s *Service) reservedRoles(ctx context.Context) (map[string][]string, error) {
	vocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("list vocabulary: %w", err)
	}
	return bundle.ReservedRoles(vocab), nil
}

// Stats returns aggregate counts across grants, roles, vocabulary, routes,
// and bundle compilation status for a tenant.
func (s *Service) Stats(ctx context.Context, tenantID string) (*statsResponse, error) {
	grantTotal, grantByType, err := s.grantRepo.CountByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("count grants: %w", err)
	}

	customRoleCount, err := s.roleRepo.CountByTenant(ctx, tenantID, bundle.ReservedRoleNames)
	if err != nil {
		return nil, fmt.Errorf("count roles: %w", err)
	}

	vocabByType, err := s.vocabRepo.CountByResourceType(ctx)
	if err != nil {
		return nil, fmt.Errorf("count vocabulary: %w", err)
	}
	vocabTotal := 0
	for _, c := range vocabByType {
		vocabTotal += c
	}

	allRoutes := s.routeStore.ListAll()
	routeTotal := 0
	for _, reg := range allRoutes {
		routeTotal += len(reg.Routes)
	}

	// Bundle status: only return status for the requested tenant to avoid
	// leaking other tenant identifiers and bundle timestamps.
	tenantBundles := []tenantBundleStatus{}
	cached := s.bundleSrv.Compiler().Get(tenantID)
	if cached != nil {
		status := "current"
		s.recompileMu.Lock()
		if lastWrite, ok := s.lastWriteAt[tenantID]; ok && lastWrite.After(cached.CompiledAt) {
			status = "stale"
		}
		s.recompileMu.Unlock()
		tenantBundles = append(tenantBundles, tenantBundleStatus{
			TenantID:       tenantID,
			LastCompiledAt: cached.CompiledAt.Format("2006-01-02T15:04:05Z07:00"),
			Status:         status,
		})
	}

	return &statsResponse{
		Grants: grantStats{
			Total:           grantTotal,
			ByPrincipalType: grantByType,
		},
		Roles: roleStats{
			Total:    len(bundle.ReservedRoleNames) + customRoleCount,
			Reserved: len(bundle.ReservedRoleNames),
			Custom:   customRoleCount,
		},
		Vocabulary: vocabStats{
			Total:          vocabTotal,
			ByResourceType: vocabByType,
		},
		Routes: routeStats{
			Total: routeTotal,
		},
		Bundles: bundleStats{
			Tenants: tenantBundles,
		},
	}, nil
}

func (s *Service) GetScope(ctx context.Context, scope string) (*vocabulary.ScopeEntry, error) {
	return s.vocabRepo.GetByScope(ctx, scope)
}

// EffectiveScopeEntries returns one vocabulary entry per scope, in input order,
// built from vocab (the list that resolved the scopes, so no further read). A
// scope with no vocabulary entry (for example an egress scope) gets an entry
// holding the scope string with empty metadata. The result is never nil.
func EffectiveScopeEntries(scopes []string, vocab []*vocabulary.ScopeEntry) []*vocabulary.ScopeEntry {
	byScope := make(map[string]*vocabulary.ScopeEntry, len(vocab))
	for _, e := range vocab {
		byScope[e.Scope] = e
	}
	entries := make([]*vocabulary.ScopeEntry, 0, len(scopes))
	for _, sc := range scopes {
		if e, ok := byScope[sc]; ok {
			entries = append(entries, &vocabulary.ScopeEntry{
				Scope:        e.Scope,
				ResourceType: e.ResourceType,
				PathSegments: append([]string{}, e.PathSegments...),
				Action:       e.Action,
				Description:  e.Description,
			})
			continue
		}
		entries = append(entries, &vocabulary.ScopeEntry{Scope: sc, PathSegments: []string{}})
	}
	return entries
}

// EffectiveScopes returns the union of all scopes a principal holds, derived from
// its OIDC roles (reserved + custom) and any explicit grants matching its type + id.
// Used by the effective-scopes endpoint (PAT scope selector UI) and by the grant
// anti-escalation ceiling.
//
// Roles are credited only for HUMAN principals — the edge (authz_gateway.rego)
// grants role-based authz to HUMAN only, so crediting a non-HUMAN token's `roles`
// claim here would let it assign, via the ceiling, scopes it cannot itself exercise.
// Grants apply to every principal type (an AGENT orchestrating the platform uses
// its own grants regardless of type).
func (s *Service) EffectiveScopes(ctx context.Context, tenantID, principalType, principalID string, principalRoles []string) ([]string, error) {
	scopes, _, err := s.effectiveScopes(ctx, tenantID, principalType, principalID, principalRoles)
	return scopes, err
}

// effectiveScopes is EffectiveScopes that also returns the vocabulary list it
// read. The list is nil when the principal holds nothing and none was read.
func (s *Service) effectiveScopes(ctx context.Context, tenantID, principalType, principalID string, principalRoles []string) ([]string, []*vocabulary.ScopeEntry, error) {
	// An empty type or ID would match every grant in the tenant. The bundle grants such a principal nothing.
	if principalType == "" || principalID == "" {
		return []string{}, nil, nil
	}
	grantList, _, err := s.grantRepo.List(ctx, tenantID, grants.PrincipalType(principalType), principalID, 0, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("list grants: %w", err)
	}
	// One delegation-marked grant makes the bundle refuse every autonomous allow
	// path to the principal, its other grants and roles included.
	if slices.ContainsFunc(grantList, func(g *grants.Grant) bool { return g.DelegationRequired }) {
		return []string{}, nil, nil
	}

	scopeSet := make(map[string]struct{})
	builtinSet := make(map[string]struct{})
	if grants.PrincipalType(principalType) == grants.PrincipalTypeHuman {
		if err = s.addRoleScopes(ctx, tenantID, principalRoles, scopeSet, builtinSet); err != nil {
			return nil, nil, err
		}
	}
	for _, g := range grantList {
		for _, sc := range g.Scopes {
			scopeSet[sc] = struct{}{}
		}
	}

	// Expand family-level scopes (e.g. "inference:anthropic:use") to also include
	// any more-specific vocabulary entries they cover (e.g. "inference:anthropic:claude-sonnet-4-6:use").
	// This lets users create PATs with finer-grained scopes when they hold a
	// parent scope that implies access to all children. Requires are expanded
	// too, so the ceiling matches what the bundle grants.
	allVocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		return nil, nil, fmt.Errorf("list vocabulary for scope expansion: %w", err)
	}
	expandScopeFamily(allVocab, scopeSet)
	result := bundle.ExpandRequires(slices.Collect(maps.Keys(scopeSet)), allVocab)
	// Built-in role scopes take no requires expansion, as in the bundle.
	expandScopeFamily(allVocab, builtinSet)
	for sc := range builtinSet {
		if !slices.Contains(result, sc) {
			result = append(result, sc)
		}
	}
	sort.Strings(result)
	return result, allVocab, nil
}

// addRoleScopes populates scopeSet with scopes derived from the principal's OIDC
// roles, and builtinSet with the scopes of its built-in kora-* roles.
func (s *Service) addRoleScopes(ctx context.Context, tenantID string, principalRoles []string, scopeSet, builtinSet map[string]struct{}) error {
	var reserved map[string][]string
	for _, role := range principalRoles {
		role = strings.TrimSpace(role)
		if role == "" {
			continue
		}
		if bundle.IsReservedRole(role) {
			if reserved == nil {
				var err error
				if reserved, err = s.reservedRoles(ctx); err != nil {
					return err
				}
			}
			target := scopeSet
			if bundle.IsBuiltinRole(role) {
				target = builtinSet
			}
			for _, sc := range reserved[role] {
				target[sc] = struct{}{}
			}
			continue
		}
		entry, err := s.roleRepo.GetByRole(ctx, tenantID, role)
		if err != nil {
			if !errors.Is(err, roles.ErrRoleNotFound) {
				return fmt.Errorf("get role scopes: %w", err)
			}
			continue
		}
		for _, sc := range entry.Scopes {
			scopeSet[sc] = struct{}{}
		}
	}
	return nil
}

// expandScopeFamily expands each scope in scopeSet to also include any
// vocabulary entries covered by that scope (parent implies children).
// An entry is covered when one of its covering scopes is held.
func expandScopeFamily(allVocab []*vocabulary.ScopeEntry, scopeSet map[string]struct{}) {
	for _, entry := range allVocab {
		for _, c := range policy.CoveringScopes(entry.Scope) {
			if _, ok := scopeSet[c]; ok {
				scopeSet[entry.Scope] = struct{}{}
				break
			}
		}
	}
}

// UpsertRole creates or replaces the scope mapping for a role within a tenant.
// Scopes are validated as for grants, except that per-host and connector egress
// scopes stay agent grants: a role holds only egress scopes registered in the
// vocabulary. Reserved roles cannot be modified.
func (s *Service) UpsertRole(ctx context.Context, tenantID, role string, scopes []string, budget *roles.BudgetAssignment) (*roles.RoleEntry, error) {
	if bundle.IsReservedRole(role) {
		return nil, &ReservedRoleError{Role: role}
	}
	if err := validateScopes(ctx, s.vocabRepo.Exists, scopes, false); err != nil {
		return nil, err
	}
	entry := &roles.RoleEntry{TenantID: tenantID, Role: role, Scopes: scopes, Budget: budget}
	if err := s.roleRepo.Upsert(ctx, entry); err != nil {
		return nil, fmt.Errorf("upsert role: %w", err)
	}
	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	s.scheduleGatewayRecompile(ctx)
	return entry, nil
}

// UpdateRoleBudget sets or clears a role's budget and leaves its scopes alone.
// Reserved roles carry no budget.
func (s *Service) UpdateRoleBudget(ctx context.Context, tenantID, role string, budget *roles.BudgetAssignment) (*roles.RoleEntry, error) {
	if bundle.IsReservedRole(role) {
		return nil, &ReservedRoleError{Role: role}
	}
	entry, err := s.roleRepo.UpdateBudget(ctx, tenantID, role, budget)
	if err != nil {
		return nil, fmt.Errorf("update role budget: %w", err)
	}
	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	s.scheduleGatewayRecompile(ctx)
	return entry, nil
}

// GetRole returns the scope mapping for a specific role within a tenant.
// A reserved role is derived from the vocabulary.
func (s *Service) GetRole(ctx context.Context, tenantID, role string) (*roles.RoleEntry, error) {
	if !bundle.IsReservedRole(role) {
		return s.roleRepo.GetByRole(ctx, tenantID, role)
	}
	vocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("list vocabulary: %w", err)
	}
	return reservedRoleEntry(tenantID, role, vocab), nil
}

// ListRoles returns all role→scope mappings for a tenant, with the derived
// reserved roles prepended on the first page so the dashboard can display them.
func (s *Service) ListRoles(ctx context.Context, tenantID string, limit, offset int) ([]*roles.RoleEntry, error) {
	// A stored row under a reserved name is never compiled, so it is not listed.
	custom, err := s.roleRepo.ListByTenant(ctx, tenantID, bundle.ReservedRoleNames, limit, offset)
	if err != nil {
		return nil, err
	}

	// Only prepend reserved roles on the first page.
	if offset > 0 {
		return custom, nil
	}

	vocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("list vocabulary: %w", err)
	}
	out := make([]*roles.RoleEntry, 0, len(bundle.ReservedRoleNames)+len(custom))
	for _, role := range bundle.ReservedRoleNames {
		out = append(out, reservedRoleEntry(tenantID, role, vocab))
	}
	return append(out, custom...), nil
}

// reservedRoleEntry builds the API view of a reserved role. A built-in role
// lists the declared scopes the vocabulary does not hold yet as unregistered.
func reservedRoleEntry(tenantID, role string, vocab []*vocabulary.ScopeEntry) *roles.RoleEntry {
	entry := &roles.RoleEntry{ID: "reserved-" + role, TenantID: tenantID, Role: role, Reserved: true}
	if role == bundle.PlatformAdminRole {
		entry.Scopes = bundle.AdminScopes(vocab)
	} else {
		entry.Scopes, entry.UnregisteredScopes = bundle.BuiltinRoleScopes(role, vocab)
	}
	return entry
}

// DeleteRole removes the scope mapping for a role within a tenant.
func (s *Service) DeleteRole(ctx context.Context, tenantID, role string) error {
	if bundle.IsReservedRole(role) {
		return &ReservedRoleError{Role: role}
	}
	if err := s.roleRepo.Delete(ctx, tenantID, role); err != nil {
		return err
	}
	s.recordWrite(tenantID)
	s.scheduleRecompile(ctx, tenantID)
	s.scheduleGatewayRecompile(ctx)
	return nil
}

// ListRoutes returns all registered route→scope mappings across all services and tenants.
func (s *Service) ListRoutes() []*routes.Registration {
	return s.routeStore.ListAll()
}

// RegisterRoutes stores a service's route→scope mappings and upserts any declared
// scopes into the vocabulary. A service updates only the scopes it registered
// first; a declaration of another service's scope is skipped with a warning.
//
// Tenant-scoped registrations (tenantID != "") cannot declare scopes, and every
// required scope must already exist in the vocabulary.
// Global registrations (tenantID == "") trigger recompilation for all tenants.
func (s *Service) RegisterRoutes(ctx context.Context, service, tenantID string, routeScopes []routes.RouteScope, scopeDecls []routes.ScopeDeclaration) error {
	return s.RegisterRoutesWithPrune(ctx, service, tenantID, routeScopes, scopeDecls, true)
}

// RegisterRoutesWithPrune is RegisterRoutes with explicit control over the
// destructive orphan-prune. With prune=false, a global registration upserts the
// declared scopes but does NOT run DeleteOrphans/PurgeScopeFromAll — the
// tool-gateway uses this to publish newly-discovered tools while its
// introspection keep-list is still incomplete, so a partial list cannot revoke
// live mcp scopes from grants and roles. Tenant registrations never prune, so
// prune is a no-op for them.
func (s *Service) RegisterRoutesWithPrune(ctx context.Context, service, tenantID string, routeScopes []routes.RouteScope, scopeDecls []routes.ScopeDeclaration, prune bool) error {
	if err := validateRegistration(tenantID, routeScopes, scopeDecls); err != nil {
		return err
	}
	if tenantID != "" {
		if err := s.checkTenantRegistration(ctx, routeScopes, scopeDecls); err != nil {
			return err
		}
	}

	// changed tracks whether this registration moved anything a bundle is
	// compiled from: services re-register on a timer, and recompiling every
	// tenant for a registration that changed nothing is pure load.
	incomingScopes, changed, err := s.upsertDeclaredScopes(ctx, service, scopeDecls)
	if err != nil {
		return err
	}

	if tenantID == "" {
		if prune {
			pruned, pErr := s.pruneOwnedScopes(ctx, service, incomingScopes)
			if pErr != nil {
				return pErr
			}
			changed = changed || pruned
		}
		// A registry-only tenant, or a previous recompile that did not
		// confirm success, needs a recompile this registration's own
		// vocabulary/route diff cannot see.
		stateChanged, sErr := s.globalStateChanged(ctx)
		if sErr != nil {
			return sErr
		}
		changed = changed || stateChanged
	}

	regChanged, err := s.storeRegistration(ctx, &routes.Registration{
		Service:  service,
		TenantID: tenantID,
		Routes:   markAuthenticatedOnly(tenantID, routeScopes),
		Scopes:   scopeDecls,
	})
	if err != nil {
		return err
	}
	changed = changed || regChanged

	// Nothing a bundle is compiled from has moved, so the compiled bundles
	// still match the catalog.
	if !changed {
		return nil
	}

	if tenantID == "" {
		s.recordWriteAll(ctx)
		go s.scheduleRecompileAll(context.WithoutCancel(ctx))
	} else {
		s.recordWrite(tenantID)
		s.scheduleRecompile(ctx, tenantID)
	}
	s.scheduleGatewayRecompile(ctx)

	return nil
}

// checkTenantRegistration enforces the rules for a tenant-scoped registration.
// The vocabulary is shared by every tenant's bundle, so a tenant principal may
// not write to it, and every route must name a scope that already exists.
func (s *Service) checkTenantRegistration(ctx context.Context, routeScopes []routes.RouteScope, scopeDecls []routes.ScopeDeclaration) error {
	if len(scopeDecls) > 0 {
		return ErrTenantScopeDeclaration
	}
	for _, r := range routeScopes {
		exists, err := s.vocabRepo.Exists(ctx, r.RequiredScope)
		if err != nil {
			return fmt.Errorf("vocabulary check: %w", err)
		}
		if !exists {
			return &ScopeVocabularyError{Scope: r.RequiredScope}
		}
	}
	return nil
}

// validateRegistration refuses an empty scope declaration, which would let an
// empty route scope pass the vocabulary check. A tenant route always needs a
// scope and a path prefix: only platform (global) registrations carry
// authenticated-only routes.
func validateRegistration(tenantID string, rs []routes.RouteScope, decls []routes.ScopeDeclaration) error {
	for _, d := range decls {
		if d.Scope == "" {
			return fmt.Errorf("%w: empty scope declaration", ErrInvalidRegistration)
		}
	}
	if tenantID == "" {
		return nil
	}
	for _, r := range rs {
		if r.RequiredScope == "" || r.PathPrefix == "" {
			return fmt.Errorf("%w: tenant route %s %q needs a scope and a path prefix", ErrInvalidRegistration, r.Method, r.PathPrefix)
		}
	}
	return nil
}

// markAuthenticatedOnly returns a copy of rs with every empty-scope global
// route marked AuthenticatedOnly. An empty RequiredScope is the route-table
// convention for "authenticated caller, checked in the service", and the
// marker is what the rego reads. Tenant routes are never marked.
func markAuthenticatedOnly(tenantID string, rs []routes.RouteScope) []routes.RouteScope {
	out := make([]routes.RouteScope, len(rs))
	for i, r := range rs {
		r.AuthenticatedOnly = tenantID == "" && r.RequiredScope == ""
		out[i] = r
	}
	return out
}

// upsertDeclaredScopes writes the service's declared scopes into the
// vocabulary and reports the scope strings it declared plus whether any row
// actually changed.
func (s *Service) upsertDeclaredScopes(ctx context.Context, service string, scopeDecls []routes.ScopeDeclaration) (incomingScopes []string, changed bool, err error) {
	incomingScopes = make([]string, len(scopeDecls))
	for i := range scopeDecls {
		incomingScopes[i] = scopeDecls[i].Scope
		upserted, uErr := s.vocabRepo.Upsert(ctx, &vocabulary.ScopeEntry{
			Scope:        scopeDecls[i].Scope,
			ResourceType: scopeDecls[i].ResourceType,
			PathSegments: scopeDecls[i].PathSegments,
			Action:       scopeDecls[i].Action,
			Description:  scopeDecls[i].Description,
			RegisteredBy: service,
			Requires:     scopeDecls[i].Requires,
		})
		// Skipping keeps a service that shares a scope name registering its routes.
		if errors.Is(uErr, vocabulary.ErrScopeOwnedByAnother) {
			s.logger.Warn(ctx, "scope declaration skipped: registered by another service",
				logging.Field{Key: "scope", Value: scopeDecls[i].Scope},
				logging.Field{Key: "service", Value: service},
				logging.Field{Key: "error", Value: uErr.Error()})
			continue
		}
		if uErr != nil {
			return nil, false, fmt.Errorf("upsert scope %q: %w", scopeDecls[i].Scope, uErr)
		}
		changed = changed || upserted
	}
	return incomingScopes, changed, nil
}

// pruneOwnedScopes removes the scopes this service previously registered that
// are no longer in its catalog, cascading each deletion into the grants and
// roles that referenced it, and reports whether anything was removed. A
// virtual model that was deleted is the usual reason one disappears.
func (s *Service) pruneOwnedScopes(ctx context.Context, service string, incomingScopes []string) (bool, error) {
	deleted, err := s.vocabRepo.DeleteOrphans(ctx, service, incomingScopes)
	if err != nil {
		return false, fmt.Errorf("prune orphan scopes for %q: %w", service, err)
	}
	for _, scope := range deleted {
		if pErr := s.grantRepo.PurgeScopeFromAll(ctx, scope); pErr != nil {
			s.logger.Error(ctx, "purge deleted scope from grants",
				logging.Field{Key: "scope", Value: scope},
				logging.Field{Key: "error", Value: pErr})
		}
		if pErr := s.roleRepo.PurgeScopeFromAll(ctx, scope); pErr != nil {
			s.logger.Error(ctx, "purge deleted scope from roles",
				logging.Field{Key: "scope", Value: scope},
				logging.Field{Key: "error", Value: pErr})
		}
	}
	return len(deleted) > 0, nil
}

// globalStateChanged reports whether a global registration must recompile for
// a reason upsertDeclaredScopes and pruneOwnedScopes cannot see: the known
// tenant set moved, or the previous recompileAll/gateway recompile attempt
// did not confirm success.
func (s *Service) globalStateChanged(ctx context.Context) (bool, error) {
	current, err := s.tenants.KnownTenantIDs(ctx)
	if err != nil {
		return false, fmt.Errorf("list known tenants: %w", err)
	}

	s.recompileMu.Lock()
	defer s.recompileMu.Unlock()
	tenantsChanged := !slices.Equal(s.lastKnownTenants, current)
	s.lastKnownTenants = slices.Clone(current)
	return tenantsChanged || !s.recompileAllHealthy || !s.gatewayRecompileHealthy, nil
}

// markRecompileAllHealth records whether the most recent scheduleRecompileAll
// pass compiled every known tenant without error.
func (s *Service) markRecompileAllHealth(ok bool) {
	s.recompileMu.Lock()
	s.recompileAllHealthy = ok
	s.recompileMu.Unlock()
}

// markGatewayRecompileHealth records whether the most recent
// scheduleGatewayRecompile pass compiled the gateway bundle without error.
func (s *Service) markGatewayRecompileHealth(ok bool) {
	s.recompileMu.Lock()
	s.gatewayRecompileHealthy = ok
	s.recompileMu.Unlock()
}

// recordWrite marks the current time as the last policy-affecting write for a
// tenant. Used by Stats to determine bundle staleness.
func (s *Service) recordWrite(tenantID string) {
	s.recompileMu.Lock()
	s.lastWriteAt[tenantID] = time.Now()
	s.recompileMu.Unlock()
}

// recordWriteAll marks a write for all active tenants (used after global route
// registration changes).
func (s *Service) recordWriteAll(ctx context.Context) {
	tenantIDs, err := s.tenants.KnownTenantIDs(ctx)
	if err != nil {
		return
	}
	now := time.Now()
	s.recompileMu.Lock()
	for _, tid := range tenantIDs {
		s.lastWriteAt[tid] = now
	}
	s.recompileMu.Unlock()
}

// scheduleRecompile debounces bundle recompilation for a tenant. Multiple writes
// within recompileDebounce are coalesced into a single recompilation, preventing
// goroutine explosion during bulk provisioning.
func (s *Service) scheduleRecompile(ctx context.Context, tenantID string) {
	detachedCtx := context.WithoutCancel(ctx)
	s.recompileMu.Lock()
	defer s.recompileMu.Unlock()

	if t, ok := s.recompileTimers[tenantID]; ok {
		t.Stop()
	}
	s.recompileTimers[tenantID] = time.AfterFunc(recompileDebounce, func() {
		s.recompileMu.Lock()
		delete(s.recompileTimers, tenantID)
		s.recompileMu.Unlock()

		if err := s.bundleSrv.Recompile(detachedCtx, tenantID, nil); err != nil {
			s.logger.Error(detachedCtx, "bundle recompile failed",
				logging.Field{Key: "tenant_id", Value: tenantID},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
	})
}

// scheduleGatewayRecompile debounces gateway bundle recompilation. Multiple
// policy changes within the debounce window trigger only one gateway recompile.
func (s *Service) scheduleGatewayRecompile(ctx context.Context) {
	detachedCtx := context.WithoutCancel(ctx)
	s.recompileMu.Lock()
	defer s.recompileMu.Unlock()

	if s.gatewayRecompileTimer != nil {
		s.gatewayRecompileTimer.Stop()
	}
	s.gatewayRecompileTimer = time.AfterFunc(gatewayRecompileDebounce, func() {
		s.recompileMu.Lock()
		s.gatewayRecompileTimer = nil
		s.recompileMu.Unlock()

		if err := s.bundleSrv.RecompileGateway(detachedCtx); err != nil {
			s.logger.Error(detachedCtx, "gateway bundle recompile failed",
				logging.Field{Key: "error", Value: err.Error()},
			)
			s.markGatewayRecompileHealth(false)
			return
		}
		s.markGatewayRecompileHealth(true)
	})
}

// scheduleRecompileAll recompiles all tenant bundles after a global route change.
// Must be called in a goroutine — it blocks until all tenants are recompiled.
//
// The tenant set is the bundle server's union of the registry, tenants with
// grants and tenants with routes. Listing only tenants with grants misses a
// tenant whose principals hold roles alone: its bundle keeps whatever
// vocabulary existed when it was first compiled, which on a fresh install is
// none, and every role in it resolves to zero scopes until a restart.
// Tenants with a cached bundle join the set. A tenant that lost its last grant
// leaves the known set, and its cached bundle must still drop the grant.
func (s *Service) scheduleRecompileAll(ctx context.Context) {
	known, err := s.tenants.KnownTenantIDs(ctx)
	if err != nil {
		s.logger.Error(ctx, "recompile all: failed to list tenants",
			logging.Field{Key: "error", Value: err.Error()},
		)
		s.markRecompileAllHealth(false)
		return
	}
	tenantIDs := slices.Compact(slices.Sorted(slices.Values(append(known, s.bundleSrv.Compiler().CachedTenantIDs()...))))
	vocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		s.logger.Error(ctx, "recompile all: failed to list vocabulary",
			logging.Field{Key: "error", Value: err.Error()},
		)
		s.markRecompileAllHealth(false)
		return
	}
	ok := true
	for _, tenantID := range tenantIDs {
		if err := s.bundleSrv.Recompile(ctx, tenantID, vocab); err != nil {
			ok = false
			s.logger.Error(ctx, "recompile all: bundle recompile failed",
				logging.Field{Key: "tenant_id", Value: tenantID},
				logging.Field{Key: "error", Value: err.Error()},
			)
		}
	}
	s.markRecompileAllHealth(ok)
}

// storeRegistration upserts a registration and reports whether it changed the
// routes or scopes. A change reloads the route store for this pod's immediate recompile.
func (s *Service) storeRegistration(ctx context.Context, reg *routes.Registration) (bool, error) {
	changed, err := s.routeRepo.Upsert(ctx, reg)
	if err != nil {
		return false, fmt.Errorf("store route registration: %w", err)
	}
	if changed {
		if err := s.refreshRoutes(ctx); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// refreshRoutes loads the route registration table into the route store.
func (s *Service) refreshRoutes(ctx context.Context) error {
	s.routesMu.Lock()
	defer s.routesMu.Unlock()
	regs, err := s.routeRepo.List(ctx)
	if err != nil {
		return fmt.Errorf("load route registrations: %w", err)
	}
	s.routeStore.Replace(regs)
	return nil
}

// Rebuild deletes stale route registrations and rebuilds every tenant bundle and
// the gateway bundle from Postgres. Every pod runs it to serve writes another pod took.
func (s *Service) Rebuild(ctx context.Context) {
	if _, err := s.routeRepo.DeleteStale(ctx, routeRegistrationTTL); err != nil {
		s.logger.Error(ctx, "rebuild: delete stale route registrations failed",
			logging.Field{Key: "error", Value: err.Error()})
	}
	if err := s.refreshRoutes(ctx); err != nil {
		s.logger.Error(ctx, "rebuild: load route registrations failed",
			logging.Field{Key: "error", Value: err.Error()})
		s.markRecompileAllHealth(false)
		s.markGatewayRecompileHealth(false)
		return
	}
	s.scheduleRecompileAll(ctx)
	if err := s.bundleSrv.RecompileGateway(ctx); err != nil {
		s.logger.Error(ctx, "rebuild: gateway bundle recompile failed",
			logging.Field{Key: "error", Value: err.Error()})
		s.markGatewayRecompileHealth(false)
		return
	}
	s.markGatewayRecompileHealth(true)
}

// RunRebuild calls Rebuild every interval until ctx ends. Blocks.
func (s *Service) RunRebuild(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.Rebuild(ctx)
		}
	}
}
