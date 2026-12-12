package agents

import (
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

// TestRenderResources_ParityWithBuilders is a smoke test that pins the shape
// of the rendered manifests to what the runtime `ensure*` code builds. If a
// runtime builder gains a field (e.g. Service.TargetPort), this test fails
// unless RenderResources is updated to match.
func TestRenderResources_ParityWithBuilders(t *testing.T) {
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
	}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}
	objs, err := RenderResources(cfg, at, "tenant-example", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 4 {
		t.Fatalf("expected 4 objects (Service, pool SA, pool Deployment, sandbox Pod), got %d", len(objs))
	}

	// Service must include TargetPort (matches ensureHeadlessService).
	svc, ok := objs[0].(*corev1.Service)
	if !ok {
		t.Fatalf("objs[0] not *corev1.Service: %T", objs[0])
	}
	if len(svc.Spec.Ports) != 1 {
		t.Fatalf("Service.Ports: got %d, want 1", len(svc.Spec.Ports))
	}
	port := svc.Spec.Ports[0]
	if port.Name != "http" || port.Port != sessionManagerPort {
		t.Errorf("Service.Ports[0]: got %+v", port)
	}
	if port.TargetPort != intstr.FromString("http") {
		t.Errorf("Service.TargetPort: got %v, want IntOrString(\"http\")", port.TargetPort)
	}
	if svc.Spec.ClusterIP != "None" {
		t.Errorf("Service.ClusterIP: got %q, want None (headless)", svc.Spec.ClusterIP)
	}

	if sa, ok := objs[1].(*corev1.ServiceAccount); !ok || sa.Name != poolName {
		t.Errorf("objs[1] = %+v, want the pool ServiceAccount", objs[1])
	}
	if pool, ok := objs[2].(*appsv1.Deployment); !ok || pool.Name != poolName {
		t.Errorf("objs[2] = %T, want the pool Deployment", objs[2])
	}

	// Sandbox Pod name derived from run ID.
	pod, ok := objs[3].(*corev1.Pod)
	if !ok {
		t.Fatalf("objs[3] not *corev1.Pod: %T", objs[3])
	}
	if pod.Name != "sandbox-sample-run" {
		t.Errorf("sandbox Pod.Name: got %q, want %q", pod.Name, "sandbox-sample-run")
	}
	if pod.Labels["runkora.io/role"] != "sandbox" {
		t.Errorf("sandbox Pod missing runkora.io/role=sandbox label: %v", pod.Labels)
	}
}

// TestRenderResources_AppliesPatches checks the preview carries both patch
// flavours and leaves the sandbox identity labels in place.
func TestRenderResources_AppliesPatches(t *testing.T) {
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
		Patches: loadTestPatches(t, map[string]string{
			"10-sts.yaml": `target: {kind: StatefulSet}
patch: |
  apiVersion: apps/v1
  kind: StatefulSet
  metadata: {name: any}
  spec:
    template:
      spec:
        nodeSelector: {disktype: ssd}
`,
			"20-sandbox.yaml": `target: {kind: Pod, labelSelector: runkora.io/role=sandbox}
patch: |
  - {op: add, path: /spec/tolerations, value: [{key: dedicated, operator: Exists}]}
`,
		}),
	}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}
	objs, err := RenderResources(cfg, at, "tenant-example", true)
	if err != nil {
		t.Fatal(err)
	}

	pool, ok := objs[2].(*appsv1.Deployment)
	if !ok {
		t.Fatalf("objs[2] not *appsv1.Deployment: %T", objs[2])
	}
	if pool.Spec.Template.Spec.NodeSelector["disktype"] != "ssd" {
		t.Errorf("pool nodeSelector: got %v", pool.Spec.Template.Spec.NodeSelector)
	}

	pod, ok := objs[3].(*corev1.Pod)
	if !ok {
		t.Fatalf("objs[3] not *corev1.Pod: %T", objs[3])
	}
	if len(pod.Spec.Tolerations) != 1 || pod.Spec.Tolerations[0].Key != "dedicated" {
		t.Errorf("sandbox Pod tolerations: got %v", pod.Spec.Tolerations)
	}
	for k, want := range map[string]string{"runkora.io/role": "sandbox", "runkora.io/run-id": "sample-run", "runkora.io/agent-slug": "coder"} {
		if pod.Labels[k] != want {
			t.Errorf("sandbox Pod label %s: got %q, want %q", k, pod.Labels[k], want)
		}
	}
}

// splitPoolPatches pins agents and sandboxes to separate node pools, the
// topology a dedicated sandbox pool needs. workspace is the PersistentVolumeClaim
// patch under test.
func splitPoolPatches(workspace string) map[string]string {
	return map[string]string{
		"10-agent-placement.yaml": `target: {kind: StatefulSet, labelSelector: runkora.io/agent-type}
patch: |
  apiVersion: apps/v1
  kind: StatefulSet
  metadata: {name: any}
  spec:
    template:
      spec:
        nodeSelector: {workload-tier: kora}
`,
		"11-sandbox-placement.yaml": `target: {kind: Pod, labelSelector: runkora.io/role=sandbox}
patch: |
  apiVersion: v1
  kind: Pod
  metadata: {name: any}
  spec:
    nodeSelector: {workload-tier: kora-sandbox}
`,
		"20-workspace.yaml": workspace,
	}
}

// A sandbox on its own node pool mounts the session-manager's workspace across
// nodes, so ReadWriteOnce cannot work. Catching it here turns a Multi-Attach
// error on the first run into a startup failure.
func TestRenderResources_SplitPoolRejectsReadWriteOnceWorkspace(t *testing.T) {
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
		Patches: loadTestPatches(t, splitPoolPatches(`target: {kind: PersistentVolumeClaim}
patch: |
  apiVersion: v1
  kind: PersistentVolumeClaim
  metadata: {name: any}
  spec:
    storageClassName: gp2
`)),
	}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}

	_, err := RenderResources(cfg, at, "tenant-example", true)
	if err == nil {
		t.Fatal("expected an error for a split node pool with a ReadWriteOnce workspace")
	}
	if !strings.Contains(err.Error(), "ReadWriteMany") {
		t.Errorf("error should name the fix, got: %v", err)
	}
}

func TestRenderResources_SplitPoolAcceptsReadWriteManyWorkspace(t *testing.T) {
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
		Patches: loadTestPatches(t, splitPoolPatches(`target: {kind: PersistentVolumeClaim}
patch: |
  apiVersion: v1
  kind: PersistentVolumeClaim
  metadata: {name: any}
  spec:
    storageClassName: efs
    accessModes: [ReadWriteMany]
`)),
	}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}

	objs, err := RenderResources(cfg, at, "tenant-example", true)
	if err != nil {
		t.Fatal(err)
	}

	pool, ok := objs[2].(*appsv1.Deployment)
	if !ok {
		t.Fatalf("objs[2] not *appsv1.Deployment: %T", objs[2])
	}
	if got := pool.Spec.Template.Spec.NodeSelector["workload-tier"]; got != "kora" {
		t.Errorf("pool workload-tier: got %q, want kora", got)
	}
	i := slices.IndexFunc(pool.Spec.Template.Spec.Volumes, func(v corev1.Volume) bool { return v.Ephemeral != nil })
	if i < 0 || !slices.Contains(pool.Spec.Template.Spec.Volumes[i].Ephemeral.VolumeClaimTemplate.Spec.AccessModes, corev1.ReadWriteMany) {
		t.Errorf("workspace volume = %+v, want a ReadWriteMany ephemeral claim", pool.Spec.Template.Spec.Volumes)
	}

	pod, ok := objs[3].(*corev1.Pod)
	if !ok {
		t.Fatalf("objs[3] not *corev1.Pod: %T", objs[3])
	}
	if got := pod.Spec.NodeSelector["workload-tier"]; got != "kora-sandbox" {
		t.Errorf("sandbox Pod workload-tier: got %q, want kora-sandbox", got)
	}
}

// Required node affinity separates pools just as a nodeSelector does.
func TestRenderResources_SplitByNodeAffinityRejectsReadWriteOnceWorkspace(t *testing.T) {
	nodeAffinity := func(tier string) string {
		return `
  spec:
    affinity:
      nodeAffinity:
        requiredDuringSchedulingIgnoredDuringExecution:
          nodeSelectorTerms:
            - matchExpressions:
                - {key: workload-tier, operator: In, values: [` + tier + `]}
`
	}
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
		Patches: loadTestPatches(t, map[string]string{
			"10-agent.yaml": `target: {kind: StatefulSet}
patch: |
  apiVersion: apps/v1
  kind: StatefulSet
  metadata: {name: any}
  spec:
    template:` + strings.ReplaceAll(nodeAffinity("kora"), "\n  ", "\n      ") + `
`,
			"11-sandbox.yaml": `target: {kind: Pod, labelSelector: runkora.io/role=sandbox}
patch: |
  apiVersion: v1
  kind: Pod
  metadata: {name: any}` + nodeAffinity("kora-sandbox"),
		}),
	}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}

	_, err := RenderResources(cfg, at, "tenant-example", true)
	if err == nil {
		t.Fatal("expected an error for pools split by required node affinity")
	}
	if !strings.Contains(err.Error(), "ReadWriteMany") {
		t.Errorf("error should name the fix, got: %v", err)
	}
}

// A patch selected by one tenant's or one agent type's labels matches nothing
// when the startup validation renders its stand-in, so the same check runs per
// agent type at provisioning time.
func TestCheckSandboxPlacement_CatchesPatchesScopedToOneAgentType(t *testing.T) {
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
		Patches: loadTestPatches(t, map[string]string{
			"10-agent.yaml": `target: {kind: StatefulSet, labelSelector: "runkora.io/tenant=example"}
patch: |
  apiVersion: apps/v1
  kind: StatefulSet
  metadata: {name: any}
  spec:
    template:
      spec:
        nodeSelector: {workload-tier: kora}
`,
			"11-sandbox.yaml": `target: {kind: Pod, labelSelector: "runkora.io/agent-slug=coder"}
patch: |
  apiVersion: v1
  kind: Pod
  metadata: {name: any}
  spec:
    nodeSelector: {workload-tier: kora-sandbox}
`,
		}),
	}

	// The stand-in the startup validation renders carries neither label.
	standIn := AgentType{ID: "validate", Slug: "validate", TenantID: "validate"}
	if _, err := RenderResources(cfg, standIn, "tenant-validate", true); err != nil {
		t.Fatalf("scoped patches should be a no-op for the stand-in: %v", err)
	}

	p := &K8sProvisioner{cfg: cfg}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}
	err := p.checkSandboxPlacement(at, "tenant-example")
	if err == nil {
		t.Fatal("expected an error for the agent type the patches select")
	}
	if !strings.Contains(err.Error(), "ReadWriteMany") {
		t.Errorf("error should name the fix, got: %v", err)
	}
}

// One side unconstrained is not conclusive: the scheduler may still co-locate
// the pods, so a ReadWriteOnce workspace stays valid.
func TestRenderResources_OneSidedPlacementKeepsReadWriteOnce(t *testing.T) {
	cfg := K8sProvisionerConfig{
		SessionManagerImage:    "kora-session-manager:render",
		SandboxImage:           "kora-sandbox-base:render",
		DefaultEnvironmentSize: testSizes.Default,
		SandboxGRPCPort:        50051,
		SystemNamespace:        "kora-system",
		Patches: loadTestPatches(t, map[string]string{
			"10-sts.yaml": `target: {kind: StatefulSet}
patch: |
  apiVersion: apps/v1
  kind: StatefulSet
  metadata: {name: any}
  spec:
    template:
      spec:
        nodeSelector: {workload-tier: kora}
`,
		}),
	}
	at := AgentType{ID: "render-coder", Slug: "coder", TenantID: "example"}

	if _, err := RenderResources(cfg, at, "tenant-example", true); err != nil {
		t.Fatalf("unconstrained sandbox should not be rejected: %v", err)
	}
}

// RenderResourcesFor lays the tenant's registry placement over the install-wide values, and its sandbox
// and pool agree on the workspace check even when the tenant selector joins only one side of an install
// selector.
func TestRenderResourcesFor_AppliesTenantPlacement(t *testing.T) {
	size := int32(0)
	src := fakePlacements{"example": {NodeSelector: map[string]string{"zone": "a"}, PoolSize: &size}}
	cfg := K8sProvisionerConfig{PoolSize: 3, SessionManagerImage: "sm:render", SandboxImage: "sb:render", DefaultEnvironmentSize: testSizes.Default, SandboxGRPCPort: 50051, SystemNamespace: "kora-system"}
	cfg.Workloads.SessionManager.NodeSelector = map[string]string{"pool": "runtime"}
	at := AgentType{ID: "a", Slug: "coder", TenantID: "example"}
	objs, err := RenderResourcesFor(cfg, src, at, "tenant-example", true)
	if err != nil {
		t.Fatalf("overlapping selectors were rejected: %v", err)
	}
	var pool *appsv1.Deployment
	for _, o := range objs {
		if d, ok := o.(*appsv1.Deployment); ok {
			pool = d
		}
	}
	if pool == nil {
		t.Fatal("no pool rendered")
	}
	if got := pool.Spec.Template.Spec.NodeSelector["zone"]; got != "a" {
		t.Errorf("pool zone selector = %q, want a", got)
	}
	if *pool.Spec.Replicas != 0 {
		t.Errorf("pool replicas = %d, want the tenant pool size 0", *pool.Spec.Replicas)
	}
}
