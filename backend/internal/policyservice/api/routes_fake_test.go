package api

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/runkora/kora/backend/internal/policyservice/routes"
)

// countingKicker stands in for the bundle rebuild loop and counts the kicks a write sends.
type countingKicker struct{ n atomic.Int32 }

func (k *countingKicker) Kick() { k.n.Add(1) }

// kicks returns how many rebuilds the service has asked for.
func kicks(s *Service) int { return int(s.rebuild.(*countingKicker).n.Load()) }

// fakeRouteRepo is the route registration table in memory. Upsert reports a
// change as the SQL does: the routes or scopes differ from the stored row.
type fakeRouteRepo struct {
	mu      sync.Mutex
	rows    map[[2]string]*routes.Registration
	stale   map[[2]string]bool
	lastTTL time.Duration
}

func newFakeRouteRepo(regs ...*routes.Registration) *fakeRouteRepo {
	f := &fakeRouteRepo{rows: map[[2]string]*routes.Registration{}, stale: map[[2]string]bool{}}
	for _, reg := range regs {
		_, _ = f.Upsert(context.Background(), reg)
	}
	return f
}

// content is the JSON the table stores for a registration's routes and scopes.
func content(reg *routes.Registration) string {
	r, sc := reg.Routes, reg.Scopes
	if r == nil {
		r = []routes.RouteScope{}
	}
	if sc == nil {
		sc = []routes.ScopeDeclaration{}
	}
	b, _ := json.Marshal([]any{r, sc})
	return string(b)
}

func (f *fakeRouteRepo) Upsert(_ context.Context, reg *routes.Registration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := [2]string{reg.Service, reg.TenantID}
	prev, ok := f.rows[key]
	cpy := *reg
	cpy.RegisteredAt = time.Now()
	f.rows[key] = &cpy
	return !ok || content(prev) != content(&cpy), nil
}

func (f *fakeRouteRepo) List(context.Context) ([]*routes.Registration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	keys := slices.SortedFunc(maps.Keys(f.rows), func(a, b [2]string) int {
		return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(a[1], b[1]))
	})
	out := make([]*routes.Registration, 0, len(keys))
	for _, k := range keys {
		cpy := *f.rows[k]
		out = append(out, &cpy)
	}
	return out, nil
}

// DeleteStale records the TTL it was given and deletes the rows marked stale.
// The SQL rule for staleness is covered by the routes Postgres tests.
func (f *fakeRouteRepo) DeleteStale(_ context.Context, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastTTL = ttl
	for k := range f.stale {
		delete(f.rows, k)
	}
	return nil
}

// markStale makes the next DeleteStale delete the row.
func (f *fakeRouteRepo) markStale(service, tenantID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stale[[2]string{service, tenantID}] = true
}
