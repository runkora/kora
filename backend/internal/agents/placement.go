package agents

import (
	"slices"

	corev1 "k8s.io/api/core/v1"

	"github.com/runkora/kora/backend/internal/platform/declarative"
)

// tenantLabel names the tenant on the pool Deployment and on every agent object.
const tenantLabel = "runkora.io/tenant"

// tenantPlacements is what the provisioner reads from the kora-tenants registry:
// the placement a tenant declares on its KoraTenant.
type tenantPlacements interface {
	TenantPlacement(tenantID string) (declarative.Placement, bool)
}

// SetTenantPlacements installs the source of per-tenant placement. Without it
// every tenant keeps the install-wide placement and pool size.
func (p *K8sProvisioner) SetTenantPlacements(src tenantPlacements) { p.placements = src }

// placementOverlay is a tenant's placement as it applies to one pod spec.
type placementOverlay struct {
	declarative.Placement
}

// tenantPlacement returns the tenant's placement. A tenant with none, or a
// provisioner without a source, gets the zero value, which changes nothing.
func (p *K8sProvisioner) tenantPlacement(tenantID string) placementOverlay {
	if p.placements == nil || tenantID == "" {
		return placementOverlay{}
	}
	placement, _ := p.placements.TenantPlacement(tenantID)
	return placementOverlay{placement}
}

// selectsNodes reports whether the tenant declares a node selector.
func (o placementOverlay) selectsNodes() bool { return len(o.NodeSelector) > 0 }

// applyToPodSpec lays the tenant's node selector and tolerations over the pod
// spec. It runs after the agents.workloads values and before the manifest
// patches, so the tenant wins on a selector key both set and a patch still
// wins over the tenant. The session-manager pod template takes it, and so does
// the sandbox pod over a ReadWriteMany workspace, so a tenant placement never
// separates a sandbox from its session-manager on storage that cannot cross
// nodes (docs/adr/2026-09-16-first-class-workload-placement.md). A spec for a
// tenant with no placement is left as it was.
func (o placementOverlay) applyToPodSpec(spec *corev1.PodSpec) {
	spec.NodeSelector = o.NodeSelectorOver(spec.NodeSelector)
	o.applyTolerations(spec)
}

// applyTolerations lays only the tenant's tolerations over the pod spec. A
// sandbox on a ReadWriteOnce workspace takes this form: it is pinned to the node
// of its session-manager pod, so a node selector from the tenant would add
// nothing while the pod's node matches it and would leave the sandbox
// unschedulable once a placement change moves the selector away from that node.
// The tolerations stay so the sandbox tolerates the taints of the node it is
// pinned to.
func (o placementOverlay) applyTolerations(spec *corev1.PodSpec) {
	if len(o.Tolerations) > 0 {
		spec.Tolerations = o.TolerationsOver(slices.Clone(spec.Tolerations))
	}
}
