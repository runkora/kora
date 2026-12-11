package agents

import (
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// fakePlacements is the registry as the provisioner and the watcher read it.
type fakePlacements map[string]declarative.Placement

func (f fakePlacements) TenantPlacement(id string) (declarative.Placement, bool) {
	p, ok := f[id]
	// The registry reports false for a tenant that declares no placement.
	return p, ok && !reflect.DeepEqual(p, declarative.Placement{})
}

func (f fakePlacements) TenantIDs() []string {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	return ids
}

func teamAPlacement(poolSize int32) declarative.Placement {
	return declarative.Placement{
		NodeSelector: map[string]string{"pool": "team-a"},
		Tolerations:  []corev1.Toleration{{Key: "dedicated", Operator: corev1.TolerationOpEqual, Value: "team-a", Effect: corev1.TaintEffectNoSchedule}},
		PoolSize:     &poolSize,
	}
}

// A tenant with no placement renders the manifests it rendered before the
// registry carried one: the same pool and the same sandbox pod, whether the
// provisioner has no source, a source without the tenant, or an empty entry.
func TestTenantPlacement_NoPlacementRendersIdentically(t *testing.T) {
	render := func(p *K8sProvisioner) (any, any) {
		p.cfg.PoolSize = 2
		pool, err := p.buildTenantPool("acme", "kora-tenant-acme")
		if err != nil {
			t.Fatal(err)
		}
		return pool, buildTestSandboxPod(p, Run{ID: "run-1", TenantID: "acme", PodName: "pool-a"}, "coder", "kora-tenant-acme", testSandboxSpec(), "tok")
	}
	wantPool, wantPod := render(podSecurityProvisioner())
	for name, src := range map[string]tenantPlacements{
		"unknown tenant": fakePlacements{"globex": teamAPlacement(5)},
		"empty entry":    fakePlacements{"acme": {}},
	} {
		p := podSecurityProvisioner()
		p.SetTenantPlacements(src)
		pool, pod := render(p)
		if !reflect.DeepEqual(pool, wantPool) {
			t.Errorf("%s: pool differs from the render without placement", name)
		}
		if !reflect.DeepEqual(pod, wantPod) {
			t.Errorf("%s: sandbox pod differs from the render without placement", name)
		}
	}
}

// The tenant placement reaches the pool template and the sandbox pod, lands
// between the workloads values and the manifest patches, and leaves other
// tenants alone.
func TestTenantPlacement_AppliesBetweenWorkloadsAndPatches(t *testing.T) {
	p := podSecurityProvisioner()
	p.cfg.PoolSize = 2
	p.cfg.Workloads.SessionManager.NodeSelector = map[string]string{"pool": "shared", "arch": "arm64"}
	p.cfg.Workloads.Sandbox.NodeSelector = map[string]string{"pool": "sandbox"}
	p.cfg.Workloads.Sandbox.Tolerations = []corev1.Toleration{{Key: "install", Operator: corev1.TolerationOpExists}}
	p.cfg.Patches = loadTestPatches(t, map[string]string{
		"10-sts.yaml": `target: {kind: StatefulSet}
patch: |
  apiVersion: apps/v1
  kind: StatefulSet
  metadata: {name: any}
  spec:
    template:
      spec:
        nodeSelector: {arch: amd64}
`,
	})
	p.cfg.Workspace.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
	p.SetTenantPlacements(fakePlacements{"acme": teamAPlacement(4)})

	pool, err := p.buildTenantPool("acme", "kora-tenant-acme")
	if err != nil {
		t.Fatal(err)
	}
	if got := *pool.Spec.Replicas; got != 4 {
		t.Errorf("pool replicas = %d, want the tenant's 4", got)
	}
	// The tenant wins over the workloads value, and the patch wins over both.
	wantSelector := map[string]string{"pool": "team-a", "arch": "amd64"}
	if got := pool.Spec.Template.Spec.NodeSelector; !reflect.DeepEqual(got, wantSelector) {
		t.Errorf("pool nodeSelector = %v, want %v", got, wantSelector)
	}
	if got := pool.Spec.Template.Spec.Tolerations; len(got) != 1 || got[0].Key != "dedicated" {
		t.Errorf("pool tolerations = %v", got)
	}

	pod := buildTestSandboxPod(p, Run{ID: "run-1", TenantID: "acme", PodName: "pool-a"}, "coder", "kora-tenant-acme", testSandboxSpec(), "tok")
	if got := pod.Spec.NodeSelector; !reflect.DeepEqual(got, map[string]string{"pool": "team-a"}) {
		t.Errorf("sandbox nodeSelector = %v", got)
	}
	if got := pod.Spec.Tolerations; len(got) != 2 || got[0].Key != "install" || got[1].Key != "dedicated" {
		t.Errorf("sandbox tolerations = %v, want the install toleration then the tenant's", got)
	}

	other, err := p.buildTenantPool("globex", "kora-tenant-globex")
	if err != nil {
		t.Fatal(err)
	}
	if *other.Spec.Replicas != 2 || other.Spec.Template.Spec.NodeSelector["pool"] != "shared" {
		t.Errorf("another tenant's pool picked up the placement: %v replicas, %v", *other.Spec.Replicas, other.Spec.Template.Spec.NodeSelector)
	}
}

// Over a ReadWriteOnce workspace the sandbox is pinned to its session-manager
// pod's node, so the tenant node selector is skipped and the install's selector
// stays. The tenant tolerations still apply, so the sandbox tolerates the taints
// of that node.
func TestTenantPlacement_ReadWriteOnceSandboxSkipsNodeSelector(t *testing.T) {
	p := podSecurityProvisioner()
	p.cfg.Workspace.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
	p.cfg.Workloads.Sandbox.NodeSelector = map[string]string{"pool": "sandbox"}
	p.cfg.Workloads.Sandbox.Tolerations = []corev1.Toleration{{Key: "install", Operator: corev1.TolerationOpExists}}
	p.SetTenantPlacements(fakePlacements{"acme": teamAPlacement(4)})

	pod := buildTestSandboxPod(p, Run{ID: "run-1", TenantID: "acme", PodName: "pool-a"}, "coder", "kora-tenant-acme", testSandboxSpec(), "tok")
	if got := pod.Spec.NodeSelector; !reflect.DeepEqual(got, map[string]string{"pool": "sandbox"}) {
		t.Errorf("sandbox nodeSelector = %v, want the install's alone", got)
	}
	if got := pod.Spec.Tolerations; len(got) != 2 || got[0].Key != "install" || got[1].Key != "dedicated" {
		t.Errorf("sandbox tolerations = %v, want the install toleration then the tenant's", got)
	}

	pool, err := p.buildTenantPool("acme", "kora-tenant-acme")
	if err != nil {
		t.Fatal(err)
	}
	if got := pool.Spec.Template.Spec.NodeSelector; !reflect.DeepEqual(got, map[string]string{"pool": "team-a"}) {
		t.Errorf("pool nodeSelector = %v, want the tenant's", got)
	}
}

// A placement change changes the pool template hash, which rolls the pool pods.
// A pool size change alone does not.
func TestTenantPlacement_ChangesPoolTemplateHash(t *testing.T) {
	hash := func(placement declarative.Placement) string {
		p := podSecurityProvisioner()
		p.SetTenantPlacements(fakePlacements{"acme": placement})
		pool, err := p.buildTenantPool("acme", "kora-tenant-acme")
		if err != nil {
			t.Fatal(err)
		}
		return pool.Spec.Template.Annotations[poolTemplateAnnotation]
	}
	base := hash(declarative.Placement{})
	if hash(teamAPlacement(1)) == base {
		t.Error("a node selector left the pool template hash unchanged")
	}
	size := int32(9)
	if hash(declarative.Placement{PoolSize: &size}) != base {
		t.Error("a pool size alone changed the pool template hash")
	}
}

// SizePool sizes the pool from the tenant's pool size, falling back to the install value.
func TestSizePool_UsesTenantPoolSize(t *testing.T) {
	for name, tc := range map[string]struct {
		src  tenantPlacements
		want int32
	}{
		"tenant size":      {fakePlacements{"acme": teamAPlacement(5)}, 6},
		"tenant size zero": {fakePlacements{"acme": {PoolSize: new(int32)}}, 1},
		"no placement":     {fakePlacements{}, 4},
		"no source":        {nil, 4},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPoolFixture()
			f.dep.Labels[tenantLabel] = "acme"
			p, client, _ := bindProvisioner(t, []runtime.Object{f.dep, f.rs}...)
			p.cfg.PoolSize = 3
			p.SetTenantPlacements(tc.src)
			if err := p.SizePool(t.Context(), scaleTestNS, 1); err != nil {
				t.Fatal(err)
			}
			dep, err := client.AppsV1().Deployments(scaleTestNS).Get(t.Context(), poolName, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := *dep.Spec.Replicas; got != tc.want {
				t.Errorf("replicas = %d, want %d", got, tc.want)
			}
		})
	}
}

type fakeAgentLister []AgentType

func (f fakeAgentLister) ListActiveAgentTypes(context.Context) ([]AgentType, error) { return f, nil }

type fakeApplier struct {
	applied []string
	pools   []string
	fail    bool
}

func (f *fakeApplier) ApplyTenantPool(_ context.Context, tenantID, namespace string) error {
	f.pools = append(f.pools, namespace+"/"+tenantID)
	if f.fail {
		return errors.New("apply failed")
	}
	return nil
}

func (f *fakeApplier) ProvisionAgentType(_ context.Context, at AgentType, namespace string) error {
	f.applied = append(f.applied, namespace+"/"+at.Slug)
	if f.fail {
		return errors.New("apply failed")
	}
	return nil
}

func newTestWatcher(reg fakePlacements, applier *fakeApplier) *PlacementWatcher {
	ats := fakeAgentLister{{Slug: "a", TenantID: "acme"}, {Slug: "b", TenantID: "acme"}, {Slug: "c", TenantID: "globex"}}
	return NewPlacementWatcher(reg, ats, applier, func(id string) string { return "ns-" + id }, logging.NewLoggerWithOutput(io.Discard))
}

// The watcher applies every tenant that declares a placement on its first pass, because startup's
// ApplyAll does not retry, and leaves a tenant with none to ApplyAll. It then re-renders only the
// agents of a tenant whose placement changes, and does nothing for an unchanged entry.
func TestPlacementWatcher_ReappliesChangedTenant(t *testing.T) {
	reg := fakePlacements{"acme": teamAPlacement(1), "globex": {}}
	applier := &fakeApplier{}
	w := newTestWatcher(reg, applier)

	w.Sync(t.Context())
	w.Sync(t.Context())
	slices.Sort(applier.applied)
	if want := []string{"ns-acme/a", "ns-acme/b"}; !reflect.DeepEqual(applier.applied, want) {
		t.Fatalf("applied %v on the first pass and an unchanged registry, want %v", applier.applied, want)
	}
	applier.applied = nil

	reg["acme"] = teamAPlacement(2)
	w.Sync(t.Context())
	if want := []string{"ns-acme/a", "ns-acme/b"}; !reflect.DeepEqual(applier.applied, want) {
		t.Fatalf("applied %v, want %v", applier.applied, want)
	}
	w.Sync(t.Context())
	if len(applier.applied) != 2 {
		t.Errorf("applied again with no change: %v", applier.applied)
	}

	// A tenant that gains a placement is a change too.
	reg["globex"] = teamAPlacement(1)
	w.Sync(t.Context())
	if got := applier.applied[len(applier.applied)-1]; got != "ns-globex/c" {
		t.Errorf("last applied %q, want ns-globex/c", got)
	}
}

// A failed re-render is tried again on the next pass until it succeeds.
func TestPlacementWatcher_RetriesAFailedApply(t *testing.T) {
	reg := fakePlacements{"acme": teamAPlacement(1)}
	applier := &fakeApplier{}
	w := newTestWatcher(reg, applier)
	w.Sync(t.Context())
	applier.applied = nil

	reg["acme"] = teamAPlacement(2)
	applier.fail = true
	w.Sync(t.Context())
	failed := len(applier.applied)
	if failed == 0 {
		t.Fatal("nothing applied")
	}
	applier.fail = false
	w.Sync(t.Context())
	if len(applier.applied) <= failed {
		t.Fatal("the failed re-render was not tried again")
	}
	done := len(applier.applied)
	w.Sync(t.Context())
	if len(applier.applied) != done {
		t.Error("kept re-rendering after success")
	}
}

// A registry that is empty at startup and gains a tenant later still has that tenant's placement applied,
// as does a tenant that leaves the registry and returns.
func TestPlacementWatcher_AppliesTenantFirstSeenAfterStartup(t *testing.T) {
	reg := fakePlacements{}
	applier := &fakeApplier{}
	w := newTestWatcher(reg, applier)
	w.Sync(t.Context())
	if len(applier.applied) != 0 {
		t.Fatalf("applied %v for an empty registry", applier.applied)
	}

	reg["acme"] = teamAPlacement(1)
	w.Sync(t.Context())
	if want := []string{"ns-acme/a", "ns-acme/b"}; !reflect.DeepEqual(applier.applied, want) {
		t.Fatalf("applied %v for a tenant first seen after startup, want %v", applier.applied, want)
	}
	w.Sync(t.Context())
	if len(applier.applied) != 2 {
		t.Errorf("applied again with no change: %v", applier.applied)
	}

	// Suspended: the tenant leaves the registry, and comes back with another placement.
	delete(reg, "acme")
	w.Sync(t.Context())
	reg["acme"] = teamAPlacement(3)
	w.Sync(t.Context())
	if len(applier.applied) != 4 {
		t.Errorf("applied %v after the tenant was reactivated, want a second render of both agents", applier.applied)
	}
}

// A first pass whose startup apply failed still reaches the tenant: nothing is recorded as applied that
// the watcher did not apply, and a failure is retried.
func TestPlacementWatcher_FirstPassFailureIsRetried(t *testing.T) {
	reg := fakePlacements{"acme": teamAPlacement(1)}
	applier := &fakeApplier{fail: true}
	w := newTestWatcher(reg, applier)
	w.Sync(t.Context())
	applier.fail = false
	applier.applied = nil
	w.Sync(t.Context())
	if want := []string{"ns-acme/a", "ns-acme/b"}; !reflect.DeepEqual(applier.applied, want) {
		t.Fatalf("applied %v after a failed first pass, want %v", applier.applied, want)
	}
}

// A tenant with no active agent keeps its pool, so the watcher reconciles the pool directly.
func TestPlacementWatcher_ReconcilesPoolOfTenantWithoutAgents(t *testing.T) {
	reg := fakePlacements{"idle": teamAPlacement(1)}
	applier := &fakeApplier{}
	w := newTestWatcher(reg, applier)
	w.Sync(t.Context())
	if want := []string{"ns-idle/idle"}; !reflect.DeepEqual(applier.pools, want) {
		t.Fatalf("pools %v, want %v", applier.pools, want)
	}
	reg["idle"] = teamAPlacement(2)
	w.Sync(t.Context())
	if len(applier.pools) != 2 {
		t.Errorf("pools %v after a placement change, want a second reconcile", applier.pools)
	}
}

// ApplyTenantPool sizes the pool of a tenant with no agents to the tenant's pool size, so a pool
// size of zero removes the spare pods.
func TestApplyTenantPool_SizesPoolWithoutAgents(t *testing.T) {
	f := newPoolFixture()
	f.dep.Labels[tenantLabel] = "acme"
	p, client, _ := bindProvisioner(t, []runtime.Object{f.dep, f.rs}...)
	p.cfg.PoolSize = 3
	p.SetTenantPlacements(fakePlacements{"acme": {PoolSize: new(int32)}})
	if err := p.ApplyTenantPool(t.Context(), "acme", scaleTestNS); err != nil {
		t.Fatal(err)
	}
	dep, err := client.AppsV1().Deployments(scaleTestNS).Get(t.Context(), poolName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := *dep.Spec.Replicas; got != 0 {
		t.Errorf("replicas = %d, want 0", got)
	}
	if err := p.ApplyTenantPool(t.Context(), "nobody", "no-pool-namespace"); err != nil {
		t.Errorf("a tenant with no pool: %v", err)
	}
}

// Before the pool cache has synced a missing Deployment proves nothing, so ApplyTenantPool returns an error
// for the watcher to retry.
func TestApplyTenantPool_FailsBeforeCacheSync(t *testing.T) {
	p := cacheProvisioner(fake.NewClientset())
	if err := p.ApplyTenantPool(t.Context(), "idle", scaleTestNS); !errors.Is(err, errPoolCacheNotSynced) {
		t.Fatalf("err = %v, want errPoolCacheNotSynced", err)
	}
}

// A failed pool reconcile of a tenant with no agents leaves the tenant unapplied, so the next pass retries it
// although its placement is unchanged.
func TestPlacementWatcher_RetriesPoolOfTenantWithoutAgents(t *testing.T) {
	reg := fakePlacements{"idle": teamAPlacement(1)}
	applier := &fakeApplier{fail: true}
	w := newTestWatcher(reg, applier)
	w.Sync(t.Context())
	applier.fail = false
	applier.pools = nil
	w.Sync(t.Context())
	if want := []string{"ns-idle/idle"}; !reflect.DeepEqual(applier.pools, want) {
		t.Fatalf("pools %v after a failed first pass, want %v", applier.pools, want)
	}
	applier.pools = nil
	w.Sync(t.Context())
	if len(applier.pools) != 0 {
		t.Errorf("pools %v after a successful pass, want none", applier.pools)
	}
}
