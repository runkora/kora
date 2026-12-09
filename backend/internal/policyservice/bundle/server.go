package bundle

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/principalroles"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// validTenantID matches alphanumeric IDs with hyphens, underscores, and dots.
// Rejects path traversal or arbitrary UTF-8 to prevent DoS via compilation for
// non-existent tenants.
var validTenantID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,254}$`)

// tenantLister names the tenants that exist, whether or not they have policy
// rows yet. Err reports why it cannot be read, and Loaded whether it holds a
// good read. The operator-written tenant registry is the implementation.
type tenantLister interface {
	TenantIDs() []string
	// TenantForNamespace maps a Kubernetes namespace to the active tenant that
	// runs in it.
	TenantForNamespace(ns string) (string, bool)
	Err() error
	Loaded() bool
}

// Timing sets how often the rebuild loop runs and how long a tenant whose
// rebuild keeps failing serves its last good bundle.
type Timing struct {
	// Interval bounds how long a pod serves a bundle that misses another pod's write.
	Interval time.Duration
	// FailClosedAfter is how long a tenant may fail before its bundles deny everything.
	FailClosedAfter time.Duration
	// Now is the clock the fail-closed limit is measured on. Nil uses time.Now.
	Now func() time.Time
}

// RouteRegistrationTTL is how far a registration may fall behind the newest renewal before it is deleted.
const RouteRegistrationTTL = 5 * time.Minute

// routeTable is the route registration table every pod builds its routes documents from.
type routeTable interface {
	List(ctx context.Context) ([]*routes.Registration, error)
	DeleteStale(ctx context.Context, ttl time.Duration) error
}

// Server serves per-tenant OPA bundles at GET /v1/policy/bundles/{tenant_id}.
// Its rebuild loop is the only writer of the bundle cache. It rebuilds every
// bundle from the current DB state on a timer and when a write kicks it.
type Server struct {
	compiler           *Compiler
	grantRepo          grants.Repository
	vocabRepo          vocabulary.Repository
	roleRepo           roles.Repository
	tenantBudgetRepo   tenantbudget.Repository
	principalRolesRepo principalroles.Repository
	routeTable         routeTable
	tenants            tenantLister
	logger             logging.Logger
	timing             Timing
	// kick holds at most one pending rebuild request. Further kicks coalesce into it.
	kick chan struct{}

	// Only Rebuild touches the fields below.

	// lastInputs holds each tenant's rows from its last successful rebuild.
	lastInputs map[string]tenantInputs
	// failingSince holds when each failing tenant's current run of failures began.
	failingSince map[string]time.Time
	// closed holds the tenants serving deny-all bundles.
	closed map[string]bool
}

// NewServer creates a bundle Server wired to the provided repositories.
func NewServer(compiler *Compiler, grantRepo grants.Repository, vocabRepo vocabulary.Repository, roleRepo roles.Repository, tenantBudgetRepo tenantbudget.Repository, principalRolesRepo principalroles.Repository, routeTable routeTable, tenants tenantLister, timing Timing, logger logging.Logger) *Server {
	if timing.Now == nil {
		timing.Now = time.Now
	}
	return &Server{
		timing:             timing,
		failingSince:       map[string]time.Time{},
		closed:             map[string]bool{},
		compiler:           compiler,
		grantRepo:          grantRepo,
		vocabRepo:          vocabRepo,
		roleRepo:           roleRepo,
		tenantBudgetRepo:   tenantBudgetRepo,
		principalRolesRepo: principalRolesRepo,
		routeTable:         routeTable,
		tenants:            tenants,
		logger:             logger,
		kick:               make(chan struct{}, 1),
		lastInputs:         map[string]tenantInputs{},
	}
}

// KnownTenantIDs unions every tenant source: the registry, tenants with
// grants, and tenants with registered routes. A registered tenant with no
// rows is still a tenant; its reserved roles must reach the gateway bundle.
func (s *Server) KnownTenantIDs(ctx context.Context) ([]string, error) {
	registered := s.tenants.TenantIDs()
	// An unreadable registry with no last good contents would drop tenants that have no rows.
	if err := s.tenants.Err(); err != nil && !s.tenants.Loaded() {
		return nil, fmt.Errorf("read tenant registry: %w", err)
	}
	set := map[string]struct{}{}
	for _, tid := range registered {
		set[tid] = struct{}{}
	}
	grantTenantIDs, err := s.grantRepo.ListDistinctTenants(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tenants with grants: %w", err)
	}
	for _, tid := range grantTenantIDs {
		set[tid] = struct{}{}
	}
	for _, tid := range s.compiler.RouteTenantIDs() {
		set[tid] = struct{}{}
	}
	return slices.Sorted(maps.Keys(set)), nil
}

// Compiler returns the underlying bundle compiler. Used by the stats endpoint
// to read bundle compilation timestamps.
func (s *Server) Compiler() *Compiler { return s.compiler }

// Kick asks the rebuild loop for a rebuild without blocking. A write calls it
// so the writing pod serves the change at once.
func (s *Server) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Run rebuilds every bundle on each tick of the rebuild interval and on each
// kick, until ctx ends. Blocks. It is the only caller of Rebuild once the pod serves.
func (s *Server) Run(ctx context.Context) {
	ticker := time.NewTicker(s.timing.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.kick:
		}
		if err := s.Rebuild(ctx); err != nil {
			s.logger.Error(ctx, "bundle rebuild failed in part, the failed bundles keep their last good version",
				logging.Field{Key: "error", Value: err.Error()})
		}
	}
}

// tenantInputs are the rows one tenant's bundles are compiled from.
type tenantInputs struct {
	grants         []*grants.Grant
	roles          []*roles.RoleEntry
	budget         *tenantbudget.TenantBudget
	principalRoles map[string][]string
}

// Rebuild deletes stale route registrations, reads every tenant's rows once,
// and compiles every tenant bundle and the gateway bundle from that read.
//
// Failures are isolated per tenant. A tenant whose read or compile fails keeps
// its last good bundle, and the gateway bundle uses its last good rows. Once it
// has failed for longer than the fail-closed limit, it gets a deny-all bundle
// and no grants or roles in the gateway bundle, until a rebuild succeeds. Every
// other tenant still compiles. The gateway bundle waits until every known tenant
// has been rebuilt once or has failed closed.
//
// A failed route table, tenant list or vocabulary read compiles nothing. Two
// Rebuilds must not run at once: Run calls it, and main calls it once before Run starts.
func (s *Server) Rebuild(ctx context.Context) error {
	if err := s.routeTable.DeleteStale(ctx, RouteRegistrationTTL); err != nil {
		s.logger.Error(ctx, "bundle rebuild: delete stale route registrations failed",
			logging.Field{Key: "error", Value: err.Error()})
	}
	regs, err := s.routeTable.List(ctx)
	if err != nil {
		return fmt.Errorf("load route registrations: %w", err)
	}
	s.compiler.routes.Replace(regs)

	known, err := s.KnownTenantIDs(ctx)
	if err != nil {
		return err
	}
	vocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		return fmt.Errorf("list vocabulary: %w", err)
	}
	// A tenant that lost its last grant leaves the known set, and its cached bundle must still drop the grant.
	tenantIDs := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(known), s.compiler.CachedTenantIDs()...))))
	now := s.timing.Now()
	var errs []error
	denied := map[string]bool{}
	for _, tid := range tenantIDs {
		tenantErr := s.rebuildTenant(ctx, tid, vocab)
		if tenantErr == nil {
			s.recovered(ctx, tid)
			continue
		}
		errs = append(errs, tenantErr)
		if s.pastFailClosedLimit(ctx, tid, now) {
			denied[tid] = true
			if _, denyErr := s.compiler.CompileDenyAll(tid, vocab); denyErr != nil {
				errs = append(errs, fmt.Errorf("compile deny-all bundle for tenant %s: %w", tid, denyErr))
			}
		}
	}

	allGrants := make(map[string][]*grants.Grant, len(known))
	allRoles := make(map[string][]*roles.RoleEntry, len(known))
	allPrincipalRoles := make(map[string]map[string][]string, len(known))
	for _, tid := range known {
		if denied[tid] {
			continue
		}
		in, ok := s.lastInputs[tid]
		if !ok {
			// A gateway bundle without this tenant would deny it on this pod only. Keep the last one.
			return errors.Join(append(errs, fmt.Errorf("%w: tenant %s has no rows yet", errGatewayHeld, tid))...)
		}
		allGrants[tid], allRoles[tid], allPrincipalRoles[tid] = in.grants, in.roles, in.principalRoles
	}
	if _, err = s.compiler.CompileGateway(known, allGrants, allRoles, vocab, allPrincipalRoles, denied); err != nil {
		errs = append(errs, fmt.Errorf("compile gateway bundle: %w", err))
	}
	return errors.Join(errs...)
}

// errGatewayHeld reports a rebuild that kept the last gateway bundle.
var errGatewayHeld = errors.New("gateway bundle held")

// rebuildTenant reads a tenant's rows and compiles its bundle.
func (s *Server) rebuildTenant(ctx context.Context, tenantID string, vocab []*vocabulary.ScopeEntry) error {
	in, err := s.readTenant(ctx, tenantID)
	if err != nil {
		return err
	}
	if _, err := s.compiler.Compile(tenantID, in.grants, vocab, in.roles, in.budget, in.principalRoles); err != nil {
		return fmt.Errorf("compile bundle for tenant %s: %w", tenantID, err)
	}
	s.lastInputs[tenantID] = in
	return nil
}

// recovered ends a tenant's run of failures and logs once if it had failed closed.
func (s *Server) recovered(ctx context.Context, tenantID string) {
	delete(s.failingSince, tenantID)
	if s.closed[tenantID] {
		delete(s.closed, tenantID)
		s.logger.Info(ctx, "bundle rebuild recovered, the tenant's bundles allow its grants again",
			logging.Field{Key: "tenant_id", Value: tenantID})
	}
}

// pastFailClosedLimit records a tenant's failure and reports whether its run of
// failures has outlasted the fail-closed limit. It logs once when the tenant crosses it.
func (s *Server) pastFailClosedLimit(ctx context.Context, tenantID string, now time.Time) bool {
	since, ok := s.failingSince[tenantID]
	if !ok {
		s.failingSince[tenantID] = now
		since = now
	}
	if now.Sub(since) <= s.timing.FailClosedAfter {
		return false
	}
	if !s.closed[tenantID] {
		s.closed[tenantID] = true
		s.logger.Error(ctx, "bundle rebuild failing past the fail-closed limit, the tenant's bundles now deny everything",
			logging.Field{Key: "tenant_id", Value: tenantID},
			logging.Field{Key: "failing_since", Value: since.UTC().Format(time.RFC3339)})
	}
	return true
}

// readTenant reads the rows a tenant's bundles are compiled from.
func (s *Server) readTenant(ctx context.Context, tenantID string) (tenantInputs, error) {
	var in tenantInputs
	var err error
	if in.grants, _, err = s.grantRepo.ListByTenant(ctx, tenantID, 0, 0); err != nil {
		return in, fmt.Errorf("list grants for tenant %s: %w", tenantID, err)
	}
	if in.roles, err = s.roleRepo.ListByTenant(ctx, tenantID, nil, 0, 0); err != nil {
		return in, fmt.Errorf("list role scopes for tenant %s: %w", tenantID, err)
	}
	if in.budget, err = s.tenantBudgetRepo.Get(ctx, tenantID); err != nil && !errors.Is(err, tenantbudget.ErrTenantBudgetNotFound) {
		return in, fmt.Errorf("get tenant budget for tenant %s: %w", tenantID, err)
	}
	if s.principalRolesRepo != nil {
		if in.principalRoles, err = s.principalRolesRepo.ListByTenant(ctx, tenantID); err != nil {
			return in, fmt.Errorf("list principal roles for tenant %s: %w", tenantID, err)
		}
	}
	return in, nil
}

// ServeGatewayHTTP handles GET /v1/policy/bundles/gateway.
// Returns the compiled cross-tenant gateway bundle as
// application/vnd.openpolicyagent.bundle.
// No application-level authentication is required: the OPA gateway polls this
// endpoint from inside the mesh; STRICT mTLS and the AuthorizationPolicy gate it.
func (s *Server) ServeGatewayHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	cached := s.compiler.GetGateway()
	if cached == nil {
		api.ErrorResponse(ctx, w, s.logger, api.NotFoundError(api.ErrCodeResourceNotFound, "gateway bundle not available", nil), nil)
		return
	}

	writeBundle(w, r, cached)
}

// authorizeTenantCaller reports whether the caller may read tenantID's bundle.
//
// The caller is identified by the SPIFFE ID in the x-forwarded-client-cert
// header, which the Envoy sidecar sets from the verified peer certificate. A
// system component may read any tenant. A tenant workload may read only the
// bundle of the tenant its namespace maps to in the tenant registry, which
// also covers tenants with a custom spec.namespace. An unbound pool pod may read
// the bundle of its own namespace's tenant. A request with no header is
// allowed only from loopback (policy-service's own evaluator, which has no
// sidecar hop). Everything else, including an unloaded registry, is denied.
func (s *Server) authorizeTenantCaller(r *http.Request, tenantID string) (spiffeID string, ok bool) {
	if r.Header.Get("x-forwarded-client-cert") == "" {
		return "", isLoopback(r.RemoteAddr)
	}
	p, err := (&token.XFCCPrincipalExtractor{}).Extract(r)
	if err != nil {
		return s.authorizePoolCaller(r, tenantID)
	}
	spiffeID = p.Claims["spiffe_id"]
	switch p.Type {
	case token.PrincipalTypeSystem:
		return spiffeID, true
	case token.PrincipalTypeAgent, token.PrincipalTypeService:
		owner, found := s.tenants.TenantForNamespace(p.Namespace)
		return spiffeID, found && owner == tenantID
	default:
		return spiffeID, false
	}
}

// authorizePoolCaller lets a pool pod load its own tenant's bundle before it
// is bound to an agent (docs/adr/2026-11-22-agent-cold-tier.md).
func (s *Server) authorizePoolCaller(r *http.Request, tenantID string) (string, bool) {
	spiffeID, err := token.ParseXFCCSpiffeURI(r.Header.Get("x-forwarded-client-cert"))
	if err != nil {
		return "", false
	}
	namespace, ok := token.PoolNamespace(spiffeID)
	if !ok {
		return spiffeID, false
	}
	owner, found := s.tenants.TenantForNamespace(namespace)
	return spiffeID, found && owner == tenantID
}

// isLoopback reports whether the host of a RemoteAddr is 127.0.0.1 or ::1.
func isLoopback(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return false
	}
	return host == "127.0.0.1" || host == "::1"
}

// ServeHTTP handles GET /v1/policy/bundles/{tenant_id}.
// Returns the compiled bundle as application/vnd.openpolicyagent.bundle. A
// tenant the rebuild loop has not compiled gets 404.
// The caller must hold a mesh identity bound to the tenant (see
// authorizeTenantCaller); anything else gets 403 before any bundle is read.
// This is mounted by the policy-service cmd under the /v1/policy/ prefix.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tenantID := r.PathValue("tenant_id")
	if tenantID == "" {
		api.ErrorResponse(ctx, w, s.logger, api.BadRequestError(api.ErrCodeMissingField, "tenant_id required", nil), nil)
		return
	}
	if !validTenantID.MatchString(tenantID) {
		api.ErrorResponse(ctx, w, s.logger, api.BadRequestError(api.ErrCodeInvalidField, "invalid tenant_id format", nil), nil)
		return
	}
	if spiffeID, ok := s.authorizeTenantCaller(r, tenantID); !ok {
		s.logger.Warn(ctx, "bundle serve: caller not authorized for tenant",
			logging.Field{Key: "spiffe_id", Value: spiffeID},
			logging.Field{Key: "tenant_id", Value: tenantID},
		)
		api.ErrorResponse(ctx, w, s.logger, api.ForbiddenError(api.ErrCodeForbidden, "not authorized for this tenant's bundle", nil), nil)
		return
	}

	cached := s.compiler.Get(tenantID)
	if cached == nil {
		api.ErrorResponse(ctx, w, s.logger, api.NotFoundError(api.ErrCodeResourceNotFound, "bundle not available", nil), nil)
		return
	}

	writeBundle(w, r, cached)
}
