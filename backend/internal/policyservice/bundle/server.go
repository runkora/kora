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
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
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

// Timing sets how often the rebuild loop runs, how long one rebuild may take,
// and how long a tenant whose rebuild keeps failing serves its last good bundle.
type Timing struct {
	// Interval sets the cadence of rebuild attempts on each pod.
	Interval time.Duration
	// Timeout bounds one rebuild. A read still running at the deadline fails.
	// It must be below FailClosedAfter, so a hung read cannot hold off the limit.
	Timeout time.Duration
	// FailClosedAfter is how long a tenant may fail before its bundles deny its requests.
	FailClosedAfter time.Duration
	// Now is the clock the fail-closed limit is measured on. Nil uses time.Now.
	Now func() time.Time
}

// RouteRegistrationTTL is how far a registration may fall behind the newest renewal before it is deleted.
const RouteRegistrationTTL = 5 * time.Minute

// The reads a rebuild makes.
type (
	routeTable interface {
		List(ctx context.Context) ([]*routes.Registration, error)
		DeleteStale(ctx context.Context, ttl time.Duration) error
	}
	grantReader interface {
		ListByTenant(ctx context.Context, tenantID string, limit, offset int) ([]*grants.Grant, int, error)
		ListDistinctTenants(ctx context.Context) ([]string, error)
	}
	vocabularyReader interface {
		List(ctx context.Context, resourceType string) ([]*vocabulary.ScopeEntry, error)
	}
	roleReader interface {
		ListByTenant(ctx context.Context, tenantID string, exclude []string, limit, offset int) ([]*roles.RoleEntry, error)
	}
	tenantBudgetReader interface {
		Get(ctx context.Context, tenantID string) (*tenantbudget.TenantBudget, error)
	}
	principalRoleReader interface {
		ListByTenant(ctx context.Context, tenantID string) (map[string][]string, error)
	}
)

// The states a tenant's bundles can be in after a rebuild.
const (
	// StateCurrent is a tenant whose last rebuild compiled.
	StateCurrent = "current"
	// StateFailing is a tenant whose rebuilds fail inside the limit. It serves its last good bundle.
	StateFailing = "failing"
	// StateDenied is a tenant past the limit, or never compiled on this pod. It serves a deny-all bundle.
	StateDenied = "denied"
)

// stepSharedRead names the route table, tenant list and vocabulary read in the failure streaks.
const stepSharedRead = "shared read"

// tenantReadConcurrency bounds the tenant reads one rebuild runs at once.
// A hung read then holds one worker while the others keep reading.
const tenantReadConcurrency = 4

// TenantStatus is a tenant's bundle state after the last rebuild.
type TenantStatus struct {
	State string
	// LastCompiled is the tenant's last successful compile. It is zero for a tenant never compiled on this pod.
	LastCompiled time.Time
}

// Server serves per-tenant OPA bundles at GET /v1/policy/bundles/{tenant_id}.
// Its rebuild loop is the only writer of the bundle cache. It rebuilds every
// bundle from the current DB state on a timer and when a write kicks it.
type Server struct {
	compiler           *Compiler
	grantRepo          grantReader
	vocabRepo          vocabularyReader
	roleRepo           roleReader
	tenantBudgetRepo   tenantBudgetReader
	principalRolesRepo principalRoleReader
	routeTable         routeTable
	tenants            tenantLister
	logger             logging.Logger
	timing             Timing
	// kick holds at most one pending rebuild request. Further kicks coalesce into it.
	kick chan struct{}
	// built is set once a rebuild has read the shared tables. Until then a miss
	// answers 503, so an evaluator keeps the bundle another replica served it.
	// A 404 would make it drop that bundle, including a deny-all one.
	built atomic.Bool
	// statuses is each tenant's state after the last rebuild. Stats reads it without waiting on a running rebuild.
	statuses atomic.Pointer[map[string]TenantStatus]

	// rebuildMu holds one Rebuild at a time and guards every field below.
	rebuildMu sync.Mutex
	// lastInputs holds each tenant's rows from its last successful read. The gateway bundle is built from them.
	lastInputs map[string]tenantInputs
	// lastCompiled holds when each tenant's bundle last compiled. Only a successful compile sets it.
	lastCompiled map[string]time.Time
	// closed holds the tenants serving deny-all bundles.
	closed map[string]bool
	// streaks holds the rebuild steps and tenants whose last run failed, to log each failure streak once.
	streaks map[string]bool
	// lastKnown and lastVocab are the last successful shared read. A tick whose
	// shared read fails still fails tenants closed from them.
	lastKnown []string
	lastVocab []*vocabulary.ScopeEntry
	// readStart is the index in the sorted tenant list where the next rebuild starts reading.
	readStart int
	// After a global outage, give publishers two turns to renew before the
	// first renewal moves the expiry cutoff past other services.
	pruneAfter time.Time
}

// NewServer creates a bundle Server wired to the provided repositories.
// principalRolesRepo may be nil. timing.Timeout must be positive: a zero
// timeout would expire every rebuild at once and fail every tenant closed.
func NewServer(compiler *Compiler, grantRepo grantReader, vocabRepo vocabularyReader, roleRepo roleReader, tenantBudgetRepo tenantBudgetReader, principalRolesRepo principalRoleReader, routeTable routeTable, tenants tenantLister, timing Timing, logger logging.Logger) *Server {
	if timing.Timeout <= 0 {
		panic("bundle.NewServer: Timing.Timeout must be positive")
	}
	if timing.Now == nil {
		timing.Now = time.Now
	}
	return &Server{
		compiler:           compiler,
		grantRepo:          grantRepo,
		vocabRepo:          vocabRepo,
		roleRepo:           roleRepo,
		tenantBudgetRepo:   tenantBudgetRepo,
		principalRolesRepo: principalRolesRepo,
		routeTable:         routeTable,
		tenants:            tenants,
		logger:             logger,
		timing:             timing,
		kick:               make(chan struct{}, 1),
		lastInputs:         map[string]tenantInputs{},
		lastCompiled:       map[string]time.Time{},
		closed:             map[string]bool{},
		streaks:            map[string]bool{},
	}
}

// knownTenantIDs unions every tenant source: the registry, tenants with
// grants, and tenants with registered routes. A registered tenant with no
// rows is still a tenant; its reserved roles must reach the gateway bundle.
func (s *Server) knownTenantIDs(ctx context.Context, regs []*routes.Registration) ([]string, error) {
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
	for _, reg := range regs {
		if reg.TenantID != "" {
			set[reg.TenantID] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(set)), nil
}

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
		// Rebuild logs each failure streak when it starts and ends. The detail of every tick is debug.
		if err := s.Rebuild(ctx); err != nil {
			s.logger.Debug(ctx, "bundle rebuild failed in part",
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
// and compiles every tenant bundle and the gateway bundle from that read. It
// stops reading at the rebuild timeout, and a read cut off there fails.
//
// A tenant whose read or compile fails keeps its last compiled bundle, and the
// gateway bundle uses its last successfully read rows. Once its last successful
// compile is older than the fail-closed limit, it gets a deny-all bundle and no
// grants or roles in the gateway bundle, until a compile succeeds. A tenant with
// no successful compile on this pod gets the same at once. Up to
// tenantReadConcurrency tenants are read at once under the rebuild's deadline.
// A hung read holds one worker and fails its own tenant. A tenant whose read
// has not started by the deadline fails too. The next rebuild rotates the order.
//
// A failed route table, tenant list or vocabulary read compiles no tenant
// bundle. The limit is still checked on that tick, from the last good tenant
// list, vocabulary and routes.
func (s *Server) Rebuild(ctx context.Context) error {
	s.rebuildMu.Lock()
	defer s.rebuildMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, s.timing.Timeout)
	defer cancel()
	known, vocab, err := s.readShared(ctx)
	s.logStreak(ctx, stepSubject(stepSharedRead), err)
	if err != nil && !s.built.Load() {
		return err
	}
	var errs []error
	if err != nil {
		errs = append(errs, err)
		known, vocab = s.lastKnown, s.lastVocab
	} else {
		s.lastKnown, s.lastVocab = known, vocab
		defer s.built.Store(true)
	}
	// Read cached tenants once more after they leave the known set. On
	// failure they still need the usual fail-closed checks until recovery.
	tenantIDs := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(known), s.compiler.CachedTenantIDs()...))))
	if err == nil {
		reads := s.readTenants(ctx, tenantIDs)
		keep := tenantIDs[:0]
		for i, tid := range tenantIDs {
			if _, active := slices.BinarySearch(known, tid); !active && reads[i].err == nil && len(reads[i].in.grants) == 0 {
				s.retireTenant(tid)
				continue
			}
			keep = append(keep, tid)
			tenantErr := s.compileTenant(tid, reads[i], vocab)
			now := s.timing.Now()
			s.logStreak(ctx, tenantSubject(tid), tenantErr, s.servingOnFailure(tid, now))
			if tenantErr != nil {
				errs = append(errs, tenantErr)
				continue
			}
			s.lastCompiled[tid] = now
		}
		tenantIDs = keep
	}
	compileErr := errors.Join(s.failClosedAndBuildGateway(ctx, s.timing.Now(), tenantIDs, known, vocab)...)
	s.logStreak(ctx, stepSubject("deny-all and gateway compile"), compileErr)
	s.publishStatuses(tenantIDs)
	return errors.Join(append(errs, compileErr)...)
}

// retireTenant removes a tenant from future rebuilds. Evaluators discard
// their copy on the next poll when the bundle endpoint returns 404.
func (s *Server) retireTenant(tid string) {
	s.compiler.evict(tid)
	delete(s.lastInputs, tid)
	delete(s.lastCompiled, tid)
	delete(s.closed, tid)
	delete(s.streaks, streakKey(tenantSubject(tid)))
}

// tenantRead is one tenant's rows, or why they could not be read.
type tenantRead struct {
	in  tenantInputs
	err error
	// cutOff marks a read interrupted or prevented by the rebuild deadline.
	cutOff bool
}

// readTenants reads every tenant's rows with a bounded number of reads at once.
// The result is in the order of tenantIDs. The reads start at readStart and wrap.
func (s *Server) readTenants(ctx context.Context, tenantIDs []string) []tenantRead {
	n := len(tenantIDs)
	reads := make([]tenantRead, n)
	if n == 0 {
		return reads
	}
	start := s.readStart % n
	var g errgroup.Group
	g.SetLimit(tenantReadConcurrency)
	for j := range n {
		i := (start + j) % n
		g.Go(func() error {
			// A read that starts after the deadline fails, whatever the repositories do with a done context.
			if err := ctx.Err(); err != nil {
				reads[i] = tenantRead{err: fmt.Errorf("read tenant %s: %w", tenantIDs[i], err), cutOff: true}
				return nil
			}
			reads[i].in, reads[i].err = s.readTenant(ctx, tenantIDs[i])
			reads[i].cutOff = reads[i].err != nil && ctx.Err() != nil
			return nil
		})
	}
	_ = g.Wait() // Each read's error is in its result.
	// Give the first interrupted or unstarted queued read a full turn next
	// time. The first workers already had the full timeout, so a hung read
	// among them must not keep the queue in the same order.
	for j := tenantReadConcurrency; j < n; j++ {
		if i := (start + j) % n; reads[i].cutOff {
			s.readStart = i
			break
		}
	}
	return reads
}

// publishStatuses records each tenant's state for Stats. A tenant is failing
// when its own rebuild failed or the shared read failed this tick.
func (s *Server) publishStatuses(tenantIDs []string) {
	statuses := make(map[string]TenantStatus, len(tenantIDs))
	for _, tid := range tenantIDs {
		st := TenantStatus{State: StateCurrent, LastCompiled: s.lastCompiled[tid]}
		switch {
		case s.closed[tid]:
			st.State = StateDenied
		case s.failingNow(tenantSubject(tid)) || s.failingNow(stepSubject(stepSharedRead)):
			st.State = StateFailing
		}
		statuses[tid] = st
	}
	s.statuses.Store(&statuses)
}

// TenantStatus returns a tenant's bundle state after the last rebuild, and
// false for a tenant the rebuild loop has not seen.
func (s *Server) TenantStatus(tenantID string) (TenantStatus, bool) {
	statuses := s.statuses.Load()
	if statuses == nil {
		return TenantStatus{}, false
	}
	st, ok := (*statuses)[tenantID]
	return st, ok
}

// The subjects of a failure streak: one rebuild step, or one tenant's rebuild.
func stepSubject(step string) logging.Field { return logging.Field{Key: "step", Value: step} }
func tenantSubject(tenantID string) logging.Field {
	return logging.Field{Key: "tenant_id", Value: tenantID}
}

// servingOnFailure names what a tenant whose rebuild just failed serves: its
// last good bundle inside the limit, deny-all past it or with no good compile.
func (s *Server) servingOnFailure(tenantID string, now time.Time) logging.Field {
	serving := "deny-all"
	if s.withinLimit(tenantID, now) {
		serving = "last good bundle"
	}
	return logging.Field{Key: "serving", Value: serving}
}

// withinLimit reports whether a tenant's last successful compile on this pod
// is recent enough for it to keep serving that bundle. A tenant with none is not.
func (s *Server) withinLimit(tenantID string, now time.Time) bool {
	last, ok := s.lastCompiled[tenantID]
	return ok && now.Sub(last) <= s.timing.FailClosedAfter
}

// streakKey is a subject's key in streaks.
func streakKey(subject logging.Field) string {
	return fmt.Sprint(subject.Key, "=", subject.Value)
}

// failingNow reports whether the subject's last run failed.
func (s *Server) failingNow(subject logging.Field) bool {
	return s.streaks[streakKey(subject)]
}

// logStreak logs the start and the end of a run of failures of one subject.
// detail adds fields to the start of a streak, such as what a tenant serves meanwhile.
func (s *Server) logStreak(ctx context.Context, subject logging.Field, err error, detail ...logging.Field) {
	key := streakKey(subject)
	switch {
	case err != nil && !s.streaks[key]:
		s.streaks[key] = true
		s.logger.Error(ctx, "bundle rebuild failing", append([]logging.Field{subject, {Key: "error", Value: err.Error()}}, detail...)...)
	case err == nil && s.streaks[key]:
		delete(s.streaks, key)
		s.logger.Info(ctx, "bundle rebuild recovered", subject)
	}
}

// failClosedAndBuildGateway gives a deny-all bundle to every tenant whose last
// successful compile on this pod is older than the limit, or that has none,
// logs each crossing once, and compiles the gateway bundle. The grace period
// protects only a bundle that was good on this pod.
func (s *Server) failClosedAndBuildGateway(ctx context.Context, now time.Time, tenantIDs, known []string, vocab []*vocabulary.ScopeEntry) []error {
	var errs []error
	denied := map[string]bool{}
	for _, tid := range tenantIDs {
		if s.withinLimit(tid, now) {
			if s.closed[tid] {
				delete(s.closed, tid)
				s.logger.Info(ctx, "bundle rebuild: the tenant's bundles allow its requests again",
					logging.Field{Key: "tenant_id", Value: tid})
			}
			continue
		}
		denied[tid] = true
		if !s.closed[tid] {
			s.closed[tid] = true
			lastCompiled := "never"
			if last, ok := s.lastCompiled[tid]; ok {
				lastCompiled = last.UTC().Format(time.RFC3339)
			}
			s.logger.Error(ctx, "bundle rebuild failing past the fail-closed limit, the tenant's bundles now deny its requests",
				logging.Field{Key: "tenant_id", Value: tid},
				logging.Field{Key: "last_compiled", Value: lastCompiled})
		}
		if _, err := s.compiler.CompileDenyAll(tid, vocab); err != nil {
			errs = append(errs, fmt.Errorf("compile deny-all bundle for tenant %s: %w", tid, err))
		}
	}

	allGrants := make(map[string][]*grants.Grant, len(known))
	allRoles := make(map[string][]*roles.RoleEntry, len(known))
	allPrincipalRoles := make(map[string]map[string][]string, len(known))
	for _, tid := range known {
		if denied[tid] {
			continue
		}
		in := s.lastInputs[tid]
		allGrants[tid], allRoles[tid], allPrincipalRoles[tid] = in.grants, in.roles, in.principalRoles
	}
	// A denied tenant outside the known set still needs a gateway entry to carry its denied flag.
	gatewayTenants := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(known), slices.Collect(maps.Keys(denied))...))))
	if _, err := s.compiler.CompileGateway(gatewayTenants, allGrants, allRoles, vocab, allPrincipalRoles, denied); err != nil {
		errs = append(errs, fmt.Errorf("compile gateway bundle: %w", err))
	}
	return errs
}

// loadRoutes prunes stale registrations after the recovery grace period
// and reads the shared route table even if pruning fails.
func (s *Server) loadRoutes(ctx context.Context) ([]*routes.Registration, error) {
	if !s.pruneAfter.IsZero() && !s.timing.Now().Before(s.pruneAfter) {
		err := s.routeTable.DeleteStale(ctx, RouteRegistrationTTL)
		s.logStreak(ctx, stepSubject("delete stale route registrations"), err)
		if err != nil {
			s.pruneAfter = time.Time{}
		}
	}
	regs, err := s.routeTable.List(ctx)
	if err != nil {
		s.pruneAfter = time.Time{}
		return nil, fmt.Errorf("load route registrations: %w", err)
	}

	// Reads can succeed throughout a read-only outage. A quiet registry
	// must not run down the grace period before writes resume.
	now := s.timing.Now()
	const grace = 2 * routescopes.RenewalInterval
	active := slices.ContainsFunc(regs, func(r *routes.Registration) bool {
		return now.Sub(r.RegisteredAt) < grace
	})
	if !active {
		s.pruneAfter = time.Time{}
	} else if s.pruneAfter.IsZero() {
		s.pruneAfter = now.Add(grace)
	}
	return regs, nil
}

// readShared loads the route table and reads the tenant list and the vocabulary
// that every tenant's bundles are compiled from.
func (s *Server) readShared(ctx context.Context) ([]string, []*vocabulary.ScopeEntry, error) {
	regs, err := s.loadRoutes(ctx)
	if err != nil {
		return nil, nil, err
	}
	known, err := s.knownTenantIDs(ctx, regs)
	if err != nil {
		return nil, nil, err
	}
	vocab, err := s.vocabRepo.List(ctx, "")
	if err != nil {
		return nil, nil, fmt.Errorf("list vocabulary: %w", err)
	}
	// Only a complete shared read may replace the snapshot used by the gateway.
	s.compiler.routes.Replace(regs)
	return known, vocab, nil
}

// compileTenant compiles a tenant's bundle from its read. A successful read
// becomes the gateway input even when the compile fails, so a revocation in
// the fresh rows reaches the gateway bundle at once.
func (s *Server) compileTenant(tenantID string, read tenantRead, vocab []*vocabulary.ScopeEntry) error {
	if read.err != nil {
		return read.err
	}
	in := read.in
	s.lastInputs[tenantID] = in
	if _, err := s.compiler.Compile(tenantID, in.grants, vocab, in.roles, in.budget, in.principalRoles); err != nil {
		return fmt.Errorf("compile bundle for tenant %s: %w", tenantID, err)
	}
	return nil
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

// ServeGatewayHTTP serves the cross-tenant bundle to the OPA gateway. Istio
// enforces the caller in its AuthorizationPolicy. In standalone mode, also
// check the peer URI that the inbound proxy sets from the verified client
// certificate. The tenant evaluator's loopback exception does not apply here.
func (s *Server) ServeGatewayHTTP(w http.ResponseWriter, r *http.Request) {
	if cfg := s.compiler.cfg; cfg.Standalone {
		const header = "X-Forwarded-Client-Cert"
		peer, err := token.ParseXFCCSpiffeURI(r.Header.Get(header))
		if len(r.Header.Values(header)) != 1 || err != nil || cfg.TrustDomain == "" || peer != "spiffe://"+cfg.TrustDomain+"/system/opa-gateway" {
			s.logger.Warn(r.Context(), "gateway bundle download denied")
			api.ErrorResponse(r.Context(), w, s.logger, api.ForbiddenError(api.ErrCodeForbidden, "not authorized for gateway bundle", nil), nil)
			return
		}
	}
	cached := s.compiler.GetGateway()
	if cached == nil {
		s.writeMiss(w, r, "gateway bundle not available")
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

// writeMiss answers a request for a bundle this pod has not compiled: 503
// before the first rebuild has read the shared tables, 404 after it.
func (s *Server) writeMiss(w http.ResponseWriter, r *http.Request, message string) {
	if !s.built.Load() {
		api.ErrorResponse(r.Context(), w, s.logger, api.ServiceUnavailableError(api.ErrCodeServiceUnavailable, "bundles not built yet", nil), nil)
		return
	}
	api.ErrorResponse(r.Context(), w, s.logger, api.NotFoundError(api.ErrCodeResourceNotFound, message, nil), nil)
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
// Returns the compiled bundle as application/vnd.openpolicyagent.bundle. A miss
// is answered by writeMiss: 503 before the first rebuild, 404 after it.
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
		s.writeMiss(w, r, "bundle not available")
		return
	}

	writeBundle(w, r, cached)
}
