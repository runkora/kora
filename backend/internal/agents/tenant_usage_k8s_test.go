package agents

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/runkora/kora/backend/internal/platform/limits"
)

func TestTenantUsageReadsTheStatus(t *testing.T) {
	p, _, dc := ownerRefFixture(t, K8sProvisionerConfig{}, "acme")

	empty, err := p.TenantUsage(t.Context(), "acme")
	if err != nil || len(empty) != 0 {
		t.Fatalf("TenantUsage before any write = %v, %v, want an empty map", empty, err)
	}
	missing, err := p.TenantUsage(t.Context(), "nobody")
	if err != nil || len(missing) != 0 {
		t.Fatalf("TenantUsage of a missing KoraTenant = %v, %v, want an empty map", missing, err)
	}

	updated := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	set := map[string]limits.Usage{limits.Agents: {Used: 3, Limit: 5, Level: 50, UpdatedAt: updated}}
	if err := p.PatchTenantUsage(t.Context(), "acme", set, nil); err != nil {
		t.Fatalf("PatchTenantUsage: %v", err)
	}
	got, err := p.TenantUsage(t.Context(), "acme")
	if err != nil {
		t.Fatalf("TenantUsage: %v", err)
	}
	if u := got[limits.Agents]; u.Used != 3 || u.Limit != 5 || u.Level != 50 || !u.UpdatedAt.Equal(updated) {
		t.Errorf("usage = %+v, want the patched entry", got)
	}

	// The patch went to the status subresource.
	var sawStatus bool
	for _, a := range dc.Actions() {
		if a.GetVerb() == "patch" && a.GetSubresource() == "status" {
			sawStatus = true
		}
	}
	if !sawStatus {
		t.Error("the usage was not patched through the status subresource")
	}
}

func TestPatchTenantUsageMergesAndRemoves(t *testing.T) {
	p, _, _ := ownerRefFixture(t, K8sProvisionerConfig{}, "acme")
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	first := map[string]limits.Usage{
		limits.Agents:   {Used: 1, Limit: 5, UpdatedAt: now},
		limits.Triggers: {Used: 2, Limit: 5, UpdatedAt: now},
		limits.Roles:    {Used: 3, Limit: 5, Level: 50, UpdatedAt: now},
	}
	if err := p.PatchTenantUsage(t.Context(), "acme", first, nil); err != nil {
		t.Fatal(err)
	}

	// An entry in set is replaced, a name in remove goes, and a name in neither stays.
	next := map[string]limits.Usage{limits.Agents: {Used: 4, Limit: 5, Level: 80, UpdatedAt: now.Add(time.Minute)}}
	if err := p.PatchTenantUsage(t.Context(), "acme", next, []string{limits.Triggers}); err != nil {
		t.Fatal(err)
	}
	got, err := p.TenantUsage(t.Context(), "acme")
	if err != nil {
		t.Fatal(err)
	}
	if got[limits.Agents].Used != 4 || got[limits.Agents].Level != 80 {
		t.Errorf("agents = %+v, want the replaced entry", got[limits.Agents])
	}
	if _, ok := got[limits.Triggers]; ok {
		t.Error("the triggers entry survived its removal")
	}
	if got[limits.Roles].Used != 3 {
		t.Errorf("roles = %+v, want the untouched entry", got[limits.Roles])
	}
}

func TestPatchTenantUsageOfAMissingTenantFails(t *testing.T) {
	p, _, _ := ownerRefFixture(t, K8sProvisionerConfig{}, "acme")
	if err := p.PatchTenantUsage(t.Context(), "nobody", map[string]limits.Usage{limits.Agents: {}}, nil); err == nil {
		t.Error("PatchTenantUsage of a missing KoraTenant returned no error")
	}
}

func TestCountLiveSandboxesCountsWhatTheLimitCounts(t *testing.T) {
	p, _ := provisionerWith(
		limitPod("sandbox-a", corev1.PodRunning),
		limitPod("sandbox-b", corev1.PodPending),
		limitPod("sandbox-c", corev1.PodSucceeded),
		limitPod("sandbox-d", corev1.PodFailed),
		terminatingPod("sandbox-e"),
	)
	got, err := p.CountLiveSandboxes(t.Context(), limitNamespace)
	if err != nil || got != 2 {
		t.Errorf("CountLiveSandboxes = %d, %v, want 2: finished and terminating pods do not count", got, err)
	}
	if n, err := p.CountLiveSandboxes(t.Context(), "kora-tenant-other"); err != nil || n != 0 {
		t.Errorf("CountLiveSandboxes of another namespace = %d, %v, want 0", n, err)
	}
}
