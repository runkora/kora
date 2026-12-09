package bundle

import (
	"bytes"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

func revisionInputs() ([]*grants.Grant, []*vocabulary.ScopeEntry, []*routes.Registration) {
	gs := []*grants.Grant{{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}}}
	vocab := []*vocabulary.ScopeEntry{{Scope: "thing:read", ResourceType: "thing", Action: "read"}}
	regs := []*routes.Registration{
		{Service: "a", Routes: []routes.RouteScope{{PathPrefix: "/a", Method: "GET", RequiredScope: "thing:read"}}},
		{Service: "b", Routes: []routes.RouteScope{{PathPrefix: "/b", Method: "GET", RequiredScope: "thing:read"}}},
		{Service: "c", TenantID: "t1", Routes: []routes.RouteScope{{PathPrefix: "/c", Method: "GET", RequiredScope: "thing:read"}}},
	}
	return gs, vocab, regs
}

// newReplicaCompiler is one pod's compiler over a snapshot of the route table.
func newReplicaCompiler(regs []*routes.Registration) *Compiler {
	store := routes.NewStore()
	store.Replace(regs)
	return NewCompiler(Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, store)
}

// TestCompile_DeterministicAcrossReplicas covers two pods compiling the same
// inputs. They serve the same bytes under the same revision, so an enforcement
// point that alternates between them does not reload.
func TestCompile_DeterministicAcrossReplicas(t *testing.T) {
	gs, vocab, regs := revisionInputs()
	a, b := newReplicaCompiler(regs), newReplicaCompiler(regs)

	ta, err := a.Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := b.Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ta.Revision != tb.Revision || !bytes.Equal(ta.Data, tb.Data) {
		t.Errorf("tenant bundles differ: %s vs %s", ta.Revision, tb.Revision)
	}
	if !strings.HasPrefix(ta.Revision, "t1-") {
		t.Errorf("tenant revision = %q, want prefix t1-", ta.Revision)
	}

	gateway := func(c *Compiler) *CachedBundle {
		cb, gErr := c.CompileGateway([]string{"t1"}, map[string][]*grants.Grant{"t1": gs}, map[string][]*roles.RoleEntry{}, vocab, nil)
		if gErr != nil {
			t.Fatal(gErr)
		}
		return cb
	}
	ga, gb := gateway(a), gateway(b)
	if ga.Revision != gb.Revision || !bytes.Equal(ga.Data, gb.Data) {
		t.Errorf("gateway bundles differ: %s vs %s", ga.Revision, gb.Revision)
	}
	if !strings.HasPrefix(ga.Revision, "gateway-") {
		t.Errorf("gateway revision = %q, want prefix gateway-", ga.Revision)
	}
}

// TestCompile_RevisionFollowsContent covers a changed input. A revoked scope
// and a removed route each give a new revision.
func TestCompile_RevisionFollowsContent(t *testing.T) {
	gs, vocab, regs := revisionInputs()
	base, err := newReplicaCompiler(regs).Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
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
