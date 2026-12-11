package declarative

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/runkora/kora/backend/internal/platform/crdtest"
)

const registryYAML = `version: v1
tenants:
  - id: acme
    displayName: Acme
    state: active
    oidc: {issuerURL: https://idp, clientID: c, scopes: [openid]}
    apiAuthoring: Disabled
    budget: {limitUSD: 1000, resetCadence: monthly}
    events: {retentionDays: 90}
    limits: {agents: 20, concurrentRuns: 0, sandboxSize: {memory: 4Gi}}
    placement:
      nodeSelector: {pool: a}
      tolerations: [{key: dedicated, operator: Exists}]
      poolSize: 2
      warming: {enabled: false}
    scheduling: {weight: 5}
  - id: beta
    state: active
    apiAuthoring: Enabled
    events: {retentionDays: 0}
  - id: refused
    state: active
    apiAuthoring: Enabled
  - id: gone
    state: suspended
    events: {retentionDays: 7}
`

func writeRegistry(t *testing.T, path, body string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestRegistry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)

	ids := r.TenantIDs()
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"acme", "beta", "refused"}) {
		t.Errorf("TenantIDs() = %v, want the active tenants", ids)
	}
	for id, want := range map[string]bool{"acme": false, "beta": true, "refused": true, "unknown": true} {
		if got := r.APIAuthoringEnabled(id); got != want {
			t.Errorf("APIAuthoringEnabled(%q) = %v, want %v", id, got, want)
		}
	}
	if b, ok := r.TenantBudget("acme"); !ok || b.LimitUSD != 1000 || b.ResetCadence != "monthly" {
		t.Errorf("TenantBudget(acme) = %+v, %v", b, ok)
	}
	if _, ok := r.TenantBudget("beta"); ok {
		t.Error("beta declares no budget")
	}
	if got := r.EventRetentionDays(); len(got) != 1 || got["acme"] != 90 {
		t.Errorf("EventRetentionDays() = %v, want only acme at 90", got)
	}
	if err := r.Err(); err != nil {
		t.Errorf("Err() = %v", err)
	}
}

func TestRegistryLimitsPlacementAndWeight(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)

	l, ok := r.TenantLimits("acme")
	if !ok || l.Agents == nil || *l.Agents != 20 || l.ConcurrentRuns == nil || *l.ConcurrentRuns != 0 ||
		l.Triggers != nil || l.SandboxSize == nil || l.SandboxSize.Memory != "4Gi" {
		t.Errorf("TenantLimits(acme) = %+v, %v", l, ok)
	}
	p, ok := r.TenantPlacement("acme")
	if !ok || p.NodeSelector["pool"] != "a" || len(p.Tolerations) != 1 || p.Tolerations[0].Key != "dedicated" ||
		p.PoolSize == nil || *p.PoolSize != 2 || p.Warming == nil || *p.Warming.Enabled {
		t.Errorf("TenantPlacement(acme) = %+v, %v", p, ok)
	}
	if got := r.TenantWeight("acme"); got != 5 {
		t.Errorf("TenantWeight(acme) = %d, want 5", got)
	}
	for _, id := range []string{"beta", "unknown"} {
		if _, ok := r.TenantLimits(id); ok {
			t.Errorf("TenantLimits(%q) reported a limit", id)
		}
		if _, ok := r.TenantPlacement(id); ok {
			t.Errorf("TenantPlacement(%q) reported a placement", id)
		}
		if got := r.TenantWeight(id); got != 1 {
			t.Errorf("TenantWeight(%q) = %d, want the default 1", id, got)
		}
	}
}

// TenantScheduling pairs each active tenant's weight with its limits from one read, and hands out copies.
func TestRegistryTenantScheduling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)

	got := map[string]TenantScheduling{}
	for _, e := range r.TenantScheduling() {
		got[e.ID] = e
	}
	acme, ok := got["acme"]
	if !ok || acme.Weight != 5 || acme.Limits.ConcurrentRuns == nil || *acme.Limits.ConcurrentRuns != 0 {
		t.Fatalf("acme = %+v, %v; want weight 5 and a concurrent run limit of 0", acme, ok)
	}
	if beta, ok := got["beta"]; !ok || beta.Weight != DefaultTenantWeight || beta.Limits.ConcurrentRuns != nil {
		t.Errorf("beta = %+v, %v; want the default weight and no limit", beta, ok)
	}
	*acme.Limits.ConcurrentRuns = 9
	if l, _ := r.TenantLimits("acme"); *l.ConcurrentRuns != 0 {
		t.Error("changing a returned limit changed the registry")
	}
}

func TestRegistryLimitsFailOpen(t *testing.T) {
	for name, path := range map[string]string{"unset": "", "missing": filepath.Join(t.TempDir(), "missing.yaml")} {
		r := NewRegistry(path)
		if _, ok := r.TenantLimits("acme"); ok || r.TenantWeight("acme") != 1 {
			t.Errorf("%s: a registry with no file must apply no limit", name)
		}
	}
	bad := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, bad, "tenants: [", time.Unix(1, 0))
	r := NewRegistry(bad)
	if _, ok := r.TenantLimits("acme"); ok {
		t.Error("an unreadable registry must apply no limit")
	}
	if _, ok := r.TenantPlacement("acme"); ok || r.TenantWeight("acme") != 1 {
		t.Error("an unreadable registry must apply no placement and the default weight")
	}
}

func TestRegistryLimitsReloadAndKeepLastGood(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)
	if l, _ := r.TenantLimits("acme"); l.Agents == nil || *l.Agents != 20 {
		t.Fatal("acme starts at 20 agents")
	}

	writeRegistry(t, path, "tenants:\n  - {id: acme, state: active, limits: {agents: 3}, scheduling: {weight: 9}}\n", time.Unix(2, 0))
	if l, _ := r.TenantLimits("acme"); *l.Agents != 3 || r.TenantWeight("acme") != 9 {
		t.Error("a changed file is re-read")
	}

	writeRegistry(t, path, "tenants: [", time.Unix(3, 0))
	if l, ok := r.TenantLimits("acme"); !ok || *l.Agents != 3 || r.TenantWeight("acme") != 9 {
		t.Error("a parse failure keeps the last good limits")
	}
}

// TestRegistryLimitsAreCopies holds that a caller changing the limits it was
// given does not change what the next caller reads.
func TestRegistryLimitsAreCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)
	l, _ := r.TenantLimits("acme")
	*l.Agents = 999
	if again, _ := r.TenantLimits("acme"); *again.Agents != 20 {
		t.Errorf("agents = %d after a caller changed its copy, want 20", *again.Agents)
	}
}

func TestRegistryReloadsAndKeepsLastGood(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)
	if !r.APIAuthoringEnabled("beta") {
		t.Fatal("beta starts enabled")
	}

	writeRegistry(t, path, "tenants:\n  - {id: beta, state: active, apiAuthoring: Disabled}\n", time.Unix(2, 0))
	if r.APIAuthoringEnabled("beta") {
		t.Error("a changed file is re-read")
	}
	if slices.Contains(r.TenantIDs(), "acme") {
		t.Error("a tenant removed from the file is gone")
	}

	writeRegistry(t, path, "tenants: [", time.Unix(3, 0))
	if r.Err() == nil {
		t.Error("Err() reports a parse failure")
	}
	if r.APIAuthoringEnabled("beta") {
		t.Error("a parse failure keeps the last good file")
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if r.Err() == nil || r.APIAuthoringEnabled("beta") || !slices.Contains(r.TenantIDs(), "beta") {
		t.Error("a removed file keeps the last good contents and reports an error")
	}
}

func TestRegistryWithoutFile(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "missing.yaml")} {
		r := NewRegistry(path)
		if len(r.TenantIDs()) != 0 {
			t.Errorf("%q: no tenants expected", path)
		}
		if !r.APIAuthoringEnabled("acme") || r.Err() != nil || r.Loaded() {
			t.Errorf("%q: defaults expected", path)
		}
	}
}

func TestRegistryWithNoTenantsIsLoaded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, "tenants: []\n", time.Unix(1, 0))
	r := NewRegistry(path)
	if !r.Loaded() {
		t.Fatal("a file with no tenants is loaded")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if !r.Loaded() || r.Err() == nil {
		t.Error("a good read of no tenants stays loaded after the file disappears")
	}
}

func TestRegistryUnreadableFromStartRefusesAPIWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, "tenants: [", time.Unix(1, 0))
	r := NewRegistry(path)
	if r.APIAuthoringEnabled("acme") {
		t.Error("an unreadable registry with no good copy must refuse API writes")
	}
	if r.Err() == nil || r.Loaded() {
		t.Error("Err() reports the parse failure on every call, and nothing is loaded")
	}
	writeRegistry(t, path, registryYAML, time.Unix(2, 0))
	if !r.APIAuthoringEnabled("beta") || r.Err() != nil {
		t.Error("a fixed file is read again")
	}
}

func TestTenantForNamespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, `version: v1
tenants:
  - {id: old, state: active}
  - {id: acme, state: active, namespace: acme-prod}
  - {id: gone, state: suspended, namespace: gone-ns}
  - {id: dup1, state: active, namespace: shared-ns}
  - {id: dup2, state: active, namespace: shared-ns}
`, time.Unix(1, 0))
	r := NewRegistry(path)
	for ns, want := range map[string]string{"shared-ns": "", "kora-tenant-old": "old", "acme-prod": "acme", "kora-tenant-acme": "", "gone-ns": "", "": ""} {
		got, ok := r.TenantForNamespace(ns)
		if got != want || ok != (want != "") {
			t.Errorf("TenantForNamespace(%q) = %q, %v; want %q", ns, got, ok, want)
		}
	}
	if _, ok := NewRegistry("").TenantForNamespace("kora-tenant-old"); ok {
		t.Error("an unset registry mapped a namespace")
	}
}

func TestTenantForNamespaceSkipsRefusedTenant(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, `version: v1
tenants:
  - {id: owner, state: active, namespace: shared-ns}
  - {id: refused, state: active, namespace: shared-ns, namespaceRefused: true}
  - {id: dup1, state: active, namespace: dup-ns}
  - {id: dup2, state: active, namespace: dup-ns}
  - {id: dup3, state: active, namespace: dup-ns, namespaceRefused: true}
`, time.Unix(1, 0))
	r := NewRegistry(path)
	if got, ok := r.TenantForNamespace("shared-ns"); !ok || got != "owner" {
		t.Errorf("TenantForNamespace(shared-ns) = %q, %v; want owner", got, ok)
	}
	if got, ok := r.TenantForNamespace("dup-ns"); ok {
		t.Errorf("other duplicates must still fail closed, got %q", got)
	}
}

func TestPlacementLayering(t *testing.T) {
	base := map[string]string{"pool": "shared", "arch": "arm64"}
	baseTol := []corev1.Toleration{{Key: "install", Operator: corev1.TolerationOpExists}}

	var none Placement
	if got := none.NodeSelectorOver(base); !maps.Equal(got, base) {
		t.Errorf("empty placement changed the selector: %v", got)
	}
	if got := none.TolerationsOver(baseTol); !slices.Equal(got, baseTol) {
		t.Errorf("empty placement changed the tolerations: %v", got)
	}
	if got := none.PoolSizeOr(3); got != 3 {
		t.Errorf("PoolSizeOr = %d, want the fallback 3", got)
	}
	if !none.WarmingEnabled() {
		t.Error("warming is off for a tenant that sets nothing")
	}

	size, off := int32(0), false
	p := Placement{
		NodeSelector: map[string]string{"pool": "team-a"},
		Tolerations:  []corev1.Toleration{{Key: "dedicated", Operator: corev1.TolerationOpExists}},
		PoolSize:     &size,
		Warming:      &Warming{Enabled: &off},
	}
	if got := p.NodeSelectorOver(base); !maps.Equal(got, map[string]string{"pool": "team-a", "arch": "arm64"}) {
		t.Errorf("selector = %v, want the tenant key to win and the install key to stay", got)
	}
	if base["pool"] != "shared" {
		t.Error("NodeSelectorOver mutated its base")
	}
	if got := p.TolerationsOver(baseTol); len(got) != 2 || got[1].Key != "dedicated" {
		t.Errorf("tolerations = %v", got)
	}
	if got := p.PoolSizeOr(3); got != 0 {
		t.Errorf("PoolSizeOr = %d, want an explicit 0 to win", got)
	}
	if p.WarmingEnabled() {
		t.Error("warming enabled: false was ignored")
	}
}

// TestKoraTenantCRDSandboxSizeQuantities holds the pattern on the sandbox size
// cap to the quantities the Kubernetes parser accepts, so a value the cap
// reads at sizing time is never refused at apply time and a value such as 4GB
// is refused at apply time and not at sizing time.
func TestKoraTenantCRDSandboxSizeQuantities(t *testing.T) {
	schema := crdtest.Schema(t, "generated/runkora.io_koratenants.yaml")
	size := crdtest.Prop(crdtest.Prop(crdtest.Prop(schema, "spec"), "limits"), "sandboxSize")
	if size == nil {
		t.Fatal("the KoraTenant CRD has no spec.limits.sandboxSize")
	}

	for _, v := range []string{"2", "500m", "4Gi", "10Gi", "1.5", "0.5Gi", "1e3", "128974848", "129e6", "100M"} {
		if _, err := resource.ParseQuantity(v); err != nil {
			t.Fatalf("%q is not a Kubernetes quantity: %v", v, err)
		}
		for _, field := range []string{"cpu", "memory", "disk"} {
			if err := crdtest.Validate(t, size, map[string]any{field: v}); err != nil {
				t.Errorf("%s %q refused: %v", field, v, err)
			}
		}
	}
	for _, v := range []string{"4GB", "4 Gi", "abc", "1.5.2", "4gi", "0x10"} {
		if _, err := resource.ParseQuantity(v); err == nil {
			t.Fatalf("%q parses as a Kubernetes quantity, so it does not belong in the refused list", v)
		}
		for _, field := range []string{"cpu", "memory", "disk"} {
			if err := crdtest.Validate(t, size, map[string]any{field: v}); err == nil {
				t.Errorf("%s %q admitted", field, v)
			}
		}
	}
	// A negative cap parses as a quantity but would refuse every sandbox, so
	// the CRD refuses it as well.
	for _, v := range []string{"-4Gi", "-1", "+4Gi"} {
		for _, field := range []string{"cpu", "memory", "disk"} {
			if err := crdtest.Validate(t, size, map[string]any{field: v}); err == nil {
				t.Errorf("%s %q admitted", field, v)
			}
		}
	}
}

// LimitOf reads one count limit, and a zero limit stays a limit.
func TestLimitOf(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	writeRegistry(t, path, registryYAML, time.Unix(1, 0))
	r := NewRegistry(path)
	agents := func(l Limits) *int32 { return l.Agents }
	runs := func(l Limits) *int32 { return l.ConcurrentRuns }

	if got := LimitOf(r, "acme", agents); got == nil || *got != 20 {
		t.Errorf("LimitOf(acme, agents) = %s, want 20", showLimit(got))
	}
	if got := LimitOf(r, "acme", runs); got == nil || *got != 0 {
		t.Errorf("LimitOf(acme, concurrent runs) = %s, want 0", showLimit(got))
	}
	if got := LimitOf(r, "acme", func(l Limits) *int32 { return l.Triggers }); got != nil {
		t.Errorf("LimitOf(acme, triggers) = %d, want none", *got)
	}
	if got := LimitOf(r, "unknown", agents); got != nil {
		t.Errorf("LimitOf(unknown) = %d, want none", *got)
	}
	if got := LimitOf(nil, "acme", agents); got != nil {
		t.Errorf("LimitOf(nil source) = %d, want none", *got)
	}
}

// showLimit prints a limit for a failure message, since a pointer would print as an address.
func showLimit[T int32 | int64](p *T) string {
	if p == nil {
		return "none"
	}
	return strconv.FormatInt(int64(*p), 10)
}
