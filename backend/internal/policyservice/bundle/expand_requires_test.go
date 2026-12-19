package bundle

import (
	"fmt"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/policyservice/grants"
	"github.com/runkora/kora/backend/internal/policyservice/vocabulary"
)

func TestExpandRequires(t *testing.T) {
	reqMap := policy.IndexRequirements(map[string][]string{
		"mcp:kora:agents:list:use":   {"agents:types:read"},
		"mcp:kora:agents:create:use": {"agents:types:write"},
	})
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"no requires", []string{"inference:invoke"}, []string{"inference:invoke"}},
		{"one tool confers its scope", []string{"mcp:kora:agents:list:use", "mcp:invoke"}, []string{"mcp:kora:agents:list:use", "mcp:invoke", "agents:types:read"}},
		{"dedups a shared required scope is kept once", []string{"mcp:kora:agents:list:use", "agents:types:read"}, []string{"mcp:kora:agents:list:use", "agents:types:read"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := reqMap.Expand(tc.in)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("expandRequires(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// TestExpandRequires_PrefixAware verifies a family/parent scope confers the
// requires of every leaf it covers (not only an exact-key match) — so a role or
// grant holding mcp:kora:use passes the gateway PEP AND holds each tool's
// upstream platform scope.
func TestExpandRequires_PrefixAware(t *testing.T) {
	reqMap := policy.IndexRequirements(map[string][]string{
		"mcp:kora:agents:list:use": {"agents:types:read"},
		"mcp:kora:models:list:use": {"inference:list"},
	})

	// The server-level family confers every covered leaf's requires.
	all := strings.Join(reqMap.Expand([]string{"mcp:kora:use"}), ",")
	for _, want := range []string{"agents:types:read", "inference:list"} {
		if !strings.Contains(all, want) {
			t.Errorf("mcp:kora:use should confer %q; got %s", want, all)
		}
	}

	// A narrower family confers only the leaves under it.
	agents := strings.Join(reqMap.Expand([]string{"mcp:kora:agents:use"}), ",")
	if !strings.Contains(agents, "agents:types:read") {
		t.Errorf("mcp:kora:agents:use should confer agents:types:read; got %s", agents)
	}
	if strings.Contains(agents, "inference:list") {
		t.Errorf("mcp:kora:agents:use must not confer the models leaf's inference:list; got %s", agents)
	}
}

func TestExpandRequires_CycleSafe(t *testing.T) {
	reqMap := policy.IndexRequirements(map[string][]string{"a": {"b"}, "b": {"a"}})
	got := reqMap.Expand([]string{"a"})
	if strings.Join(got, ",") != "a,b" {
		t.Errorf("cycle: got %v, want [a b]", got)
	}
}

// A family scope confers its leaves' requires in sorted leaf order, whatever
// order the map holds them in, so two compiles of one input give one revision.
func TestExpandRequires_SortedLeafOrder(t *testing.T) {
	requires := map[string][]string{}
	var vocab []*vocabulary.ScopeEntry
	for i := range 20 {
		leaf := fmt.Sprintf("mcp:srv:tool-%02d:use", i)
		requires[leaf] = []string{fmt.Sprintf("r%02d:read", i)}
		vocab = append(vocab, &vocabulary.ScopeEntry{Scope: leaf, ResourceType: "mcp", Action: "use", Requires: requires[leaf]})
	}
	got := strings.Join(policy.IndexRequirements(requires).Expand([]string{"mcp:srv:use"}), ",")
	if want := "mcp:srv:use,r00:read,r01:read,r02:read,r03:read,r04:read,r05:read,r06:read,r07:read,r08:read,r09:read,r10:read,r11:read,r12:read,r13:read,r14:read,r15:read,r16:read,r17:read,r18:read,r19:read"; got != want {
		t.Errorf("expandRequires = %s, want %s", got, want)
	}

	gs := []*grants.Grant{{ID: "g1", TenantID: "t1", PrincipalType: grants.PrincipalTypeAgent, PrincipalID: "a1", Scopes: []string{"mcp:srv:use"}}}
	first, err := newReplicaCompiler(nil).Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := newReplicaCompiler(nil).Compile("t1", gs, vocab, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != second.Revision {
		t.Errorf("revisions of one input differ: %s and %s", first.Revision, second.Revision)
	}
}
