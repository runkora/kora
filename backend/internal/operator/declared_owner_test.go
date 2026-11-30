package operator

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

// acceptedIntegration is the GitHub Integration after its reconciler accepted
// it and recorded the source it projects.
func acceptedIntegration() *Integration {
	integ := githubIntegration()
	integ.Status.Children.TriggerSource = integ.Name
	integ.Status.Conditions = []metav1.Condition{condTrue(reasonAccepted, "")}
	integ.Status.Conditions[0].Type = condAccepted
	return integ
}

// ownedBy returns a controller reference to the Integration, as a projected child carries and as anyone can copy.
func ownedBy(integ *Integration) []metav1.OwnerReference {
	yes := true
	return []metav1.OwnerReference{{APIVersion: GroupVersion.String(), Kind: "Integration", Name: integ.Name, UID: integ.UID, Controller: &yes}}
}

// projectedSource is the TriggerSource the GitHub Integration projects.
func projectedSource(integ *Integration) *dv1.TriggerSource {
	return &dv1.TriggerSource{
		ObjectMeta: metav1.ObjectMeta{Namespace: integ.Namespace, Name: integ.Name, OwnerReferences: ownedBy(integ), Labels: map[string]string{IntegrationLabel: integ.Name}},
		Spec: dv1.TriggerSourceSpec{
			Provider: "github", Enabled: true,
			SigningSecretRef: dv1.SecretKeyRef{Name: "github-example-org", Key: "webhook-secret"},
		},
	}
}

// A source belongs to an integration only on the Integration's own evidence.
// A copied owner reference or label on a hand-written source maps nothing, and
// the mapping ends with the Integration's acceptance, its UID or its projection.
func TestOwningIntegration(t *testing.T) {
	cases := map[string]struct {
		integration func(*Integration) *Integration // nil leaves the accepted Integration as it is
		source      func(*dv1.TriggerSource)
		want        string
	}{
		"the projected source": {want: "github-example-org"},
		"a hand-written generic source with a copied reference": {source: func(ts *dv1.TriggerSource) {
			ts.Name = "evil"
			ts.Spec = dv1.TriggerSourceSpec{Provider: "generic", Enabled: true, SigningSecretRef: dv1.SecretKeyRef{Name: "mine", Key: "secret"}}
		}},
		"a hand-written copy of the spec under another name": {source: func(ts *dv1.TriggerSource) { ts.Name = "evil" }},
		"the projected source with another signing secret": {source: func(ts *dv1.TriggerSource) {
			ts.Spec.SigningSecretRef = dv1.SecretKeyRef{Name: "mine", Key: "secret"}
		}},
		"the projected source with another provider": {source: func(ts *dv1.TriggerSource) { ts.Spec.Provider = "generic" }},
		"a label and no reference":                   {source: func(ts *dv1.TriggerSource) { ts.OwnerReferences = nil }},
		"a reference that is not the controller":     {source: func(ts *dv1.TriggerSource) { ts.OwnerReferences[0].Controller = nil }},
		"the Integration is deleted":                 {integration: func(*Integration) *Integration { return nil }},
		"the Integration is no longer accepted": {integration: func(i *Integration) *Integration {
			i.Status.Conditions[0].Status = metav1.ConditionFalse
			return i
		}},
		"the Integration was created again under the name": {integration: func(i *Integration) *Integration {
			i.UID = types.UID("a-new-uid")
			return i
		}},
		"the Integration lists no source": {integration: func(i *Integration) *Integration {
			i.Status.Children.TriggerSource = ""
			return i
		}},
		"the Integration is no longer valid": {integration: func(i *Integration) *Integration {
			i.Spec.GitHub = nil
			return i
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			integ := acceptedIntegration()
			ts := projectedSource(integ)
			if tc.source != nil {
				tc.source(ts)
			}
			objs := []client.Object{ts}
			if tc.integration == nil {
				objs = append(objs, integ)
			} else if changed := tc.integration(integ); changed != nil {
				objs = append(objs, changed)
			}
			h := newHarness(t, objs...)
			got, err := h.recs[declarative.KindTriggerSources].owningIntegration(context.Background(), ts)
			if err != nil || got != tc.want {
				t.Errorf("owningIntegration = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// The mapping reaches the owning service with the applied item.
func TestTriggerSourceApplyCarriesItsIntegration(t *testing.T) {
	integ := acceptedIntegration()
	ts := projectedSource(integ)
	ts.Generation = 1
	evil := projectedSource(integ)
	evil.Name, evil.Generation = "evil", 1
	exampleTenant := tenantAt("example", "", t0)
	h := newHarness(t, &exampleTenant, integ, ts, evil, githubSecret())

	h.reconcile(t, declarative.KindTriggerSources, ts)
	if item := h.clients["triggers"].last(t); item.Name != integ.Name || item.Integration != integ.Name {
		t.Errorf("projected source applied as %q with integration %q", item.Name, item.Integration)
	}
	h.reconcile(t, declarative.KindTriggerSources, evil)
	if item := h.clients["triggers"].last(t); item.Name != "evil" || item.Integration != "" {
		t.Errorf("hand-written source applied as %q with integration %q, want none", item.Name, item.Integration)
	}
}
