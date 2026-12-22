package api

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/principalroles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// sharedGrants is the grants table both replicas read. When reads is set, a
// read of t1 signals on it after copying the rows and then waits for gate.
type sharedGrants struct {
	grants.Repository
	mu    sync.Mutex
	rows  map[string][]*grants.Grant
	reads chan struct{}
	gate  chan struct{}
}

func (g *sharedGrants) set(tenantID string, rows ...*grants.Grant) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rows[tenantID] = rows
}

func (g *sharedGrants) ListByTenant(ctx context.Context, tenantID string, _, _ int) ([]*grants.Grant, int, error) {
	g.mu.Lock()
	rows := slices.Clone(g.rows[tenantID])
	g.mu.Unlock()
	if g.reads != nil && tenantID == "t1" {
		select {
		case g.reads <- struct{}{}:
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
		select {
		case <-g.gate:
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
	}
	return rows, len(rows), nil
}

func (g *sharedGrants) ListDistinctTenants(context.Context) ([]string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for tid, rows := range g.rows {
		if len(rows) > 0 {
			out = append(out, tid)
		}
	}
	slices.Sort(out)
	return out, nil
}

// failingTenantGrants is one replica's view of the shared grants table in which
// reads of one tenant fail while tenant is set.
type failingTenantGrants struct {
	*sharedGrants
	mu     sync.Mutex
	tenant string
}

var errGrantRead = errors.New("grant read failed")

func (f *failingTenantGrants) fail(tenantID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tenant = tenantID
}

func (f *failingTenantGrants) ListByTenant(ctx context.Context, tenantID string, limit, offset int) ([]*grants.Grant, int, error) {
	f.mu.Lock()
	failing := tenantID == f.tenant
	f.mu.Unlock()
	if failing {
		return nil, 0, errGrantRead
	}
	return f.sharedGrants.ListByTenant(ctx, tenantID, limit, offset)
}

type noTenantBudget struct{ tenantbudget.Repository }

func (noTenantBudget) Get(context.Context, string) (*tenantbudget.TenantBudget, error) {
	return nil, tenantbudget.ErrTenantBudgetNotFound
}

// testClock is the clock the fail-closed limit is measured on.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// failClosedAfter is the limit the test replicas use.
const failClosedAfter = 5 * time.Minute

var testVocab = listVocab{entries: []*vocabulary.ScopeEntry{{Scope: "thing:read", ResourceType: "thing", Action: "read"}}}

// replica configures one test pod. Zero values take the defaults newReplicaFrom sets.
type replica struct {
	grants         grants.Repository
	routes         *fakeRouteRepo
	principalRoles principalroles.Repository
	clock          *testClock
	vocab          *listVocab
	interval       time.Duration
	timeout        time.Duration
	logs           io.Writer
}

// newReplica builds one policy-service pod over the shared tables: its own
// compiler, route store, bundle cache and rebuild loop. pr and clock may be nil.
func newReplica(t *testing.T, g grants.Repository, routeRepo *fakeRouteRepo, pr principalroles.Repository, clock *testClock) *Service {
	t.Helper()
	return newReplicaFrom(t, replica{grants: g, routes: routeRepo, principalRoles: pr, clock: clock})
}

func newReplicaFrom(t *testing.T, r replica) *Service {
	t.Helper()
	registry := filepath.Join(t.TempDir(), "tenants.yaml")
	if err := os.WriteFile(registry, []byte("version: v1\ntenants:\n  - {id: t1, state: active}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	timing := bundle.Timing{Interval: cmp.Or(r.interval, time.Hour), Timeout: cmp.Or(r.timeout, 10*time.Second), FailClosedAfter: failClosedAfter}
	if r.clock != nil {
		timing.Now = r.clock.Now
	}
	vocab := testVocab
	if r.vocab != nil {
		vocab = *r.vocab
	}
	logs := r.logs
	if logs == nil {
		logs = io.Discard
	}
	logger := logging.NewLoggerWithOutput(logs)
	store := routes.NewStore()
	compiler := bundle.NewCompiler(bundle.Config{TrustDomain: "example.test", JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, store)
	srv := bundle.NewServer(compiler, r.grants, vocab, storedRoles{}, noTenantBudget{}, r.principalRoles, r.routes, declarative.NewRegistry(registry), timing, logger)
	return NewService(r.grants, vocab, storedRoles{}, noTenantBudget{}, srv, store, r.routes, logger)
}

func rebuild(t *testing.T, s *Service) {
	t.Helper()
	if err := s.bundleSrv.Rebuild(context.Background()); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
}

// servedBundle is a bundle as the pod serves it.
type servedBundle struct {
	Data     []byte
	Revision string
}

// served fetches a tenant's bundle from the pod's bundle endpoint over
// loopback, the way its own evaluator does. Any status but 200 fails the test.
func served(t *testing.T, s *Service, tenantID string) *servedBundle {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/bundles/"+tenantID, nil)
	req.SetPathValue("tenant_id", tenantID)
	req.RemoteAddr = "127.0.0.1:1234"
	return serve(t, s.bundleSrv.ServeHTTP, req)
}

// servedGateway fetches the pod's gateway bundle.
func servedGateway(t *testing.T, s *Service) *servedBundle {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/bundles/gateway", nil)
	req.Header.Set("X-Forwarded-Client-Cert", "URI=spiffe://example.test/system/opa-gateway")
	return serve(t, s.bundleSrv.ServeGatewayHTTP, req)
}

func serve(t *testing.T, handler http.HandlerFunc, req *http.Request) *servedBundle {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d, want 200: %s", req.URL.Path, rec.Code, rec.Body.String())
	}
	return &servedBundle{Data: rec.Body.Bytes(), Revision: strings.Trim(rec.Header().Get("ETag"), `"`)}
}

// same reports whether two served bundles carry the same revision and bytes.
func same(a, b *servedBundle) bool {
	return a.Revision == b.Revision && bytes.Equal(a.Data, b.Data)
}

func revision(t *testing.T, s *Service, tenantID string) string {
	t.Helper()
	return served(t, s, tenantID).Revision
}

// waitRead waits for the grants fake to report a read of t1.
func waitRead(t *testing.T, reads chan struct{}) {
	t.Helper()
	select {
	case <-reads:
	case <-time.After(10 * time.Second):
		t.Fatal("the rebuild loop did not read the grants")
	}
}

// bundleFile returns one file from a bundle tarball.
func bundleFile(t *testing.T, data []byte, name string) string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err != nil {
			t.Fatalf("bundle has no %s: %v", name, err)
		}
		if hdr.Name == name {
			b, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
}

// sameBundles reports whether both replicas serve the same tenant and gateway bundles.
func sameBundles(t *testing.T, a, b *Service) bool {
	t.Helper()
	return same(served(t, a, "t1"), served(t, b, "t1")) && same(servedGateway(t, a), servedGateway(t, b))
}

func humanGrant(tenantID, principalID string) *grants.Grant {
	return &grants.Grant{ID: "g-" + principalID, TenantID: tenantID, PrincipalType: grants.PrincipalTypeHuman, PrincipalID: principalID, Scopes: []string{"thing:read"}}
}

// TestRebuild_ServesAnotherReplicasWrite covers two replicas behind one
// Service. A grant and a route written through one pod reach the other pod's
// bundles on its next rebuild, and both pods then serve the same bytes.
func TestRebuild_ServesAnotherReplicasWrite(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, g, routeRepo, nil, nil), newReplica(t, g, routeRepo, nil, nil)
	rebuild(t, a)
	rebuild(t, b)
	if !sameBundles(t, a, b) {
		t.Fatal("replicas built different bundles from the same tables")
	}
	before := revision(t, b, "t1")

	// Pod a takes the writes. Pod b learns of them only from the tables.
	g.set("t1", humanGrant("t1", "u1"))
	routeScopes := []routes.RouteScope{{PathPrefix: "/v1/thing", Method: "GET", RequiredScope: "thing:read"}}
	if err := a.RegisterRoutesWithPrune(context.Background(), "thing-service", "", routeScopes, nil, false); err != nil {
		t.Fatalf("register: %v", err)
	}
	rebuild(t, a)
	rebuild(t, b)

	if !sameBundles(t, a, b) {
		t.Error("replicas serve different bundles after both rebuilt")
	}
	if got := revision(t, b, "t1"); got == before {
		t.Errorf("revision did not change after the write: %s", got)
	}
	if global, _ := b.routeStore.RoutesForTenant("t1"); len(global) != 1 || global[0].PathPrefix != "/v1/thing" {
		t.Errorf("pod b routes = %+v, want the route registered through pod a", global)
	}
}

// A write kicks only its own replica. Check what a poll on the second
// replica can see before and after a successful timer-driven rebuild.
func TestRun_RevocationOnAnotherReplica(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const interval = 5 * time.Second
		g := &sharedGrants{rows: map[string][]*grants.Grant{}}
		g.set("t1", humanGrant("t1", "u1"))
		r := replica{grants: g, routes: newFakeRouteRepo(), interval: interval}
		writer, peer := newReplicaFrom(t, r), newReplicaFrom(t, r)
		rebuild(t, writer)
		rebuild(t, peer)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go peer.bundleSrv.Run(ctx)
		synctest.Wait()
		granted, gateway := served(t, peer, "t1"), servedGateway(t, peer)
		g.set("t1")
		rebuild(t, writer)
		if same(granted, served(t, writer, "t1")) || same(gateway, servedGateway(t, writer)) {
			t.Fatal("revocation did not change both bundles on the writing replica")
		}
		if !same(granted, served(t, peer, "t1")) || !same(gateway, servedGateway(t, peer)) {
			t.Fatal("peer changed before its first tick")
		}
		time.Sleep(interval)
		synctest.Wait()
		if !sameBundles(t, writer, peer) {
			t.Fatal("peer still serves the revoked grant after its rebuild")
		}
	})
}

// TestRun_StaleReadNeverOverwritesNewerBundle covers a rebuild that reads the
// grants before a revocation and finishes after it. The revocation's kick
// queues a second rebuild, and the loop serves the revoked bundle last.
func TestRun_StaleReadNeverOverwritesNewerBundle(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil, nil)
	rebuild(t, s)
	revokedRev := revision(t, s, "t1")
	g.set("t1", humanGrant("t1", "u1"))
	rebuild(t, s)
	grantedRev := revision(t, s, "t1")

	g.reads, g.gate = make(chan struct{}), make(chan struct{})
	go s.bundleSrv.Run(t.Context())

	s.bundleSrv.Kick()
	waitRead(t, g.reads) // The first rebuild has read the grant and waits.
	g.set("t1")
	s.bundleSrv.Kick()
	close(g.gate)
	waitRead(t, g.reads) // The kicked rebuild reads the revocation.
	s.bundleSrv.Kick()
	waitRead(t, g.reads) // A third rebuild has started, so the second one stored its bundles.

	if got := revision(t, s, "t1"); got != revokedRev {
		t.Errorf("revision = %s, want the revoked %s (granted %s)", got, revokedRev, grantedRev)
	}
}

// TestWrite_KicksTheRebuild covers the writing pod. A write kicks the loop, so
// the pod serves the change without waiting for the timer.
func TestWrite_KicksTheRebuild(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil, nil)
	rebuild(t, s)
	g.reads, g.gate = make(chan struct{}), make(chan struct{})
	close(g.gate)
	go s.bundleSrv.Run(t.Context())

	routeScopes := []routes.RouteScope{{PathPrefix: "/v1/thing", Method: "GET", RequiredScope: "thing:read"}}
	if err := s.RegisterRoutesWithPrune(context.Background(), "thing-service", "", routeScopes, nil, false); err != nil {
		t.Fatalf("register: %v", err)
	}

	waitRead(t, g.reads)
}

func bundleStatus(s *Service, tenantID string) int {
	req := httptest.NewRequest(http.MethodGet, "/bundles/"+tenantID, nil)
	req.SetPathValue("tenant_id", tenantID)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	s.bundleSrv.ServeHTTP(rec, req)
	return rec.Code
}

// TestServeHTTP_MissBeforeAndAfterTheFirstRebuild covers a request for a
// tenant the loop has not compiled. Before the first rebuild it gets 503, so an
// evaluator keeps a bundle another replica served. After it, an unknown tenant
// gets 404. Neither request compiles a bundle.
func TestServeHTTP_MissBeforeAndAfterTheFirstRebuild(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil, nil)

	// A second request misses too: the first one compiled nothing.
	for range 2 {
		if got := bundleStatus(s, "t1"); got != http.StatusServiceUnavailable {
			t.Errorf("before the first rebuild: status = %d, want 503", got)
		}
	}
	rebuild(t, s)
	for range 2 {
		if got := bundleStatus(s, "t7"); got != http.StatusNotFound {
			t.Errorf("after the first rebuild: status = %d for an unknown tenant, want 404", got)
		}
	}
}

// TestRebuild_PrunesStaleRegistrations covers the TTL. The rebuild deletes the
// stale rows before it loads the route table.
func TestRebuild_PrunesStaleRegistrations(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	routeRepo := newFakeRouteRepo(
		&routes.Registration{Service: "gone", Routes: []routes.RouteScope{{PathPrefix: "/gone", Method: "GET", RequiredScope: "gone:read"}}},
		&routes.Registration{Service: "live", Routes: []routes.RouteScope{{PathPrefix: "/live", Method: "GET", RequiredScope: "live:read"}}},
		&routes.Registration{Service: "custom", TenantID: "t9", Routes: []routes.RouteScope{{PathPrefix: "/custom", Method: "GET", RequiredScope: "thing:read"}}},
	)
	clock := &testClock{now: time.Unix(1000, 0)}
	s := newReplica(t, g, routeRepo, nil, clock)
	rebuild(t, s)
	clock.advance(time.Minute)
	routeRepo.markStale("gone", "")

	rebuild(t, s)

	if routeRepo.lastTTL != bundle.RouteRegistrationTTL {
		t.Errorf("DeleteStale ttl = %v, want %v", routeRepo.lastTTL, bundle.RouteRegistrationTTL)
	}
	global, _ := s.routeStore.RoutesForTenant("t1")
	if len(global) != 1 || global[0].PathPrefix != "/live" {
		t.Errorf("routes after prune = %+v, want only /live", global)
	}
	// This registration is the only source of t9. It must reach both bundles
	// in the same rebuild that first loads it.
	for _, doc := range []string{bundleFile(t, served(t, s, "t9").Data, "routes/data.json"), bundleFile(t, servedGateway(t, s).Data, "tenants/t9/routes/data.json")} {
		if !strings.Contains(doc, "/custom") {
			t.Errorf("missing tenant route in %s", doc)
		}
	}

}

// Removing an unregistered tenant's last grant must evict it on both
// replicas. A 404 also tells evaluators to discard the old bundle.
func TestRebuild_RevokesLastGrantOfUnregisteredTenant(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	table := &failingTenantGrants{sharedGrants: g}
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, table, routeRepo, nil, nil), newReplica(t, table, routeRepo, nil, nil)
	rebuild(t, a)
	baseline := servedGateway(t, a)

	g.set("t9", humanGrant("t9", "u9"))
	for _, s := range []*Service{a, b} {
		rebuild(t, s)
		served(t, s, "t9")
	}

	g.set("t9")
	for _, s := range []*Service{a, b} {
		rebuild(t, s)
		if got := bundleStatus(s, "t9"); got != http.StatusNotFound {
			t.Errorf("retired tenant status = %d, want 404", got)
		}
		if !same(baseline, servedGateway(t, s)) {
			t.Error("gateway did not return to its pre-grant bundle")
		}
		if _, ok := s.bundleSrv.TenantStatus("t9"); ok {
			t.Error("retired tenant still has a rebuild status")
		}
	}

	// A subsequent rebuild must not even try to read the retired tenant.
	table.fail("t9")
	rebuild(t, a)
	rebuild(t, b)
}

// flakyPrincipalRoles fails its reads while failing is set.
type flakyPrincipalRoles struct{ failing atomic.Bool }

var errMembershipRead = errors.New("membership read failed")

func (f *flakyPrincipalRoles) ListByTenant(context.Context, string) (map[string][]string, error) {
	if f.failing.Load() {
		return nil, errMembershipRead
	}
	return map[string][]string{"u1": {"admin"}}, nil
}

// TestRebuild_KeepsBundlesWhenMembershipReadFails covers a transient read
// failure. The pod keeps its last bundles and never serves one without roles.
func TestRebuild_KeepsBundlesWhenMembershipReadFails(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	pr := &flakyPrincipalRoles{}
	s := newReplica(t, g, newFakeRouteRepo(), pr, nil)
	rebuild(t, s)
	tenant, gateway := served(t, s, "t1"), servedGateway(t, s)

	pr.failing.Store(true)
	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, errMembershipRead) {
		t.Fatalf("rebuild err = %v, want the membership read error", err)
	}

	if got := served(t, s, "t1"); !same(got, tenant) {
		t.Errorf("tenant bundle replaced after a failed read: %s, want %s", got.Revision, tenant.Revision)
	}
	// The gateway bundle is rebuilt from the tenant's last good rows, so its content is unchanged.
	if got := servedGateway(t, s); got.Revision != gateway.Revision || !bytes.Equal(got.Data, gateway.Data) {
		t.Errorf("gateway bundle changed after a failed read: %s, want %s", got.Revision, gateway.Revision)
	}
}

// TestRebuild_IsolatesATenantsFailedRead covers one tenant whose rows cannot
// be read. A tenant that sorts after it still gets its revocation into its own
// bundle and the gateway bundle in the same rebuild.
func TestRebuild_IsolatesATenantsFailedRead(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	g.set("t1", humanGrant("t1", "u1"))
	failing := &failingTenantGrants{sharedGrants: g}
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, failing, routeRepo, nil, nil), newReplica(t, g, routeRepo, nil, nil)
	rebuild(t, a)
	granted := served(t, a, "t0")

	failing.fail("t0")
	g.set("t1")
	if err := a.bundleSrv.Rebuild(context.Background()); !errors.Is(err, errGrantRead) {
		t.Fatalf("rebuild err = %v, want the grant read error", err)
	}
	rebuild(t, b)

	if got := served(t, a, "t0"); !same(got, granted) {
		t.Errorf("the failed tenant's bundle was replaced: %s, want %s", got.Revision, granted.Revision)
	}
	if !sameBundles(t, a, b) {
		t.Error("the revocation did not reach t1's bundle and the gateway bundle on the replica with the failed read")
	}
}

// TestRebuild_DeniesANeverReadTenantInTheGateway covers a pod that has never
// read one tenant's rows. The gateway bundle denies that tenant, and another
// tenant's revocation still reaches the gateway bundle.
func TestRebuild_DeniesANeverReadTenantInTheGateway(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	g.set("t1", humanGrant("t1", "u1"))
	failing := &failingTenantGrants{sharedGrants: g}
	failing.fail("t0")
	s := newReplica(t, failing, newFakeRouteRepo(), nil, &testClock{now: time.Unix(1000, 0)})
	_ = s.bundleSrv.Rebuild(context.Background())
	if !strings.Contains(gatewayGrants(t, s, "t1"), "u1") {
		t.Fatal("the healthy tenant's grant is missing from the gateway bundle")
	}

	g.set("t1")
	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, errGrantRead) {
		t.Fatalf("rebuild err = %v, want the grant read error", err)
	}

	if strings.Contains(gatewayGrants(t, s, "t1"), "u1") {
		t.Error("the revocation did not reach the gateway bundle")
	}
	if strings.Contains(gatewayGrants(t, s, "t0"), "u0") || gatewayRoleIndex(t, s, "t0") != "{}" {
		t.Errorf("the never-read tenant is not denied in the gateway bundle: grants %s, roles %s", gatewayGrants(t, s, "t0"), gatewayRoleIndex(t, s, "t0"))
	}
}

// TestRebuild_GatewayTakesAFreshReadWhoseCompileFails covers a tenant whose
// read succeeds with a revocation and whose bundle compile fails. The gateway
// bundle drops the revoked grant at once, and the tenant bundle stays on its
// last good version within the limit.
func TestRebuild_GatewayTakesAFreshReadWhoseCompileFails(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"), humanGrant("t0", "ux"))
	s := newReplica(t, g, newFakeRouteRepo(), nil, &testClock{now: time.Unix(1000, 0)})
	rebuild(t, s)
	lastGood := served(t, s, "t0")

	// u0 is revoked, and a budget JSON cannot encode fails the tenant bundle compile.
	unencodable := humanGrant("t0", "ux")
	unencodable.Budget = &grants.BudgetAssignment{LimitUSD: math.NaN(), ResetCadence: "monthly"}
	g.set("t0", unencodable)
	if err := s.bundleSrv.Rebuild(context.Background()); err == nil {
		t.Fatal("rebuild succeeded, want the tenant compile to fail")
	}

	if got := served(t, s, "t0"); !same(got, lastGood) {
		t.Errorf("the tenant bundle changed within the limit: %s, want %s", got.Revision, lastGood.Revision)
	}
	if gw := gatewayGrants(t, s, "t0"); strings.Contains(gw, "u0") || !strings.Contains(gw, "ux") {
		t.Errorf("gateway grants = %s, want ux and not the revoked u0", gw)
	}
}

// TestRebuild_DeniedTenantOutsideTheKnownSetIsInTheGateway covers a cached
// tenant that has left the known set and failed closed. The gateway bundle
// still carries its entry with the denied flag.
func TestRebuild_DeniedTenantOutsideTheKnownSetIsInTheGateway(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t9", humanGrant("t9", "u9"))
	failing := &failingTenantGrants{sharedGrants: g}
	clock := &testClock{now: time.Unix(1000, 0)}
	s := newReplica(t, failing, newFakeRouteRepo(), nil, clock)
	rebuild(t, s)

	g.set("t9")
	failing.fail("t9")
	clock.advance(failClosedAfter + time.Second)
	_ = s.bundleSrv.Rebuild(context.Background())

	if !strings.Contains(gatewayGrants(t, s, "t9"), `"denied":true`) {
		t.Errorf("the gateway entry for t9 = %s, want the denied flag", gatewayGrants(t, s, "t9"))
	}
}

// TestRebuild_NeverCompiledTenantIsDeniedAtOnce covers a tenant whose compile
// fails from the first tick. It serves the deny-all bundle and is denied in the
// gateway bundle with no grace period, until its first successful compile.
func TestRebuild_NeverCompiledTenantIsDeniedAtOnce(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	unencodable := humanGrant("t0", "u0")
	unencodable.Budget = &grants.BudgetAssignment{LimitUSD: math.NaN(), ResetCadence: "monthly"}
	g.set("t0", unencodable)
	var logs bytes.Buffer
	s := newReplicaFrom(t, replica{grants: g, routes: newFakeRouteRepo(), clock: &testClock{now: time.Unix(1000, 0)}, logs: &logs})

	if err := s.bundleSrv.Rebuild(context.Background()); err == nil {
		t.Fatal("rebuild succeeded, want the tenant compile to fail")
	}
	assertLogCounts(t, logs.String(), "the first failed rebuild", []logWant{
		{1, map[string]string{"message": msgFailing, "tenant_id": "t0", "serving": "deny-all"}},
	})
	denyAll := served(t, s, "t0")
	if strings.Contains(bundleFile(t, denyAll.Data, "grants/data.json"), "u0") {
		t.Fatal("the never-compiled tenant does not serve the deny-all bundle")
	}
	if strings.Contains(gatewayGrants(t, s, "t0"), "u0") || gatewayRoleIndex(t, s, "t0") != "{}" {
		t.Error("the never-compiled tenant is not denied in the gateway bundle")
	}

	g.set("t0", humanGrant("t0", "u0"))
	rebuild(t, s)
	if got := served(t, s, "t0"); got.Revision == denyAll.Revision || !strings.Contains(bundleFile(t, got.Data, "grants/data.json"), "u0") {
		t.Error("the first successful compile did not restore the real bundle")
	}
	if !strings.Contains(gatewayGrants(t, s, "t0"), "u0") {
		t.Error("the first successful compile did not restore the tenant in the gateway bundle")
	}
}

// gatewayRoleIndex returns a tenant's role index from the gateway bundle.
func gatewayRoleIndex(t *testing.T, s *Service, tenantID string) string {
	t.Helper()
	doc := bundleFile(t, servedGateway(t, s).Data, "tenants/"+tenantID+"/roles/data.json")
	var roles struct {
		Index json.RawMessage `json:"role_scope_index"`
	}
	if err := json.Unmarshal([]byte(doc), &roles); err != nil {
		t.Fatal(err)
	}
	return string(roles.Index)
}

// gatewayGrants returns a tenant's grants document from the gateway bundle.
func gatewayGrants(t *testing.T, s *Service, tenantID string) string {
	t.Helper()
	return bundleFile(t, servedGateway(t, s).Data, "tenants/"+tenantID+"/grants/data.json")
}

// TestRebuild_FailsClosedPastTheLimit covers a tenant whose rebuild keeps
// failing. Under the limit it keeps its last good bundle. Past it, its bundle
// denies everything and its gateway grants go. Recovery restores the normal
// bundle. Another tenant is unaffected throughout.
func TestRebuild_FailsClosedPastTheLimit(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	g.set("t1", humanGrant("t1", "u1"))
	failing := &failingTenantGrants{sharedGrants: g}
	clock := &testClock{now: time.Unix(1000, 0)}
	var logs bytes.Buffer
	s := newReplicaFrom(t, replica{grants: failing, routes: newFakeRouteRepo(), clock: clock, logs: &logs})
	rebuild(t, s)
	normal, other := served(t, s, "t0"), revision(t, s, "t1")

	failing.fail("t0")
	_ = s.bundleSrv.Rebuild(context.Background())
	clock.advance(failClosedAfter)
	_ = s.bundleSrv.Rebuild(context.Background())
	if got := served(t, s, "t0"); got.Revision != normal.Revision {
		t.Errorf("under the limit the bundle changed: %s, want %s", got.Revision, normal.Revision)
	}
	if !strings.Contains(gatewayGrants(t, s, "t0"), "u0") {
		t.Error("under the limit the gateway bundle lost the tenant's grants")
	}

	clock.advance(time.Second)
	_ = s.bundleSrv.Rebuild(context.Background())
	denyAll := served(t, s, "t0")
	if denyAll.Revision == normal.Revision || !strings.HasPrefix(denyAll.Revision, "t0-") {
		t.Fatalf("past the limit revision = %s, want a new t0- revision", denyAll.Revision)
	}
	if grantsDoc := bundleFile(t, denyAll.Data, "grants/data.json"); strings.Contains(grantsDoc, "u0") {
		t.Errorf("the deny-all bundle holds grants: %s", grantsDoc)
	}
	if gw := gatewayGrants(t, s, "t0"); strings.Contains(gw, "u0") || !strings.Contains(gw, `"denied":true`) || gatewayRoleIndex(t, s, "t0") != "{}" {
		t.Errorf("past the limit the gateway entry is not denied: grants %s, roles %s", gw, gatewayRoleIndex(t, s, "t0"))
	}
	if !strings.Contains(bundleFile(t, served(t, s, "t0").Data, "grants/data.json"), `"denied":true`) {
		t.Error("the deny-all tenant bundle does not carry the denied flag")
	}
	if got := revision(t, s, "t1"); got != other || !strings.Contains(gatewayGrants(t, s, "t1"), "u1") {
		t.Errorf("the other tenant changed: revision %s, want %s", got, other)
	}
	assertDenied(t, denyAll.Data, "t0", "u0")

	_ = s.bundleSrv.Rebuild(context.Background())
	failing.fail("")
	rebuild(t, s)
	rebuild(t, s)
	if got := revision(t, s, "t0"); got != normal.Revision || !strings.Contains(gatewayGrants(t, s, "t0"), "u0") {
		t.Errorf("after recovery revision = %s, want the normal %s", got, normal.Revision)
	}
	assertLogCounts(t, logs.String(), "four failed rebuilds", []logWant{
		{1, map[string]string{"message": msgFailing, "tenant_id": "t0", "serving": "last good bundle"}},
		{1, map[string]string{"message": msgCrossed, "tenant_id": "t0"}},
		{1, map[string]string{"message": msgRecovered, "tenant_id": "t0"}},
		{1, map[string]string{"message": msgReopened, "tenant_id": "t0"}},
	})
}

// The bundle server's log messages the tests count.
const (
	msgFailing   = "bundle rebuild failing"
	msgRecovered = "bundle rebuild recovered"
	msgCrossed   = "bundle rebuild failing past the fail-closed limit, the tenant's bundles now deny its requests"
	msgReopened  = "bundle rebuild: the tenant's bundles allow its requests again"
)

// logWant is how many JSON log lines carry every field in fields.
type logWant struct {
	n      int
	fields map[string]string
}

// assertLogCounts decodes each JSON log line and counts the lines whose
// fields match each want.
func assertLogCounts(t *testing.T, out, during string, want []logWant) {
	t.Helper()
	var lines []map[string]any
	for line := range strings.Lines(out) {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		lines = append(lines, fields)
	}
	for _, w := range want {
		got := 0
		for _, fields := range lines {
			matches := true
			for k, v := range w.fields {
				if s, _ := fields[k].(string); s != v {
					matches = false
				}
			}
			if matches {
				got++
			}
		}
		if got != w.n {
			t.Errorf("logged %v %d times over %s, want %d", w.fields, got, during, w.n)
		}
	}
}

// hangingGrants is a grants table whose reads block until the rebuild's
// deadline, the shape of a lock wait or an exhausted pool with no statement timeout.
type hangingGrants struct {
	*sharedGrants
	hangShared, hangT0 atomic.Bool
	onSharedTimeout    func()
}

func (h *hangingGrants) ListDistinctTenants(ctx context.Context) ([]string, error) {
	if h.hangShared.Load() {
		<-ctx.Done()
		if h.onSharedTimeout != nil {
			h.onSharedTimeout()
		}
		return nil, ctx.Err()
	}
	return h.sharedGrants.ListDistinctTenants(ctx)
}

func (h *hangingGrants) ListByTenant(ctx context.Context, tenantID string, limit, offset int) ([]*grants.Grant, int, error) {
	if h.hangT0.Load() && tenantID == "t0" {
		<-ctx.Done()
		return nil, 0, ctx.Err()
	}
	return h.sharedGrants.ListByTenant(ctx, tenantID, limit, offset)
}

// TestRebuild_HungSharedReadFailsClosedPastTheLimit covers a shared read that
// never returns. The rebuild stops at its deadline, every tenant keeps its last
// bundle within the limit, and every tenant fails closed once the limit passes.
func TestRebuild_HungSharedReadFailsClosedPastTheLimit(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	g.set("t1", humanGrant("t1", "u1"))
	table := &hangingGrants{sharedGrants: g}
	clock := &testClock{now: time.Unix(1000, 0)}
	s := newReplicaFrom(t, replica{grants: table, routes: newFakeRouteRepo(), clock: clock, timeout: 20 * time.Millisecond})
	rebuild(t, s)
	normal := map[string]string{"t0": revision(t, s, "t0"), "t1": revision(t, s, "t1")}

	table.hangShared.Store(true)
	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("rebuild err = %v, want the deadline", err)
	}
	for tid, rev := range normal {
		if got := revision(t, s, tid); got != rev {
			t.Errorf("%s failed closed within the limit: %s, want %s", tid, got, rev)
		}
	}

	// Start inside the grace period. The blocked read crosses the limit.
	clock.advance(failClosedAfter - time.Second)
	table.onSharedTimeout = func() { clock.advance(2 * time.Second) }
	if err := s.bundleSrv.Rebuild(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("rebuild err = %v, want the deadline", err)
	}
	for tid, principal := range map[string]string{"t0": "u0", "t1": "u1"} {
		if gw := gatewayGrants(t, s, tid); strings.Contains(gw, principal) || !strings.Contains(gw, `"denied":true`) {
			t.Errorf("%s is not denied in the gateway bundle past the limit: %s", tid, gw)
		}
		assertDenied(t, served(t, s, tid).Data, tid, principal)
	}
}

// TestRebuild_HungTenantReadFailsOnlyThatTenant covers one tenant read that
// never returns, on a pod's first rebuild. The tenants that sort after it
// compile and serve their real bundles in the same rebuild. The hung tenant has
// never compiled on the pod, so it is denied at once.
func TestRebuild_HungTenantReadFailsOnlyThatTenant(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	for _, tid := range []string{"t0", "t1", "t2"} {
		g.set(tid, humanGrant(tid, "u"+tid[1:]))
	}
	table := &hangingGrants{sharedGrants: g}
	table.hangT0.Store(true)
	s := newReplicaFrom(t, replica{grants: table, routes: newFakeRouteRepo(), clock: &testClock{now: time.Unix(1000, 0)}, timeout: 50 * time.Millisecond})

	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("rebuild err = %v, want the hung read's deadline", err)
	}

	for _, tid := range []string{"t1", "t2"} {
		principal := "u" + tid[1:]
		if res := checkThingRead(t, evaluator(t, served(t, s, tid).Data), humanClaims(tid, principal, "")); !res.Allow {
			t.Errorf("%s does not serve its real bundle: %s", tid, res.Reason)
		}
		if gw := gatewayGrants(t, s, tid); !strings.Contains(gw, principal) || strings.Contains(gw, `"denied":true`) {
			t.Errorf("%s gateway entry = %s, want its grant and no denied flag", tid, gw)
		}
	}
	if gw := gatewayGrants(t, s, "t0"); strings.Contains(gw, "u0") || !strings.Contains(gw, `"denied":true`) {
		t.Errorf("the hung tenant is not denied in the gateway bundle: %s", gw)
	}
	assertDenied(t, served(t, s, "t0").Data, "t0", "u0")
}

// slowGrants is a grants table whose tenant reads each take readDelay and never hang.
type slowGrants struct{ *sharedGrants }

const readDelay = 20 * time.Millisecond

func (s slowGrants) ListByTenant(ctx context.Context, tenantID string, limit, offset int) ([]*grants.Grant, int, error) {
	select {
	case <-time.After(readDelay):
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	return s.sharedGrants.ListByTenant(ctx, tenantID, limit, offset)
}

// TestRebuild_SlowReadsReachEveryTenant covers a database slow enough that one
// rebuild reads only part of the tenants before its deadline. The read order
// rotates, so every tenant is read within a few rebuilds and none fails closed.
func TestRebuild_SlowReadsReachEveryTenant(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tenants int
		timeout time.Duration
	}{
		{"unstarted reads", 40, 5 * readDelay},
		// The fifth read starts before the deadline, but has only half the time it needs.
		{"started but interrupted", 5, 3 * readDelay / 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testSlowReads(t, tc.tenants, tc.timeout) })
		})
	}
}

func testSlowReads(t *testing.T, count int, timeout time.Duration) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	tenantIDs := make([]string, count)
	for i := range tenantIDs {
		tenantIDs[i] = fmt.Sprintf("t%d", i)
		g.set(tenantIDs[i], humanGrant(tenantIDs[i], "u"+tenantIDs[i]))
	}
	clock := &testClock{now: time.Unix(1000, 0)}
	s := newReplicaFrom(t, replica{grants: slowGrants{g}, routes: newFakeRouteRepo(), clock: clock, timeout: timeout})
	denied := func() []string {
		var out []string
		for _, tid := range tenantIDs {
			if st, _ := s.bundleSrv.TenantStatus(tid); st.State == bundle.StateDenied {
				out = append(out, tid)
			}
		}
		return out
	}

	// A fresh pod denies the tenants it has not read yet, until a rebuild reaches them.
	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first rebuild err = %v, want the deadline", err)
	}
	if len(denied()) == 0 {
		t.Fatal("every read completed before the deadline, so the test does not exercise rotation")
	}
	clock.advance(30 * time.Second)
	for tick := 1; len(denied()) > 0; tick++ {
		if tick == len(tenantIDs) {
			t.Fatalf("tenants still unread after %d rebuilds: %v", tick, denied())
		}
		_ = s.bundleSrv.Rebuild(context.Background())
		clock.advance(30 * time.Second)
	}

	// Slow rebuilds for longer than the fail-closed limit.
	for range int(failClosedAfter/(30*time.Second)) + 2 {
		_ = s.bundleSrv.Rebuild(context.Background())
		if d := denied(); len(d) > 0 {
			t.Fatalf("tenants failed closed while reads were only slow: %v", d)
		}
		clock.advance(30 * time.Second)
	}
}

// TestRebuild_EmptyVocabularyKeepsTheLimit covers a shared read that once
// succeeded with no vocabulary rows. A later shared-read failure still fails a
// tenant closed past the limit. The outage and the tenant's reopening are each logged once.
func TestRebuild_EmptyVocabularyKeepsTheLimit(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	table := &failingTenantList{failingTenantGrants: &failingTenantGrants{sharedGrants: g}}
	clock := &testClock{now: time.Unix(1000, 0)}
	var logs bytes.Buffer
	s := newReplicaFrom(t, replica{grants: table, routes: newFakeRouteRepo(), clock: clock, vocab: &listVocab{}, logs: &logs})
	rebuild(t, s)

	table.failing.Store(true)
	clock.advance(failClosedAfter + time.Second)
	for range 3 {
		_ = s.bundleSrv.Rebuild(context.Background())
	}

	if gw := gatewayGrants(t, s, "t0"); strings.Contains(gw, "u0") || !strings.Contains(gw, `"denied":true`) {
		t.Errorf("the tenant is not denied past the limit: %s", gw)
	}

	table.failing.Store(false)
	rebuild(t, s)
	// t0 and the registry's t1 each cross the limit and reopen once.
	assertLogCounts(t, logs.String(), "a three-tick shared outage", []logWant{
		{1, map[string]string{"message": msgFailing, "step": "shared read"}},
		{1, map[string]string{"message": msgRecovered, "step": "shared read"}},
		{2, map[string]string{"message": msgCrossed}},
		{2, map[string]string{"message": msgReopened}},
	})
}

func (*sharedGrants) CountByTenant(context.Context, string) (int, map[grants.PrincipalType]int, error) {
	return 0, nil, nil
}

func (storedRoles) CountByTenant(context.Context, string, []string) (int, error) { return 0, nil }

func (listVocab) CountByResourceType(context.Context) (map[string]int, error) { return nil, nil }

// TestStats_ReportsEachTenantsBundleState covers the bundle status the policy
// overview shows, with the time of each tenant's last good compile.
func TestStats_ReportsEachTenantsBundleState(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	g.set("t1", humanGrant("t1", "u1"))
	failing := &failingTenantGrants{sharedGrants: g}
	start := time.Unix(1000, 0)
	clock := &testClock{now: start}
	s := newReplica(t, failing, newFakeRouteRepo(), nil, clock)
	rebuild(t, s)

	// t0's reads start failing, and t2 arrives with a grant whose compile fails.
	failing.fail("t0")
	unencodable := humanGrant("t2", "u2")
	unencodable.Budget = &grants.BudgetAssignment{LimitUSD: math.NaN(), ResetCadence: "monthly"}
	g.set("t2", unencodable)
	clock.advance(time.Minute)
	_ = s.bundleSrv.Rebuild(context.Background())
	assertStats(t, s, map[string]tenantBundleStatus{
		"t0": {Status: bundle.StateFailing, LastCompiledAt: "1970-01-01T00:16:40Z"},
		"t1": {Status: bundle.StateCurrent, LastCompiledAt: "1970-01-01T00:17:40Z"},
		"t2": {Status: bundle.StateDenied},
	})

	clock.advance(failClosedAfter)
	_ = s.bundleSrv.Rebuild(context.Background())
	assertStats(t, s, map[string]tenantBundleStatus{
		"t0": {Status: bundle.StateDenied, LastCompiledAt: "1970-01-01T00:16:40Z"},
	})
}

// TestStats_FailingDuringASharedReadFailure covers a tick whose shared read
// fails. Every tenant serves its last good bundle and reports failing, until
// the next successful rebuild.
func TestStats_FailingDuringASharedReadFailure(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	table := &failingTenantList{failingTenantGrants: &failingTenantGrants{sharedGrants: g}}
	clock := &testClock{now: time.Unix(1000, 0)}
	s := newReplica(t, table, newFakeRouteRepo(), nil, clock)
	rebuild(t, s)

	table.failing.Store(true)
	clock.advance(time.Minute)
	_ = s.bundleSrv.Rebuild(context.Background())
	assertStats(t, s, map[string]tenantBundleStatus{"t0": {Status: bundle.StateFailing, LastCompiledAt: "1970-01-01T00:16:40Z"}})

	table.failing.Store(false)
	clock.advance(time.Minute)
	rebuild(t, s)
	assertStats(t, s, map[string]tenantBundleStatus{"t0": {Status: bundle.StateCurrent, LastCompiledAt: "1970-01-01T00:18:40Z"}})
}

// assertStats checks the one bundle status Stats returns for each tenant.
func assertStats(t *testing.T, s *Service, want map[string]tenantBundleStatus) {
	t.Helper()
	for tid, w := range want {
		stats, err := s.Stats(context.Background(), tid)
		if err != nil {
			t.Fatalf("stats: %v", err)
		}
		w.TenantID = tid
		if got := stats.Bundles.Tenants; len(got) != 1 || got[0] != w {
			t.Errorf("%s bundle status = %+v, want %+v", tid, got, w)
		}
	}
}

// failingTenantList is a grants table whose tenant list cannot be read while
// failing is set, the shape of a database outage.
type failingTenantList struct {
	*failingTenantGrants
	failing atomic.Bool
}

func (f *failingTenantList) ListDistinctTenants(ctx context.Context) ([]string, error) {
	if f.failing.Load() {
		return nil, errGrantRead
	}
	return f.sharedGrants.ListDistinctTenants(ctx)
}

// A new route must not enter the gateway ahead of the other shared inputs.
func TestRebuild_SharedReadFailureKeepsPublishedRoutes(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	table := &failingTenantList{failingTenantGrants: &failingTenantGrants{sharedGrants: g}}
	s := newReplica(t, table, newFakeRouteRepo(), nil, nil)
	rebuild(t, s)
	tenant, gateway := served(t, s, "t1"), servedGateway(t, s)
	rs := []routes.RouteScope{{PathPrefix: "/things", Method: "GET", RequiredScope: "thing:read"}}
	if err := s.RegisterRoutesWithPrune(t.Context(), "things", "", rs, nil, false); err != nil {
		t.Fatal(err)
	}
	table.failing.Store(true)
	if err := s.bundleSrv.Rebuild(t.Context()); !errors.Is(err, errGrantRead) {
		t.Fatalf("rebuild err = %v, want the shared read error", err)
	}
	if !same(tenant, served(t, s, "t1")) || !same(gateway, servedGateway(t, s)) || len(s.routeStore.ListAll()) != 0 {
		t.Fatal("partial shared read published the new route")
	}
	table.failing.Store(false)
	rebuild(t, s)
	if same(tenant, served(t, s, "t1")) || same(gateway, servedGateway(t, s)) {
		t.Fatal("recovery did not publish the new route in both bundles")
	}
}

// TestRebuild_SharedReadFailuresDoNotHoldOffTheLimit covers a failing tenant
// while the shared reads fail on alternate ticks. The limit runs from the
// tenant's last successful compile, and the tenant fails closed once it passes,
// on a tick whose shared read fails as well.
func TestRebuild_SharedReadFailuresDoNotHoldOffTheLimit(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	g.set("t1", humanGrant("t1", "u1"))
	grantsTable := &failingTenantList{failingTenantGrants: &failingTenantGrants{sharedGrants: g}}
	clock := &testClock{now: time.Unix(1000, 0)}
	s := newReplica(t, grantsTable, newFakeRouteRepo(), nil, clock)
	rebuild(t, s)
	normal := revision(t, s, "t0")

	grantsTable.fail("t0")
	for tick := range 6 {
		grantsTable.failing.Store(tick%2 == 1)
		_ = s.bundleSrv.Rebuild(context.Background())
		clock.advance(time.Minute)
	}
	if got := revision(t, s, "t0"); got != normal {
		t.Fatalf("the tenant failed closed within the limit: %s, want %s", got, normal)
	}

	grantsTable.failing.Store(true)
	clock.advance(time.Second)
	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, errGrantRead) {
		t.Fatalf("rebuild err = %v, want the shared read error", err)
	}

	if got := revision(t, s, "t0"); got == normal {
		t.Error("the tenant still serves its last good bundle past the limit")
	}
	if strings.Contains(gatewayGrants(t, s, "t0"), "u0") || !strings.Contains(gatewayGrants(t, s, "t1"), "u1") {
		t.Error("the gateway bundle did not drop only the failed-closed tenant's grants")
	}
}

// evaluator serves one bundle to the evaluator the services use.
func evaluator(t *testing.T, bundleData []byte) policy.Evaluator {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bundleData) }))
	t.Cleanup(srv.Close)
	return policy.NewEvaluator(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
}

func checkThingRead(t *testing.T, eval policy.Evaluator, claims *token.PlatformClaims) policy.Result {
	t.Helper()
	res, err := eval.Check(context.Background(), policy.CheckInput{Claims: claims, ResourceType: "thing", Action: "read"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	return res
}

func humanClaims(tenantID, subject string, roles string) *token.PlatformClaims {
	c := &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: subject},
		Kora:             token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, TenantID: tenantID},
	}
	if roles != "" {
		c.Kora.Claims = map[string]string{"roles": roles}
	}
	return c
}

// assertDenied checks through the evaluator the services use that the bundle
// denies a request the tenant's grant allowed, and one from a platform admin.
func assertDenied(t *testing.T, bundleData []byte, tenantID, principalID string) {
	t.Helper()
	eval := evaluator(t, bundleData)
	if res := checkThingRead(t, eval, humanClaims(tenantID, principalID, "")); res.Allow || res.Reason != middleware.ReasonTenantDenied {
		t.Errorf("the deny-all bundle decided the grant holder allow=%v reason=%q", res.Allow, res.Reason)
	}
	if res := checkThingRead(t, eval, humanClaims(tenantID, "admin", bundle.PlatformAdminRole)); res.Allow || res.Reason != middleware.ReasonTenantDenied {
		t.Errorf("the deny-all bundle decided a platform admin allow=%v reason=%q", res.Allow, res.Reason)
	}
	if denied, err := eval.TenantDenied(context.Background(), tenantID); err != nil || !denied {
		t.Errorf("TenantDenied = %v, %v, want true", denied, err)
	}
}

// TestRebuild_NormalBundleAllowsWhatDenyAllDenies guards assertDenied: the
// tenant's normal bundle allows the same two requests.
func TestRebuild_NormalBundleAllowsWhatDenyAllDenies(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t0", humanGrant("t0", "u0"))
	s := newReplica(t, g, newFakeRouteRepo(), nil, nil)
	rebuild(t, s)
	eval := evaluator(t, served(t, s, "t0").Data)

	if res := checkThingRead(t, eval, humanClaims("t0", "u0", "")); !res.Allow {
		t.Errorf("the normal bundle denied the grant holder: %s", res.Reason)
	}
	if res := checkThingRead(t, eval, humanClaims("t0", "admin", bundle.PlatformAdminRole)); !res.Allow {
		t.Errorf("the normal bundle denied a platform admin: %s", res.Reason)
	}
}

// TestRegisterRoutes_ChangeReachesTheRouteStore covers a registration that
// replaces a service's routes. The next rebuild loads the new routes, and a
// route the service no longer publishes leaves the store.
func TestRegisterRoutes_ChangeReachesTheRouteStore(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil, nil)
	ctx := context.Background()
	first := []routes.RouteScope{{PathPrefix: "/old", Method: "GET", RequiredScope: "x:read"}, {PathPrefix: "/kept", Method: "GET", RequiredScope: "x:read"}}
	second := []routes.RouteScope{{PathPrefix: "/kept", Method: "GET", RequiredScope: "x:read"}}

	for _, rs := range [][]routes.RouteScope{first, second} {
		if err := s.RegisterRoutesWithPrune(ctx, "svc", "", rs, nil, false); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	rebuild(t, s)

	global, _ := s.routeStore.RoutesForTenant("t1")
	if len(global) != 1 || global[0].PathPrefix != "/kept" {
		t.Errorf("routes = %+v, want only /kept", global)
	}
}

func TestRebuild_AllowRenewalAfterRouteTableOutage(t *testing.T) {
	clock := &testClock{now: time.Unix(1000, 0)}
	live := &routes.Registration{Service: "live", Routes: []routes.RouteScope{{PathPrefix: "/live", Method: "GET", RequiredScope: "live:read"}}}
	table := newFakeRouteRepo(live)
	table.markStale("live", "")
	s := newReplica(t, &sharedGrants{rows: map[string][]*grants.Grant{}}, table, nil, clock)
	check := func() {
		t.Helper()
		rebuild(t, s)
		if len(s.routeStore.ListAll()) != 1 {
			t.Fatal("deleted registration before its next renewal")
		}
	}
	check()
	if _, err := table.Upsert(t.Context(), live); err != nil {
		t.Fatal(err)
	}
	clock.advance(bundle.RouteRegistrationTTL + time.Second)
	table.listErr = errGrantRead
	if err := s.bundleSrv.Rebuild(t.Context()); !errors.Is(err, errGrantRead) {
		t.Fatalf("route read failure = %v", err)
	}
	table.listErr = nil
	table.lastTTL = 0
	table.markStale("live", "")
	check()
	clock.advance(30 * time.Second)
	check()
	if _, err := table.Upsert(t.Context(), live); err != nil {
		t.Fatal(err)
	}
	clock.advance(time.Minute)
	check()
	if table.lastTTL != bundle.RouteRegistrationTTL {
		t.Fatal("pruning never resumed")
	}
}

// A read-only database can still serve the old table for longer than the TTL.
func TestRebuild_QuietRegistryWaitsForRenewals(t *testing.T) {
	clock := &testClock{now: time.Now()}
	live := &routes.Registration{Service: "live"}
	table := newFakeRouteRepo(live)
	s := newReplica(t, &sharedGrants{rows: map[string][]*grants.Grant{}}, table, nil, clock)
	rebuild(t, s)
	clock.advance(2 * bundle.RouteRegistrationTTL)
	rebuild(t, s)
	table.markStale("live", "")
	// A different publisher renews first when writes resume.
	if _, err := table.Upsert(t.Context(), &routes.Registration{Service: "first"}); err != nil {
		t.Fatal(err)
	}
	table.rows[[2]string{"first", ""}].RegisteredAt = clock.Now()
	rebuild(t, s)
	clock.advance(30 * time.Second)
	rebuild(t, s)
	if len(s.routeStore.ListAll()) != 2 {
		t.Fatal("pruned the second publisher before its next renewal")
	}
}
