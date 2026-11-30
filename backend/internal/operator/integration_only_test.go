package operator

import (
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

const standaloneNS = "kora-tenant-acme"

func hookSecret() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: standaloneNS, Name: "hook", Labels: map[string]string{TriggerSourceSecretLabel: "true"}},
		Data:       map[string][]byte{"secret": []byte("s3cret")},
	}
}

func sourceOf(name, provider string) *dv1.TriggerSource {
	return &dv1.TriggerSource{
		ObjectMeta: meta0(standaloneNS, name, 0),
		Spec:       dv1.TriggerSourceSpec{Provider: provider, Enabled: true, SigningSecretRef: dv1.SecretKeyRef{Name: "hook", Key: "secret"}},
	}
}

// A GitHub or Slack TriggerSource that existed before the admission policy is
// refused with what to declare, and the row it projected is removed.
func TestStandaloneGitHubAndSlackSourcesAreRefused(t *testing.T) {
	for _, provider := range []string{"github", "slack"} {
		t.Run(provider, func(t *testing.T) {
			src := sourceOf("old-"+provider, provider)
			h := newHarness(t, src, hookSecret())
			triggers := h.clients["triggers"]
			triggers.declared["acme"] = []declarative.Declared{{Name: src.Name, UID: string(src.UID)}}

			h.reconcile(t, declarative.KindTriggerSources, src)

			c := declaredCondition(t, src, condAccepted)
			want := "Declare an Integration with spec.provider " + provider + "."
			if c.Status != metav1.ConditionFalse || c.Reason != reasonInvalid || !strings.Contains(c.Message, want) {
				t.Errorf("Accepted = %+v, want False, Invalid and %q", c, want)
			}
			if len(triggers.applied) != 0 {
				t.Errorf("applied %+v, want nothing sent to the triggers service", triggers.applied)
			}
			if !slices.Equal(triggers.deleted, []string{"acme/" + src.Name}) {
				t.Errorf("deleted = %v, want the source's projected row", triggers.deleted)
			}
		})
	}
}

// Alertmanager and generic webhook sources stay plain TriggerSources.
func TestStandaloneAlertmanagerAndGenericSourcesAreProjected(t *testing.T) {
	generic := sourceOf("tracker", "generic")
	generic.Spec.Config = &runtime.RawExtension{Raw: []byte(`{"verification":{"method":"bearer"}}`)}
	for _, src := range []*dv1.TriggerSource{sourceOf("alerts", "alertmanager"), generic} {
		t.Run(src.Spec.Provider, func(t *testing.T) {
			h := newHarness(t, src, hookSecret())
			triggers := h.clients["triggers"]
			triggers.declared["acme"] = []declarative.Declared{{Name: src.Name, UID: string(src.UID)}}

			h.reconcile(t, declarative.KindTriggerSources, src)

			if item := triggers.last(t); item.Name != src.Name {
				t.Errorf("applied %q, want %q", item.Name, src.Name)
			}
			if c := declaredCondition(t, src, condAccepted); c.Status != metav1.ConditionTrue {
				t.Errorf("Accepted = %+v, want True", c)
			}
			if len(triggers.deleted) != 0 {
				t.Errorf("deleted = %v, want nothing", triggers.deleted)
			}
		})
	}
}

// The sweep keeps the row of a source an Integration projects and drops the
// row of a standalone source of the same provider.
func TestSweepDropsOnlyTheStandaloneSourceRow(t *testing.T) {
	integ := acceptedIntegration()
	exampleTenant := tenantAt("example", "", t0)
	projected := projectedSource(integ)
	projected.UID = "uid-projected"
	standalone := sourceOf("old-github", "github")
	standalone.Namespace = integ.Namespace
	h := newHarness(t, &exampleTenant, integ, projected, standalone)
	triggers := h.clients["triggers"]
	triggers.declared["example"] = []declarative.Declared{
		{Name: projected.Name, UID: string(projected.UID)},
		{Name: standalone.Name, UID: string(standalone.UID)},
	}

	if _, err := h.recs[declarative.KindTriggerSources].sweepNamespace(t.Context(), integ.Namespace); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if !slices.Equal(triggers.deleted, []string{"example/old-github"}) {
		t.Errorf("deleted = %v, want only the standalone source", triggers.deleted)
	}
}
