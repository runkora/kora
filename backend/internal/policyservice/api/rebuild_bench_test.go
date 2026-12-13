package api

import (
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/policyservice/bundle"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// BenchmarkRebuild measures a warm tick on one replica, including the gateway
// bundle. In-memory repositories exclude Postgres latency and row decoding.
func BenchmarkRebuild(b *testing.B) {
	for _, tenants := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("tenants=%d", tenants), func(b *testing.B) {
			g := &sharedGrants{rows: make(map[string][]*grants.Grant)}
			vocab := listVocab{}
			reg := &routes.Registration{Service: "policy-service"}
			for i := range 100 {
				resource := fmt.Sprintf("resource-%d", i)
				scope := resource + ":read"
				vocab.entries = append(vocab.entries, &vocabulary.ScopeEntry{Scope: scope, ResourceType: resource, Action: "read"})
				reg.Routes = append(reg.Routes, routes.RouteScope{PathPrefix: "/v1/" + resource, Method: "GET", RequiredScope: scope})
			}
			for i := range tenants {
				id := fmt.Sprintf("tenant-%d", i)
				for j, entry := range vocab.entries {
					grant := humanGrant(id, fmt.Sprintf("user-%d", j))
					grant.Scopes = []string{entry.Scope}
					g.rows[id] = append(g.rows[id], grant)
				}
			}
			roleRows := storedRoles{entries: []*roles.RoleEntry{{Role: "admin", Scopes: []string{vocab.entries[0].Scope}}}}
			srv := bundle.NewServer(bundle.NewCompiler(bundle.Config{}, routes.NewStore()), g, vocab, roleRows,
				noTenantBudget{}, &flakyPrincipalRoles{}, newFakeRouteRepo(reg), declarative.NewRegistry(""),
				bundle.Timing{Interval: 5 * time.Second, Timeout: 30 * time.Second, FailClosedAfter: failClosedAfter}, logging.NewLoggerWithOutput(io.Discard))
			if err := srv.Rebuild(b.Context()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := srv.Rebuild(b.Context()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
