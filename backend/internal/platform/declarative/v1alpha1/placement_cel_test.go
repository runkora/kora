package v1alpha1

import (
	"strings"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel/model"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"k8s.io/apiserver/pkg/cel/environment"
)

const tenantCRDFile = "generated/runkora.io_koratenants.yaml"

// staticCostLimit is the API server's per-rule limit on the estimated cost of
// a CEL rule, in the apiextensions validation package. The package itself
// cannot be imported here: it pulls in modules this one does not take on.
const staticCostLimit = 10_000_000

// TestKoraTenantRulesStayUnderTheCostLimit compiles each placement rule the
// way the API server does and compares the worst-case cost with its limit. An
// unbounded selector or toleration list would exceed it and the API server
// would refuse the CRD.
func TestKoraTenantRulesStayUnderTheCostLimit(t *testing.T) {
	s, _ := structural(t, tenantCRDFile)
	placement := s.Properties["spec"].Properties["placement"]
	for name, prop := range map[string]*structuralschema.Structural{
		"nodeSelector": ptr(placement.Properties["nodeSelector"]),
		"tolerations":  ptr(placement.Properties["tolerations"]),
	} {
		results, err := cel.Compile(prop, model.SchemaDeclType(prop, false), celconfig.PerCallLimit,
			environment.MustBaseEnvSet(environment.DefaultCompatibilityVersion()), cel.NewExpressionsEnvLoader())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(results) == 0 {
			t.Fatalf("%s: no rules compiled", name)
		}
		for _, r := range results {
			if r.Error != nil {
				t.Fatalf("%s: %v", name, r.Error)
			}
			if cost := r.MaxCost; cost > staticCostLimit {
				t.Errorf("%s: rule cost %d is over the limit %d", name, cost, staticCostLimit)
			}
		}
	}
}

func ptr[T any](v T) *T { return &v }

// TestKoraTenantPlacementRules runs the placement rules against objects: a
// selector or toleration the API server would refuse at pod creation is
// refused when the tenant is applied.
func TestKoraTenantPlacementRules(t *testing.T) {
	s, all := structural(t, tenantCRDFile)
	byMessage := map[string]apiextensionsv1.ValidationRule{}
	for _, r := range all {
		byMessage[r.Message] = r
	}
	const (
		selectorMsg = "nodeSelector keys must be 1 to 317 characters and values at most 63."
		keyMsg      = "every toleration must set a key."
	)
	for _, c := range []struct {
		name, placement, refusal string
	}{
		{"valid selector", `{nodeSelector: {kora.io/pool: dedicated-1, disk: ""}}`, ""},
		{"empty key", `{nodeSelector: {"": a}}`, selectorMsg},
		{"key over 317 characters", `{nodeSelector: {"` + strings.Repeat("a", 318) + `": a}}`, selectorMsg},
		{"value over 63 characters", `{nodeSelector: {pool: "` + strings.Repeat("a", 64) + `"}}`, selectorMsg},
		{"toleration with a key", `{tolerations: [{key: dedicated, operator: Equal, value: x, effect: NoSchedule}]}`, ""},
		{"toleration with no operator", `{tolerations: [{key: dedicated, value: x}]}`, ""},
		{"exists with a key", `{tolerations: [{key: dedicated, operator: Exists}]}`, ""},
		{"exists with no key", `{tolerations: [{operator: Exists}]}`, keyMsg},
		{"equal with no key", `{tolerations: [{operator: Equal, value: x}]}`, keyMsg},
		{"empty key", `{tolerations: [{key: "", operator: Exists}]}`, keyMsg},
	} {
		t.Run(c.name, func(t *testing.T) {
			obj := `{metadata: {name: t}, spec: {placement: ` + c.placement + `}}`
			for msg, rule := range byMessage {
				if want := msg == c.refusal; refusedBy(t, s, rule, obj, "") != want {
					t.Errorf("rule %q refused=%v, want %v", msg, !want, want)
				}
			}
		})
	}
}

func TestKoraTenantPoolSizeHasAMaximum(t *testing.T) {
	s, _ := structural(t, tenantCRDFile)
	p := s.Properties["spec"].Properties["placement"].Properties["poolSize"]
	if p.ValueValidation == nil || p.ValueValidation.Maximum == nil || *p.ValueValidation.Maximum != 1000 {
		t.Fatalf("poolSize has no maximum of 1000: %+v", p.ValueValidation)
	}
}
