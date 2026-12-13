package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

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

// TestCompile_FixedEntryTime covers D3. Every tar entry of a tenant and a
// gateway bundle carries the Unix epoch, so two pods compiling apart serve the same bytes.
func TestCompile_FixedEntryTime(t *testing.T) {
	gs := []*grants.Grant{{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeHuman, PrincipalID: "u1", Scopes: []string{"thing:read"}}}
	vocab := []*vocabulary.ScopeEntry{{Scope: "thing:read", ResourceType: "thing", Action: "read"}}
	c := newReplicaCompiler(nil)
	tenant, err := c.Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := c.CompileGateway([]string{"t1"}, map[string][]*grants.Grant{"t1": gs}, nil, vocab, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	for name, cb := range map[string]*CachedBundle{"tenant": tenant, "gateway": gateway} {
		gz, err := gzip.NewReader(bytes.NewReader(cb.Data))
		if err != nil {
			t.Fatal(err)
		}
		tr := tar.NewReader(gz)
		entries := 0
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			entries++
			if !hdr.ModTime.Equal(time.Unix(0, 0)) {
				t.Errorf("%s bundle entry %s ModTime = %v, want the Unix epoch", name, hdr.Name, hdr.ModTime)
			}
		}
		if entries == 0 {
			t.Errorf("%s bundle has no entries", name)
		}
	}
}

func TestGatewayReadyRequiresPublishedGlobalPolicyRoutes(t *testing.T) {
	c := newReplicaCompiler(nil)
	publish := func(want bool) {
		t.Helper()
		if _, err := c.CompileGateway(nil, nil, nil, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if got := c.GatewayReady(); got != want {
			t.Fatalf("gateway ready = %t, want %t", got, want)
		}
	}
	publish(false)
	rs := []routes.RouteScope{{PathPrefix: "/api/v1/policy/grants", Method: "GET", RequiredScope: "platform:grants:read"}}
	c.routes.Replace([]*routes.Registration{
		{Service: "other", Routes: rs},
		{Service: "policy-service", TenantID: "t1", Routes: rs},
		{Service: "policy-service"},
	})
	publish(false)
	c.routes.Replace([]*routes.Registration{{Service: "policy-service", Routes: rs}})
	if c.GatewayReady() {
		t.Fatal("unpublished routes made the previous bundle ready")
	}
	publish(true)
	c.routes.Replace(nil)
	publish(false)
}
