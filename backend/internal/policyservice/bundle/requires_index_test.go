package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/roles"
	"github.com/runkora/kora/backend/internal/policyservice/routes"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

// expandRequiresPerCall is the expansion before the index was shared: it
// rebuilds the covering index on every call. The tests below hold the shared
// index to its output.
func expandRequiresPerCall(scopes []string, requiresMap map[string][]string) []string {
	coveredBy := map[string][]string{}
	for _, leaf := range slices.Sorted(maps.Keys(requiresMap)) {
		for _, c := range policy.CoveringScopes(leaf) {
			coveredBy[c] = append(coveredBy[c], leaf)
		}
	}
	seen := map[string]struct{}{}
	out := []string{}
	queue := append([]string(nil), scopes...)
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
		for _, leaf := range coveredBy[s] {
			queue = append(queue, requiresMap[leaf]...)
		}
	}
	return out
}

// indexFixture is a vocabulary with connection categories requiring their
// metadata read, MCP tools requiring a category, a tool requiring a whole
// server family, and a requires cycle. Grants and roles mix leaves and families.
func indexFixture() ([]*vocabulary.ScopeEntry, []*grants.Grant, []*roles.RoleEntry) {
	var vocab []*vocabulary.ScopeEntry
	var leaves []string
	for c := range 4 {
		conn := fmt.Sprintf("conn-%d", c)
		meta := "connection:" + conn + ":metadata:read"
		vocab = append(vocab, &vocabulary.ScopeEntry{Scope: meta, ResourceType: "connection", PathSegments: []string{conn, "metadata"}, Action: "read"})
		for _, area := range []string{"contents", "issues", "pulls"} {
			for _, act := range []string{"read", "write"} {
				s := "connection:" + conn + ":" + area + ":" + act
				vocab = append(vocab, &vocabulary.ScopeEntry{Scope: s, ResourceType: "connection", PathSegments: []string{conn, area}, Action: act, Requires: []string{meta}})
				leaves = append(leaves, s)
			}
		}
	}
	for m := range 3 {
		srv := fmt.Sprintf("srv-%d", m)
		for tool := range 5 {
			s := fmt.Sprintf("mcp:%s:tool-%d:use", srv, tool)
			req := []string{fmt.Sprintf("connection:conn-%d:contents:read", tool%4)}
			if m == 2 && tool == 0 {
				req = []string{"mcp:srv-1:use"}
			}
			vocab = append(vocab, &vocabulary.ScopeEntry{Scope: s, ResourceType: "mcp", PathSegments: []string{srv, fmt.Sprintf("tool-%d", tool)}, Action: "use", Requires: req})
			leaves = append(leaves, s)
		}
	}
	vocab = append(vocab,
		&vocabulary.ScopeEntry{Scope: "loop:a:read", ResourceType: "loop", PathSegments: []string{"a"}, Action: "read", Requires: []string{"loop:b:read"}},
		&vocabulary.ScopeEntry{Scope: "loop:b:read", ResourceType: "loop", PathSegments: []string{"b"}, Action: "read", Requires: []string{"loop:a:read"}},
	)
	families := []string{"mcp:srv-0:use", "mcp:srv-2:use", "connection:conn-1:read", "connection:conn-3:write", "loop:a:read", "agents:read"}

	var gs []*grants.Grant
	for g := range 24 {
		var scopes []string
		for k := range 6 {
			scopes = append(scopes, leaves[(g*5+k*7)%len(leaves)])
		}
		scopes = append(scopes, families[g%len(families)])
		gs = append(gs, &grants.Grant{ID: fmt.Sprintf("g-%02d", g), TenantID: "t1", PrincipalType: grants.PrincipalTypeAgent, PrincipalID: fmt.Sprintf("agent-%d", g%9), Scopes: scopes})
	}
	rs := []*roles.RoleEntry{
		{ID: "r1", TenantID: "t1", Role: "reviewers", Scopes: []string{"mcp:srv-2:tool-0:use", "connection:conn-0:pulls:write"}},
		{ID: "r2", TenantID: "t1", Role: "mcp-all", Scopes: []string{"mcp:srv-0:use", "mcp:srv-1:use", "loop:b:read"}},
		{ID: "r3", TenantID: "t1", Role: UserRole, Scopes: []string{"connection:conn-2:issues:write"}},
	}
	return vocab, gs, rs
}

// TestRequiresIndex_KeepsGrantsAndRolesDocuments checks that the tenant and
// gateway bundles hold the same grants and roles bytes as the per-call
// expansion produced. They are the only documents the expansion writes.
func TestRequiresIndex_KeepsGrantsAndRolesDocuments(t *testing.T) {
	vocab, gs, rs := indexFixture()
	requiresMap := map[string][]string{}
	for _, e := range vocab {
		if len(e.Requires) > 0 {
			requiresMap[e.Scope] = e.Requires
		}
	}

	wantGrants := grantsDocument{Grants: []grantEntry{}, ByPrincipal: map[string]map[string][]int{}}
	for _, g := range gs {
		wantGrants.add(grantEntry{ID: g.ID, PrincipalType: string(g.PrincipalType), PrincipalID: g.PrincipalID, Scopes: expandRequiresPerCall(g.Scopes, requiresMap)})
	}
	merged := maps.Clone(ReservedRoles(vocab))
	for _, r := range rs {
		if !IsReservedRole(r.Role) {
			merged[r.Role] = r.Scopes
		}
	}
	for role, scopes := range merged {
		if !IsBuiltinRole(role) {
			merged[role] = expandRequiresPerCall(scopes, requiresMap)
		}
	}
	wantRoles := newRolesDocument(merged)
	wantGatewayRoles := newRolesDocument(merged)
	wantGatewayRoles.RoleScopes = nil

	c := NewCompiler(Config{JWKSURL: "http://127.0.0.1:1/jwks", Issuer: "kora", Audience: "kora-platform"}, routes.NewStore())
	tenant, err := c.Compile("t1", gs, vocab, rs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	gateway, err := c.CompileGateway([]string{"t1"}, map[string][]*grants.Grant{"t1": gs}, map[string][]*roles.RoleEntry{"t1": rs}, vocab, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		got  []byte
		want any
	}{
		{"tenant grants", extractBundleFile(t, tenant.Data, "grants/data.json"), wantGrants},
		{"tenant roles", extractBundleFile(t, tenant.Data, "roles/data.json"), wantRoles},
		{"gateway grants", extractBundleFile(t, gateway.Data, "tenants/t1/grants/data.json"), wantGrants},
		{"gateway roles", extractBundleFile(t, gateway.Data, "tenants/t1/roles/data.json"), wantGatewayRoles},
	} {
		want, err := json.Marshal(tc.want)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(tc.got, want) {
			t.Errorf("%s differ from the per-call expansion:\n got %s\nwant %s", tc.name, tc.got, want)
		}
	}
}
