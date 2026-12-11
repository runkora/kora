package operator

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func tenantAt(name, namespace string, created time.Time) KoraTenant {
	return KoraTenant{
		ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: metav1.NewTime(created)},
		Spec:       KoraTenantSpec{DisplayName: name, Active: true, Namespace: namespace},
	}
}

func TestNamespaceConflict(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	older := tenantAt("acme", "shared", t0)
	newer := tenantAt("beta", "shared", t0.Add(time.Hour))
	sameTime := tenantAt("aaa", "shared", t0)
	derived := tenantAt("gamma", "", t0)
	squatter := tenantAt("delta", "kora-tenant-gamma", t0.Add(time.Hour))
	system := tenantAt("sys", systemNamespace, t0)

	all := []KoraTenant{older, newer, derived, squatter, system}
	cases := []struct {
		name     string
		tenant   KoraTenant
		tenants  []KoraTenant
		conflict bool
	}{
		{"older keeps the namespace", older, all, false},
		{"newer is refused", newer, all, true},
		{"same time: lower name wins", older, []KoraTenant{older, sameTime}, true},
		{"derived namespace is owned", derived, all, false},
		{"explicit copy of a derived namespace", squatter, all, true},
		{"system namespace", system, all, true},
		{"alone", newer, []KoraTenant{newer}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := namespaceConflict(&tc.tenant, tc.tenants)
			if (got != "") != tc.conflict {
				t.Errorf("namespaceConflict = %q, want conflict %v", got, tc.conflict)
			}
		})
	}
}

func TestBuildRegistryYAMLDeclarativeFields(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	locked := tenantAt("acme", "", t0)
	locked.Spec.APIAuthoring = declarative.APIAuthoringDisabled
	locked.Spec.Budget = &declarative.Budget{LimitUSD: 1000, ResetCadence: "monthly"}
	locked.Spec.Events = &declarative.Events{RetentionDays: 90}
	agents, weight, pool := int32(20), int32(4), int32(3)
	locked.Spec.Limits = &declarative.Limits{Agents: &agents, SandboxSize: &declarative.SandboxSizeCap{Memory: "4Gi"}}
	locked.Spec.Placement = &declarative.Placement{NodeSelector: map[string]string{"pool": "a"}, PoolSize: &pool}
	locked.Spec.Scheduling = &declarative.Scheduling{Weight: &weight}
	refused := tenantAt("beta", "kora-tenant-acme", t0.Add(time.Hour))
	suspended := tenantAt("gamma", "", t0)
	suspended.Spec.Active = false

	r := &TenantRegistry{}
	out, err := r.buildRegistryYAML([]KoraTenant{locked, refused, suspended})
	if err != nil {
		t.Fatal(err)
	}
	var reg registryFile
	if err := sigsyaml.Unmarshal([]byte(out), &reg); err != nil {
		t.Fatal(err)
	}
	if len(reg.Tenants) != 2 {
		t.Fatalf("want 2 active tenants, got %+v", reg.Tenants)
	}
	acme, beta := reg.Tenants[0], reg.Tenants[1]
	if acme.APIAuthoring != declarative.APIAuthoringDisabled {
		t.Errorf("acme = %+v", acme)
	}
	if acme.Budget == nil || acme.Budget.LimitUSD != 1000 || acme.Budget.ResetCadence != "monthly" {
		t.Errorf("acme budget = %+v", acme.Budget)
	}
	if acme.Events == nil || acme.Events.RetentionDays != 90 {
		t.Errorf("acme events = %+v", acme.Events)
	}
	if acme.Limits == nil || *acme.Limits.Agents != 20 || acme.Limits.SandboxSize.Memory != "4Gi" {
		t.Errorf("acme limits = %+v", acme.Limits)
	}
	if acme.Placement == nil || acme.Placement.NodeSelector["pool"] != "a" || *acme.Placement.PoolSize != 3 {
		t.Errorf("acme placement = %+v", acme.Placement)
	}
	if acme.Scheduling == nil || *acme.Scheduling.Weight != 4 {
		t.Errorf("acme scheduling = %+v", acme.Scheduling)
	}
	if beta.Limits != nil || beta.Placement != nil || beta.Scheduling != nil {
		t.Errorf("beta carries tenant settings it did not declare: %+v", beta)
	}
	if beta.APIAuthoring != "" || beta.Budget != nil || beta.Events != nil {
		t.Errorf("beta = %+v", beta)
	}
}

func TestReconcileRefusesNamespaceConflict(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	owner := tenantAt("acme", "shared", t0)
	intruder := tenantAt("beta", "shared", t0.Add(time.Hour))
	system := tenantAt("sys", systemNamespace, t0)
	c := fake.NewClientBuilder().WithScheme(NewScheme()).
		WithObjects(&owner, &intruder, &system).
		WithStatusSubresource(&owner, &intruder, &system).Build()
	logger := logging.NewLoggerWithOutput(io.Discard)
	r := &TenantReconciler{Client: c, Registry: NewTenantRegistry(c, logger), Logger: logger}

	for _, name := range []string{"beta", "sys"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: name}})
			if err != nil {
				t.Fatal(err)
			}
			if res.RequeueAfter != time.Minute {
				t.Errorf("RequeueAfter = %v, want 1m", res.RequeueAfter)
			}
			got := &KoraTenant{}
			if err := c.Get(ctx, client.ObjectKey{Name: name}, got); err != nil {
				t.Fatal(err)
			}
			if got.Status.Phase != TenantPhaseDegraded {
				t.Errorf("phase = %q, want Degraded", got.Status.Phase)
			}
			cond := findCondition(got.Status.Conditions, ConditionNamespaceReady)
			if cond == nil || cond.Status != metav1.ConditionFalse || cond.Reason != "NamespaceConflict" {
				t.Errorf("NamespaceReady = %+v", cond)
			}
			// A refused tenant never touches the namespace.
			if err := c.Get(ctx, client.ObjectKey{Name: got.Spec.Namespace}, &corev1.Namespace{}); err == nil {
				t.Errorf("namespace %q was created", got.Spec.Namespace)
			}
		})
	}

	cm := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: systemNamespace, Name: tenantsConfigMapName}, cm); err != nil {
		t.Fatalf("a refused tenant still syncs the registry: %v", err)
	}
	var reg registryFile
	if err := sigsyaml.Unmarshal([]byte(cm.Data[tenantsConfigMapKey]), &reg); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, e := range reg.Tenants {
		listed[e.ID] = true
	}
	for _, id := range []string{"acme", "beta", "sys"} {
		if !listed[id] {
			t.Errorf("registry has no entry for %s", id)
		}
	}
}

func findCondition(conds []metav1.Condition, condType string) *metav1.Condition {
	for i := range conds {
		if conds[i].Type == condType {
			return &conds[i]
		}
	}
	return nil
}

func TestServedTenants(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	owner := tenantAt("acme", "shared", t0)
	refused := tenantAt("beta", "shared", t0.Add(time.Hour))
	suspended := tenantAt("gamma", "", t0)
	suspended.Spec.Active = false
	got := servedTenants([]KoraTenant{refused, owner, suspended})
	if len(got) != 1 || got[0].Name != "acme" {
		t.Errorf("servedTenants = %v, want only acme", got)
	}
}

func TestBuildRegistryYAMLNamespace(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	r := &TenantRegistry{}
	out, err := r.buildRegistryYAML([]KoraTenant{tenantAt("acme", "acme-prod", t0), tenantAt("beta", "", t0.Add(time.Hour))})
	if err != nil {
		t.Fatal(err)
	}
	var reg registryFile
	if err := sigsyaml.Unmarshal([]byte(out), &reg); err != nil {
		t.Fatal(err)
	}
	if len(reg.Tenants) != 2 || reg.Tenants[0].Namespace != "acme-prod" || reg.Tenants[1].Namespace != "kora-tenant-beta" {
		t.Errorf("registry namespaces = %+v", reg.Tenants)
	}
}

// A tenant refused for a namespace conflict stays in the registry but is marked,
// so the owner of the namespace still resolves.
func TestRegistryMarksRefusedTenantAndOwnerResolves(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	owner := tenantAt("acme", "shared", t0)
	refused := tenantAt("beta", "shared", t0.Add(time.Hour))
	out, err := (&TenantRegistry{}).buildRegistryYAML([]KoraTenant{owner, refused})
	if err != nil {
		t.Fatal(err)
	}
	var reg registryFile
	if err := sigsyaml.Unmarshal([]byte(out), &reg); err != nil {
		t.Fatal(err)
	}
	if len(reg.Tenants) != 2 || reg.Tenants[0].NamespaceRefused || !reg.Tenants[1].NamespaceRefused {
		t.Fatalf("registry = %+v", reg.Tenants)
	}
	path := filepath.Join(t.TempDir(), "tenants.yaml")
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := declarative.NewRegistry(path).TenantForNamespace("shared"); !ok || got != "acme" {
		t.Errorf("TenantForNamespace(shared) = %q, %v; want acme", got, ok)
	}
}

func TestRegistryLeavesOutAnInvalidPlacement(t *testing.T) {
	t0 := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	bad := tenantAt("acme", "", t0)
	bad.Spec.Placement = &declarative.Placement{NodeSelector: map[string]string{"bad key": "a"}}
	good := tenantAt("beta", "", t0.Add(time.Hour))
	good.Spec.Placement = &declarative.Placement{NodeSelector: map[string]string{"topology.kubernetes.io/zone": "a"}}

	out, err := (&TenantRegistry{}).buildRegistryYAML([]KoraTenant{bad, good})
	if err != nil {
		t.Fatal(err)
	}
	var reg registryFile
	if err := sigsyaml.Unmarshal([]byte(out), &reg); err != nil {
		t.Fatal(err)
	}
	if reg.Tenants[0].Placement != nil {
		t.Errorf("invalid placement kept: %+v", reg.Tenants[0].Placement)
	}
	if reg.Tenants[1].Placement == nil {
		t.Error("valid placement dropped")
	}
}

func TestPlacementRefusal(t *testing.T) {
	thirty := int64(30)
	for name, tc := range map[string]struct {
		p    *declarative.Placement
		want bool
	}{
		"unset":                {nil, false},
		"valid":                {&declarative.Placement{NodeSelector: map[string]string{"kora.io/pool": "dedicated-1", "disk": ""}}, false},
		"key with space":       {&declarative.Placement{NodeSelector: map[string]string{"bad key": "a"}}, true},
		"key with two slashes": {&declarative.Placement{NodeSelector: map[string]string{"a/b/c": "a"}}, true},
		"value with space":     {&declarative.Placement{NodeSelector: map[string]string{"pool": "a b"}}, true},
		"valid tolerations": {&declarative.Placement{Tolerations: []corev1.Toleration{
			{Key: "pool", Operator: corev1.TolerationOpEqual, Value: "a", Effect: corev1.TaintEffectNoSchedule},
			{Key: "pool", Operator: corev1.TolerationOpExists},
			{Key: "pool", Effect: corev1.TaintEffectNoExecute, TolerationSeconds: &thirty},
		}}, false},
		"invalid key":            {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "bad key", Operator: corev1.TolerationOpExists}}}, true},
		"empty key with exists":  {&declarative.Placement{Tolerations: []corev1.Toleration{{Operator: corev1.TolerationOpExists}}}, true},
		"empty key with equal":   {&declarative.Placement{Tolerations: []corev1.Toleration{{Operator: corev1.TolerationOpEqual, Value: "a"}}}, true},
		"value with spaces":      {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Operator: corev1.TolerationOpEqual, Value: "a b"}}}, true},
		"value with default op":  {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Value: "a b"}}}, true},
		"value too long":         {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Operator: corev1.TolerationOpEqual, Value: strings.Repeat("a", 64)}}}, true},
		"empty value with equal": {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Operator: corev1.TolerationOpEqual}}}, false},
		"unknown operator":       {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Operator: "Foo"}}}, true},
		"unknown effect":         {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Effect: "Never"}}}, true},
		"exists with value":      {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Operator: corev1.TolerationOpExists, Value: "a"}}}, true},
		"seconds without noexec": {&declarative.Placement{Tolerations: []corev1.Toleration{{Key: "pool", Effect: corev1.TaintEffectNoSchedule, TolerationSeconds: &thirty}}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := placementRefusal(tc.p) != ""; got != tc.want {
				t.Errorf("refused = %v, want %v", got, tc.want)
			}
		})
	}
}
