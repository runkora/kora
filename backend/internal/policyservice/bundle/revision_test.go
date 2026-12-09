package bundle

import (
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// newReplicaCompiler is one pod's compiler over a snapshot of the route table.
func newReplicaCompiler(regs []*routes.Registration) *Compiler {
	store := routes.NewStore()
	store.Replace(regs)
	return NewCompiler(Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, store)
}

// TestCompile_RevisionFollowsContent covers a changed input. A revoked scope
// and a removed route each give a new revision.
func TestCompile_RevisionFollowsContent(t *testing.T) {
	gs := []*grants.Grant{{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}}}
	vocab := []*vocabulary.ScopeEntry{{Scope: "thing:read", ResourceType: "thing", Action: "read"}}
	regs := []*routes.Registration{
		{Service: "a", Routes: []routes.RouteScope{{PathPrefix: "/a", Method: "GET", RequiredScope: "thing:read"}}},
		{Service: "b", Routes: []routes.RouteScope{{PathPrefix: "/b", Method: "GET", RequiredScope: "thing:read"}}},
	}
	base, err := newReplicaCompiler(regs).Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(base.Revision, "t1-") {
		t.Errorf("tenant revision = %q, want prefix t1-", base.Revision)
	}

	revoked := []*grants.Grant{{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{}}}
	afterRevoke, err := newReplicaCompiler(regs).Compile("t1", revoked, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	afterRouteRemoval, err := newReplicaCompiler(regs[1:]).Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	for name, cb := range map[string]*CachedBundle{"revoke": afterRevoke, "route removal": afterRouteRemoval} {
		if cb.Revision == base.Revision {
			t.Errorf("%s kept revision %s", name, cb.Revision)
		}
	}
}
