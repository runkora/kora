package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/principalroles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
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

func (g *sharedGrants) ListByTenant(_ context.Context, tenantID string, _, _ int) ([]*grants.Grant, int, error) {
	g.mu.Lock()
	rows := slices.Clone(g.rows[tenantID])
	g.mu.Unlock()
	if g.reads != nil && tenantID == "t1" {
		g.reads <- struct{}{}
		<-g.gate
	}
	return rows, len(rows), nil
}

// failingTenantGrants is one replica's view of the shared grants table in which
// reads of one tenant fail.
type failingTenantGrants struct {
	*sharedGrants
	tenant string
}

var errGrantRead = errors.New("grant read failed")

func (f failingTenantGrants) ListByTenant(ctx context.Context, tenantID string, limit, offset int) ([]*grants.Grant, int, error) {
	if tenantID == f.tenant {
		return nil, 0, errGrantRead
	}
	return f.sharedGrants.ListByTenant(ctx, tenantID, limit, offset)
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

type noTenantBudget struct{ tenantbudget.Repository }

func (noTenantBudget) Get(context.Context, string) (*tenantbudget.TenantBudget, error) {
	return nil, tenantbudget.ErrTenantBudgetNotFound
}

// newReplica builds one policy-service pod over the shared tables: its own
// compiler, route store, bundle cache and rebuild loop. pr may be nil.
func newReplica(t *testing.T, g grants.Repository, routeRepo *fakeRouteRepo, pr principalroles.Repository) *Service {
	t.Helper()
	registry := filepath.Join(t.TempDir(), "tenants.yaml")
	if err := os.WriteFile(registry, []byte("version: v1\ntenants:\n  - {id: t1, state: active}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logger := logging.NewLoggerWithOutput(io.Discard)
	store := routes.NewStore()
	compiler := bundle.NewCompiler(bundle.Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, store)
	srv := bundle.NewServer(compiler, g, emptyVocab{}, storedRoles{}, noTenantBudget{}, pr, routeRepo, declarative.NewRegistry(registry), logger)
	return NewService(g, emptyVocab{}, storedRoles{}, noTenantBudget{}, srv, store, routeRepo, logger)
}

func rebuild(t *testing.T, s *Service) {
	t.Helper()
	if err := s.bundleSrv.Rebuild(context.Background()); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
}

func revision(s *Service, tenantID string) string {
	return s.bundleSrv.Compiler().Get(tenantID).Revision
}

// sameBundles reports whether both replicas serve the same tenant and gateway bundles.
func sameBundles(a, b *Service) bool {
	ta, tb := a.bundleSrv.Compiler().Get("t1"), b.bundleSrv.Compiler().Get("t1")
	ga, gb := a.bundleSrv.Compiler().GetGateway(), b.bundleSrv.Compiler().GetGateway()
	return ta.Revision == tb.Revision && bytes.Equal(ta.Data, tb.Data) &&
		ga.Revision == gb.Revision && bytes.Equal(ga.Data, gb.Data)
}

// TestRebuild_ServesAnotherReplicasWrite covers two replicas behind one
// Service. A grant and a route written through one pod reach the other pod's
// bundles on its next rebuild, and both pods then serve the same bytes.
func TestRebuild_ServesAnotherReplicasWrite(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, g, routeRepo, nil), newReplica(t, g, routeRepo, nil)
	rebuild(t, a)
	rebuild(t, b)
	if !sameBundles(a, b) {
		t.Fatal("replicas built different bundles from the same tables")
	}
	before := revision(b, "t1")

	// Pod a takes the writes. Pod b learns of them only from the tables.
	g.set("t1", &grants.Grant{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}})
	routeScopes := []routes.RouteScope{{PathPrefix: "/v1/thing", Method: "GET", RequiredScope: "thing:read"}}
	if err := a.RegisterRoutesWithPrune(context.Background(), "thing-service", "", routeScopes, nil, false); err != nil {
		t.Fatalf("register: %v", err)
	}
	rebuild(t, a)
	rebuild(t, b)

	if !sameBundles(a, b) {
		t.Error("replicas serve different bundles after both rebuilt")
	}
	if got := revision(b, "t1"); got == before {
		t.Errorf("revision did not change after the write: %s", got)
	}
	if global, _ := b.routeStore.RoutesForTenant("t1"); len(global) != 1 || global[0].PathPrefix != "/v1/thing" {
		t.Errorf("pod b routes = %+v, want the route registered through pod a", global)
	}
}

// TestRun_StaleReadNeverOverwritesNewerBundle covers a rebuild that reads the
// grants before a revocation and finishes after it. The revocation's kick
// queues a second rebuild, and the loop serves the revoked bundle last.
func TestRun_StaleReadNeverOverwritesNewerBundle(t *testing.T) {
	granted := &grants.Grant{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}}
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil)
	rebuild(t, s)
	revokedRev := revision(s, "t1")
	g.set("t1", granted)
	rebuild(t, s)
	grantedRev := revision(s, "t1")

	g.reads, g.gate = make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.bundleSrv.Run(ctx, time.Hour)

	s.bundleSrv.Kick()
	<-g.reads // The first rebuild has read the grant and waits.
	g.set("t1")
	s.recordWrite("t1")
	close(g.gate)
	<-g.reads // The kicked rebuild reads the revocation.
	s.bundleSrv.Kick()
	<-g.reads // A third rebuild has started, so the second one stored its bundles.

	if got := revision(s, "t1"); got != revokedRev {
		t.Errorf("revision = %s, want the revoked %s (granted %s)", got, revokedRev, grantedRev)
	}
}

// TestRecordWrite_KicksTheRebuild covers the writing pod. A write kicks the
// loop, so the pod serves the change without waiting for the timer.
func TestRecordWrite_KicksTheRebuild(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil)
	rebuild(t, s)
	g.reads, g.gate = make(chan struct{}), make(chan struct{})
	close(g.gate)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.bundleSrv.Run(ctx, time.Hour)

	s.recordWrite("t1")

	<-g.reads
}

// TestRebuild_PrunesStaleRegistrations covers the TTL. The rebuild deletes the
// stale rows before it loads the route table.
func TestRebuild_PrunesStaleRegistrations(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	routeRepo := newFakeRouteRepo(
		&routes.Registration{Service: "gone", Routes: []routes.RouteScope{{PathPrefix: "/gone", Method: "GET", RequiredScope: "gone:read"}}},
		&routes.Registration{Service: "live", Routes: []routes.RouteScope{{PathPrefix: "/live", Method: "GET", RequiredScope: "live:read"}}},
	)
	routeRepo.markStale("gone", "")
	s := newReplica(t, g, routeRepo, nil)

	rebuild(t, s)

	if routeRepo.lastTTL != bundle.RouteRegistrationTTL {
		t.Errorf("DeleteStale ttl = %v, want %v", routeRepo.lastTTL, bundle.RouteRegistrationTTL)
	}
	global, _ := s.routeStore.RoutesForTenant("t1")
	if len(global) != 1 || global[0].PathPrefix != "/live" {
		t.Errorf("routes after prune = %+v, want only /live", global)
	}
}

// TestRebuild_RevokesLastGrantOfUnregisteredTenant covers a tenant outside the
// registry. Revoking its last grant drops it from the known tenants, and the
// other pod's cached bundle must still lose the grant.
func TestRebuild_RevokesLastGrantOfUnregisteredTenant(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("t9", &grants.Grant{ID: "g9", TenantID: "t9", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u9", Scopes: []string{"thing:read"}})
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, g, routeRepo, nil), newReplica(t, g, routeRepo, nil)
	rebuild(t, a)
	rebuild(t, b)
	granted := revision(b, "t9")

	g.set("t9")
	rebuild(t, a)
	rebuild(t, b)

	got, want := b.bundleSrv.Compiler().Get("t9"), a.bundleSrv.Compiler().Get("t9")
	if got.Revision == granted || got.Revision != want.Revision || !bytes.Equal(got.Data, want.Data) {
		t.Errorf("pod b revision = %s, want %s (granted %s)", got.Revision, want.Revision, granted)
	}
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
	s := newReplica(t, g, newFakeRouteRepo(), pr)
	rebuild(t, s)
	tenant, gateway := s.bundleSrv.Compiler().Get("t1"), s.bundleSrv.Compiler().GetGateway()

	pr.failing.Store(true)
	if err := s.bundleSrv.Rebuild(context.Background()); !errors.Is(err, errMembershipRead) {
		t.Fatalf("rebuild err = %v, want the membership read error", err)
	}

	if got := s.bundleSrv.Compiler().Get("t1"); got != tenant {
		t.Errorf("tenant bundle replaced after a failed read: %s, want %s", got.Revision, tenant.Revision)
	}
	// The gateway bundle is rebuilt from the tenant's last good rows, so its content is unchanged.
	if got := s.bundleSrv.Compiler().GetGateway(); got.Revision != gateway.Revision || !bytes.Equal(got.Data, gateway.Data) {
		t.Errorf("gateway bundle changed after a failed read: %s, want %s", got.Revision, gateway.Revision)
	}
}

// TestRebuild_IsolatesATenantsFailedRead covers one tenant whose rows cannot
// be read. Another tenant's revocation still reaches its own bundle and the
// gateway bundle in the same rebuild.
func TestRebuild_IsolatesATenantsFailedRead(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	g.set("ta", &grants.Grant{ID: "ga", TenantID: "ta", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "ua", Scopes: []string{"thing:read"}})
	g.set("t1", &grants.Grant{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}})
	failing := &failingTenantGrants{sharedGrants: g}
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, failing, routeRepo, nil), newReplica(t, g, routeRepo, nil)
	rebuild(t, a)
	granted := a.bundleSrv.Compiler().Get("ta")

	failing.tenant = "ta"
	g.set("t1")
	if err := a.bundleSrv.Rebuild(context.Background()); !errors.Is(err, errGrantRead) {
		t.Fatalf("rebuild err = %v, want the grant read error", err)
	}
	rebuild(t, b)

	if got := a.bundleSrv.Compiler().Get("ta"); got != granted {
		t.Errorf("the failed tenant's bundle was replaced: %s, want %s", got.Revision, granted.Revision)
	}
	if !sameBundles(a, b) {
		t.Error("the revocation did not reach t1's bundle and the gateway bundle on the replica with the failed read")
	}
}

// TestRegisterRoutes_ChangeReachesTheRouteStore covers a registration that
// replaces a service's routes. The next rebuild loads the new routes, and a
// route the service no longer publishes leaves the store.
func TestRegisterRoutes_ChangeReachesTheRouteStore(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo(), nil)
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
