package operator

import (
	"fmt"
	"maps"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/claimbinding"
	"github.com/runkora/kora/backend/internal/platform/declarative"
)

// tenantNamespace returns spec.namespace, or kora-tenant-<name> if unset.
func tenantNamespace(t *KoraTenant) string {
	if t.Spec.Namespace != "" {
		return t.Spec.Namespace
	}
	return fmt.Sprintf("kora-tenant-%s", t.Name)
}

// namespaceConflict says why tenant may not use its namespace, or returns "".
// The system namespace is never a tenant's. A namespace two tenants name stays
// with the one created first.
func namespaceConflict(tenant *KoraTenant, tenants []KoraTenant) string {
	ns := tenantNamespace(tenant)
	if ns == systemNamespace {
		return fmt.Sprintf("namespace %q is the system namespace", ns)
	}
	for i := range tenants {
		other := &tenants[i]
		if other.Name != tenant.Name && tenantNamespace(other) == ns && declaredBefore(other, tenant) {
			return fmt.Sprintf("namespace %q belongs to tenant %q", ns, other.Name)
		}
	}
	return ""
}

// declaredBefore orders objects claiming one key: the older keeps it, with
// namespace/name breaking a tie.
func declaredBefore(a, b client.Object) bool {
	ta, tb := a.GetCreationTimestamp(), b.GetCreationTimestamp()
	if !ta.Equal(&tb) {
		return ta.Before(&tb)
	}
	return a.GetNamespace()+"/"+a.GetName() < b.GetNamespace()+"/"+b.GetName()
}

// servedTenants returns the active tenants that hold their namespace. The
// aggregators serve a namespace's resources only to the tenant that owns it.
func servedTenants(tenants []KoraTenant) []KoraTenant {
	out := make([]KoraTenant, 0, len(tenants))
	for i := range tenants {
		if tenants[i].Spec.Active && namespaceConflict(&tenants[i], tenants) == "" {
			out = append(out, tenants[i])
		}
	}
	return out
}

// claimTenant is the routing view of a KoraTenant for the overlap rule.
func claimTenant(t *KoraTenant) claimbinding.Tenant {
	var b *claimbinding.Binding
	if cb := t.Spec.OIDC.ClaimBinding; cb != nil {
		b = &claimbinding.Binding{Claim: cb.Claim, Values: cb.Values}
	}
	return claimbinding.Tenant{
		ID:           t.Name,
		IssuerURL:    t.Spec.OIDC.IssuerURL,
		ClientID:     t.Spec.OIDC.ClientID,
		EmailDomains: t.Spec.OIDC.EmailDomains,
		Binding:      b,
	}
}

// emailDomainConflict says why tenant may not claim its email domains, or
// returns "". Two active tenants may share a domain only when they meet the
// shared-domain rule. The older tenant keeps a contested domain.
func emailDomainConflict(tenant *KoraTenant, tenants []KoraTenant) string {
	mine := claimTenant(tenant)
	for i := range tenants {
		other := &tenants[i]
		if other.Name == tenant.Name || !other.Spec.Active || !declaredBefore(other, tenant) {
			continue
		}
		if d := claimbinding.Overlap(mine, claimTenant(other)); d != "" {
			return fmt.Sprintf("email domain %q belongs to tenant %q, which does not share it through claimBinding", d, other.Name)
		}
	}
	return ""
}

// placementRefusal says why a tenant's placement cannot be applied, or returns
// "". A node selector key or value that is not a valid label, or a toleration
// the API server would not accept, would make it refuse every pool Deployment
// and sandbox pod of the tenant. The registry then leaves the whole placement
// out, tolerations, pool size and warming included, and the tenant keeps the
// install-wide one. The CRD bounds sizes and requires a toleration key; the
// label syntax and the toleration enums need a check here.
func placementRefusal(p *declarative.Placement) string {
	if p == nil {
		return ""
	}
	for _, k := range slices.Sorted(maps.Keys(p.NodeSelector)) {
		if errs := validation.IsQualifiedName(k); len(errs) > 0 {
			return fmt.Sprintf("nodeSelector key %q is not a valid label key: %s", k, errs[0])
		}
		if errs := validation.IsValidLabelValue(p.NodeSelector[k]); len(errs) > 0 {
			return fmt.Sprintf("nodeSelector value %q of key %q is not a valid label value: %s", p.NodeSelector[k], k, errs[0])
		}
	}
	for i := range p.Tolerations {
		if msg := tolerationRefusal(&p.Tolerations[i]); msg != "" {
			return fmt.Sprintf("toleration %d: %s", i, msg)
		}
	}
	return ""
}

// tolerationRefusal applies the pod validation rules to one toleration: the
// operator and effect come from fixed sets, an empty key needs Exists, an Equal
// value is a valid label value, Exists takes no value, and tolerationSeconds
// only goes with NoExecute.
func tolerationRefusal(t *corev1.Toleration) string {
	switch t.Operator {
	case "", corev1.TolerationOpEqual:
		if t.Key == "" {
			return "an empty key needs operator Exists"
		}
		if errs := validation.IsValidLabelValue(t.Value); len(errs) > 0 {
			return fmt.Sprintf("value %q is not a valid label value: %s", t.Value, errs[0])
		}
	case corev1.TolerationOpExists:
		if t.Value != "" {
			return "operator Exists takes no value"
		}
	default:
		return fmt.Sprintf("operator %q is not Equal or Exists", t.Operator)
	}
	switch t.Effect {
	case "", corev1.TaintEffectNoSchedule, corev1.TaintEffectPreferNoSchedule, corev1.TaintEffectNoExecute:
	default:
		return fmt.Sprintf("effect %q is not NoSchedule, PreferNoSchedule or NoExecute", t.Effect)
	}
	if t.Key != "" {
		if errs := validation.IsQualifiedName(t.Key); len(errs) > 0 {
			return fmt.Sprintf("key %q is not a valid label key: %s", t.Key, errs[0])
		}
	}
	if t.TolerationSeconds != nil && t.Effect != corev1.TaintEffectNoExecute {
		return "tolerationSeconds needs effect NoExecute"
	}
	return ""
}
