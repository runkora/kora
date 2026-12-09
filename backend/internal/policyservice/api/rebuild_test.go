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
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/tenantbudget"
)

// sharedGrants is the grants table both replicas read.
type sharedGrants struct {
	grants.Repository
	mu   sync.Mutex
	rows map[string][]*grants.Grant
}

func (g *sharedGrants) set(tenantID string, rows ...*grants.Grant) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rows[tenantID] = rows
}

func (g *sharedGrants) ListByTenant(_ context.Context, tenantID string, _, _ int) ([]*grants.Grant, int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.rows[tenantID], len(g.rows[tenantID]), nil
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

type emptyRoles struct{ roles.Repository }

func (emptyRoles) ListByTenant(context.Context, string, []string, int, int) ([]*roles.RoleEntry, error) {
	return nil, nil
}

type noTenantBudget struct{ tenantbudget.Repository }

func (noTenantBudget) Get(context.Context, string) (*tenantbudget.TenantBudget, error) {
	return nil, tenantbudget.ErrTenantBudgetNotFound
}

// newReplica builds one policy-service pod over the shared tables: its own
// compiler, route store and bundle cache.
func newReplica(t *testing.T, g *sharedGrants, routeRepo routeRegistrations) *Service {
	t.Helper()
	return newReplicaWithRoles(t, g, routeRepo, nil)
}

func newReplicaWithRoles(t *testing.T, g *sharedGrants, routeRepo routeRegistrations, pr principalroles.Repository) *Service {
	t.Helper()
	registry := filepath.Join(t.TempDir(), "tenants.yaml")
	if err := os.WriteFile(registry, []byte("version: v1\ntenants:\n  - {id: t1, state: active}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	logger := logging.NewLoggerWithOutput(io.Discard)
	store := routes.NewStore()
	compiler := bundle.NewCompiler(bundle.Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, store)
	srv := bundle.NewServer(compiler, g, emptyVocab{}, emptyRoles{}, noTenantBudget{}, pr, declarative.NewRegistry(registry), logger)
	return NewService(g, emptyVocab{}, emptyRoles{}, noTenantBudget{}, srv, store, routeRepo, logger)
}

// sameBundles reports whether both replicas serve the same tenant and gateway bundles.
func sameBundles(a, b *Service) bool {
	ta, tb := a.bundleSrv.Compiler().Get("t1"), b.bundleSrv.Compiler().Get("t1")
	ga, gb := a.bundleSrv.Compiler().GetGateway(), b.bundleSrv.Compiler().GetGateway()
	if ta == nil || tb == nil || ga == nil || gb == nil {
		return false
	}
	return ta.Revision == tb.Revision && bytes.Equal(ta.Data, tb.Data) &&
		ga.Revision == gb.Revision && bytes.Equal(ga.Data, gb.Data)
}

// TestRunRebuild_ServesAnotherReplicasWrite covers two replicas behind one
// Service. A grant and a route written through one pod reach the other pod's
// bundles on its timer, and both pods then serve the same bytes.
func TestRunRebuild_ServesAnotherReplicasWrite(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	routeRepo := newFakeRouteRepo()
	a, b := newReplica(t, g, routeRepo), newReplica(t, g, routeRepo)
	ctx := context.Background()
	a.Rebuild(ctx)
	b.Rebuild(ctx)
	if !sameBundles(a, b) {
		t.Fatal("replicas built different bundles from the same tables")
	}
	before := b.bundleSrv.Compiler().Get("t1").Revision

	// Pod a takes the writes. Pod b learns of them only from the tables.
	g.set("t1", &grants.Grant{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}})
	routeScopes := []routes.RouteScope{{PathPrefix: "/v1/thing", Method: "GET", RequiredScope: "thing:read"}}
	if err := a.RegisterRoutesWithPrune(ctx, "thing-service", "", routeScopes, nil, false); err != nil {
		t.Fatalf("register: %v", err)
	}
	a.Rebuild(ctx)
	if b.bundleSrv.Compiler().Get("t1").Revision != before {
		t.Fatal("pod b changed its bundle before its rebuild ran")
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go b.RunRebuild(runCtx, 10*time.Millisecond)
	deadline := time.Now().Add(5 * time.Second)
	for !sameBundles(a, b) {
		if time.Now().After(deadline) {
			t.Fatal("pod b did not serve pod a's write within 5s")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := b.bundleSrv.Compiler().Get("t1").Revision; got == before {
		t.Errorf("revision did not change after the write: %s", got)
	}
	if global, _ := b.routeStore.RoutesForTenant("t1"); len(global) != 1 || global[0].PathPrefix != "/v1/thing" {
		t.Errorf("pod b routes = %+v, want the route registered through pod a", global)
	}
}

// TestRebuild_PrunesStaleRegistrations covers the TTL. A service that stopped
// registering loses its routes on the next rebuild after five minutes.
func TestRebuild_PrunesStaleRegistrations(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	routeRepo := newFakeRouteRepo(
		&routes.Registration{Service: "gone", Routes: []routes.RouteScope{{PathPrefix: "/gone", Method: "GET", RequiredScope: "gone:read"}}},
		&routes.Registration{Service: "live", Routes: []routes.RouteScope{{PathPrefix: "/live", Method: "GET", RequiredScope: "live:read"}}},
	)
	routeRepo.age("gone", "", routeRegistrationTTL+time.Minute)
	s := newReplica(t, g, routeRepo)

	s.Rebuild(context.Background())

	if routeRepo.lastTTL != routeRegistrationTTL {
		t.Errorf("DeleteStale ttl = %v, want %v", routeRepo.lastTTL, routeRegistrationTTL)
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
	a, b := newReplica(t, g, routeRepo), newReplica(t, g, routeRepo)
	ctx := context.Background()
	a.Rebuild(ctx)
	b.Rebuild(ctx)
	granted := b.bundleSrv.Compiler().Get("t9").Revision

	g.set("t9")
	if err := a.bundleSrv.Recompile(ctx, "t9", nil); err != nil {
		t.Fatalf("recompile: %v", err)
	}
	b.Rebuild(ctx)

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
	s := newReplicaWithRoles(t, g, newFakeRouteRepo(), pr)
	ctx := context.Background()
	s.Rebuild(ctx)
	tenant, gateway := s.bundleSrv.Compiler().Get("t1"), s.bundleSrv.Compiler().GetGateway()

	pr.failing.Store(true)
	s.Rebuild(ctx)

	if got := s.bundleSrv.Compiler().Get("t1"); got != tenant {
		t.Errorf("tenant bundle replaced after a failed read: %s, want %s", got.Revision, tenant.Revision)
	}
	if got := s.bundleSrv.Compiler().GetGateway(); got != gateway {
		t.Errorf("gateway bundle replaced after a failed read: %s, want %s", got.Revision, gateway.Revision)
	}
	if s.recompileAllHealthy || s.gatewayRecompileHealthy {
		t.Error("a failed rebuild left the recompile health flags set")
	}
}

// failingRouteList is a route table that cannot be read.
type failingRouteList struct{ *fakeRouteRepo }

func (failingRouteList) List(context.Context) ([]*routes.Registration, error) {
	return nil, errMembershipRead
}

// TestRebuild_RouteLoadFailureMarksUnhealthy covers an unreadable route table.
// The next registration then recompiles even if it changes nothing.
func TestRebuild_RouteLoadFailureMarksUnhealthy(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, failingRouteList{newFakeRouteRepo()})

	s.Rebuild(context.Background())

	if s.recompileAllHealthy || s.gatewayRecompileHealthy {
		t.Error("a failed route load left the recompile health flags set")
	}
}

// TestRegisterRoutes_ReplacesStoredRoutes keeps the replace semantics of a
// registration. A route the service no longer publishes leaves the store.
func TestRegisterRoutes_ReplacesStoredRoutes(t *testing.T) {
	g := &sharedGrants{rows: map[string][]*grants.Grant{}}
	s := newReplica(t, g, newFakeRouteRepo())
	ctx := context.Background()
	first := []routes.RouteScope{{PathPrefix: "/old", Method: "GET", RequiredScope: "x:read"}, {PathPrefix: "/kept", Method: "GET", RequiredScope: "x:read"}}
	second := []routes.RouteScope{{PathPrefix: "/kept", Method: "GET", RequiredScope: "x:read"}}

	for _, rs := range [][]routes.RouteScope{first, second} {
		if err := s.RegisterRoutesWithPrune(ctx, "svc", "", rs, nil, false); err != nil {
			t.Fatalf("register: %v", err)
		}
	}

	global, _ := s.routeStore.RoutesForTenant("t1")
	if len(global) != 1 || global[0].PathPrefix != "/kept" {
		t.Errorf("routes = %+v, want only /kept", global)
	}
}
