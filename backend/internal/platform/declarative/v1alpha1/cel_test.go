package v1alpha1

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"k8s.io/apiextensions-apiserver/pkg/apis/apiextensions"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	structuralschema "k8s.io/apiextensions-apiserver/pkg/apiserver/schema"
	"k8s.io/apiextensions-apiserver/pkg/apiserver/schema/cel"
	"k8s.io/apimachinery/pkg/util/validation/field"
	celconfig "k8s.io/apiserver/pkg/apis/cel"
	"sigs.k8s.io/yaml"
)

// celCase is one accepted and one rejected object for a rule. old, when set,
// is the previous object a transition rule compares against.
type celCase struct {
	accept, reject, old string
}

// dnsLabel is the name rule on every kind but Agent.
const dnsLabel = "self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 63"

var dnsLabelCase = celCase{accept: `{metadata: {name: go-build}}`, reject: `{metadata: {name: go.build}}`}

// celCases holds a case for every x-kubernetes-validations rule, keyed by CRD
// file and rule. TestEveryCELRuleHasACase fails on a rule without one.
var celCases = map[string]map[string]celCase{
	"generated/runkora.io_virtualmodels.yaml":  {dnsLabel: dnsLabelCase},
	"generated/runkora.io_environments.yaml":   {dnsLabel: dnsLabelCase},
	"generated/runkora.io_triggersources.yaml": {dnsLabel: dnsLabelCase},
	"generated/runkora.io_policyroles.yaml":    {dnsLabel: dnsLabelCase},
	"generated/runkora.io_skillbundles.yaml":   {dnsLabel: dnsLabelCase},
	"generated/runkora.io_graders.yaml": {
		dnsLabel: dnsLabelCase,
		"!has(self.minPassRate) || int(self.minPassRate.substring(0, size(self.minPassRate) - 1)) <= 100": {
			accept: `{metadata: {name: g}, spec: {minPassRate: 100%}}`,
			reject: `{metadata: {name: g}, spec: {minPassRate: 101%}}`,
		},
		"self.fail < self.pass": {
			accept: `{metadata: {name: g}, spec: {threshold: {pass: 0.7, fail: 0.3}, questions: [{threshold: {pass: 0.9, fail: 0.1}}]}}`,
			reject: `{metadata: {name: g}, spec: {threshold: {pass: 0.7, fail: 0.3}, questions: [{threshold: {pass: 0.5, fail: 0.5}}]}}`,
		},
		"has(self.expect) == (self.type == 'boolean')": {
			accept: `{metadata: {name: g}, spec: {questions: [{type: boolean, expect: false}]}}`,
			reject: `{metadata: {name: g}, spec: {questions: [{type: scale, expect: true}]}}`,
		},
		"has(self.options) == (self.type == 'choice')": {
			accept: `{metadata: {name: g}, spec: {questions: [{type: choice, options: [{name: a, description: A}]}]}}`,
			reject: `{metadata: {name: g}, spec: {questions: [{type: boolean, expect: true, options: [{name: a, description: A}]}]}}`,
		},
		"has(self.levels) == (self.type == 'scale')": {
			accept: `{metadata: {name: g}, spec: {questions: [{type: scale, levels: [{name: a, description: A}, {name: b, description: B}]}]}}`,
			reject: `{metadata: {name: g}, spec: {questions: [{type: choice, levels: [{name: a, description: A}, {name: b, description: B}]}]}}`,
		},
		"has(self.accept) == (self.type != 'boolean')": {
			accept: `{metadata: {name: g}, spec: {questions: [{type: choice, accept: [a]}]}}`,
			reject: `{metadata: {name: g}, spec: {questions: [{type: boolean, expect: true, accept: [a]}]}}`,
		},
		"self.type != 'boolean' || !has(self.skipOn)": {
			accept: `{metadata: {name: g}, spec: {questions: [{type: scale, skipOn: [a]}]}}`,
			reject: `{metadata: {name: g}, spec: {questions: [{type: boolean, expect: true, skipOn: [a]}]}}`,
		},
		"!has(self.levels) || (size(self.levels) >= 2 && size(self.levels) <= 10)": {
			accept: `{metadata: {name: g}, spec: {questions: [{type: scale, levels: [{name: a, description: A}, {name: b, description: B}]}]}}`,
			reject: `{metadata: {name: g}, spec: {questions: [{type: scale, levels: [{name: a, description: A}]}]}}`,
		},
	},
	"generated/runkora.io_agents.yaml": {
		"self.metadata.name.matches('^[a-z]([-a-z0-9]*[a-z0-9])?$') && size(self.metadata.name) <= 52": {
			accept: `{metadata: {name: code-reviewer}}`,
			reject: `{metadata: {name: 1-reviewer}}`,
		},
		"!(self.metadata.name in ['delegated', 'autonomous', 'session-manager-pool'])": {
			accept: `{metadata: {name: reviewer}}`,
			reject: `{metadata: {name: session-manager-pool}}`,
		},
		"self == oldSelf": {
			accept: `{metadata: {name: a}, spec: {identityMode: delegated}}`,
			reject: `{metadata: {name: a}, spec: {identityMode: autonomous}}`,
			old:    `{metadata: {name: a}, spec: {identityMode: delegated}}`,
		},
	},
	"generated/runkora.io_triggers.yaml": {
		dnsLabel: dnsLabelCase,
		"has(self.agent) != has(self.routing)": {
			accept: `{metadata: {name: t}, spec: {kind: manual, agent: a}}`,
			reject: `{metadata: {name: t}, spec: {kind: manual}}`,
		},
		"self.kind != 'webhook' || ((has(self.source) || has(self.integration)) && has(self.eventType))": {
			accept: `{metadata: {name: t}, spec: {kind: webhook, agent: a, integration: i, eventType: e}}`,
			reject: `{metadata: {name: t}, spec: {kind: webhook, agent: a, eventType: e}}`,
		},
		"!(has(self.source) && has(self.integration))": {
			accept: `{metadata: {name: t}, spec: {kind: webhook, agent: a, source: s, eventType: e}}`,
			reject: `{metadata: {name: t}, spec: {kind: webhook, agent: a, source: s, integration: i, eventType: e}}`,
		},
		"self.kind != 'scheduled' || has(self.schedule)": {
			accept: `{metadata: {name: t}, spec: {kind: scheduled, agent: a, schedule: {cronExpression: '0 9 * * 1'}}}`,
			reject: `{metadata: {name: t}, spec: {kind: scheduled, agent: a}}`,
		},
		"self.kind != 'event' || has(self.eventType)": {
			accept: `{metadata: {name: t}, spec: {kind: event, agent: a, eventType: e}}`,
			reject: `{metadata: {name: t}, spec: {kind: event, agent: a}}`,
		},
		"self.kind == 'webhook' || !(has(self.source) || has(self.integration) || has(self.senderRestriction))": {
			accept: `{metadata: {name: t}, spec: {kind: event, agent: a, eventType: e}}`,
			reject: `{metadata: {name: t}, spec: {kind: event, agent: a, eventType: e, integration: i}}`,
		},
		"self.kind in ['webhook', 'event'] || !(has(self.eventType) || has(self.match) || has(self.matchContains) || has(self.coalesce) || has(self.routing))": {
			accept: `{metadata: {name: t}, spec: {kind: event, agent: a, eventType: e, match: {koraagent: [a]}}}`,
			reject: `{metadata: {name: t}, spec: {kind: manual, agent: a, eventType: e}}`,
		},
		"self.kind == 'event' || !has(self.ignoreOwnRuns)": {
			accept: `{metadata: {name: t}, spec: {kind: event, agent: a, eventType: e, ignoreOwnRuns: false}}`,
			reject: `{metadata: {name: t}, spec: {kind: manual, agent: a, ignoreOwnRuns: false}}`,
		},
		"self.kind == 'scheduled' || !has(self.schedule)": {
			accept: `{metadata: {name: t}, spec: {kind: manual, agent: a}}`,
			reject: `{metadata: {name: t}, spec: {kind: manual, agent: a, schedule: {cronExpression: '0 9 * * 1'}}}`,
		},
		"self.kind == 'manual' || !has(self.manual)": {
			accept: `{metadata: {name: t}, spec: {kind: manual, agent: a, manual: {}}}`,
			reject: `{metadata: {name: t}, spec: {kind: scheduled, agent: a, schedule: {cronExpression: '0 9 * * 1'}, manual: {}}}`,
		},
	},
}

// structural loads a generated CRD's schema as the API server does.
func structural(t *testing.T, file string) (*structuralschema.Structural, []apiextensionsv1.ValidationRule) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../../../../../charts/kora-crds", file))
	if err != nil {
		t.Fatal(err)
	}
	var crd apiextensionsv1.CustomResourceDefinition
	if err := yaml.Unmarshal(raw, &crd); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	v1 := crd.Spec.Versions[0].Schema.OpenAPIV3Schema
	var internal apiextensions.JSONSchemaProps
	if err := apiextensionsv1.Convert_v1_JSONSchemaProps_To_apiextensions_JSONSchemaProps(v1, &internal, nil); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	s, err := structuralschema.NewStructural(&internal)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return s, rules(v1)
}

// rules collects every x-kubernetes-validations rule in a schema.
func rules(s *apiextensionsv1.JSONSchemaProps) []apiextensionsv1.ValidationRule {
	if s == nil {
		return nil
	}
	out := append([]apiextensionsv1.ValidationRule(nil), s.XValidations...)
	for _, p := range s.Properties {
		out = append(out, rules(&p)...)
	}
	if s.Items != nil {
		out = append(out, rules(s.Items.Schema)...)
	}
	if s.AdditionalProperties != nil {
		out = append(out, rules(s.AdditionalProperties.Schema)...)
	}
	return out
}

func decode(t *testing.T, doc string) any {
	t.Helper()
	if doc == "" {
		return nil
	}
	var v map[string]any
	if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("%s: %v", doc, err)
	}
	return v
}

// refusedBy reports whether the CEL validator refuses obj with the rule's message.
func refusedBy(t *testing.T, s *structuralschema.Structural, rule apiextensionsv1.ValidationRule, obj, old string) bool {
	t.Helper()
	errs, _ := cel.NewValidator(s, true, celconfig.PerCallLimit).
		Validate(context.Background(), field.NewPath("root"), s, decode(t, obj), decode(t, old), celconfig.RuntimeCELCostBudget)
	for _, e := range errs {
		if e.Type == field.ErrorTypeInternal {
			t.Fatalf("rule %q: %v", rule.Rule, e)
		}
		if strings.Contains(e.Error(), rule.Message) {
			return true
		}
	}
	return false
}

func TestCELRules(t *testing.T) {
	for file, cases := range celCases {
		s, all := structural(t, file)
		for _, rule := range all {
			tc, ok := cases[rule.Rule]
			if !ok {
				continue
			}
			t.Run(fmt.Sprintf("%s/%s", filepath.Base(file), rule.Message), func(t *testing.T) {
				if refusedBy(t, s, rule, tc.accept, tc.old) {
					t.Errorf("accepted case refused: %s", tc.accept)
				}
				if !refusedBy(t, s, rule, tc.reject, tc.old) {
					t.Errorf("rejected case accepted: %s", tc.reject)
				}
			})
		}
	}
}

// TestEveryCELRuleHasACase keeps a new rule from shipping untested.
func TestEveryCELRuleHasACase(t *testing.T) {
	for _, k := range kinds {
		_, all := structural(t, k.file)
		for _, rule := range all {
			if _, ok := celCases[k.file][rule.Rule]; !ok {
				t.Errorf("%s: rule %q has no case in celCases", k.file, rule.Rule)
			}
			// The cases match refusals by message.
			if rule.Message == "" {
				t.Errorf("%s: rule %q has no message", k.file, rule.Rule)
			}
		}
	}
}

// TestConnectionBaseHostRules covers the kubernetes baseHost rules, which need
// more than one accepted and rejected object each.
func TestConnectionBaseHostRules(t *testing.T) {
	const file = "generated/runkora.io_connections.yaml"
	const (
		missing = "kubernetes connections require a non-empty baseHost."
		ipLit   = "kubernetes connections must use a DNS hostname as baseHost"
	)
	s, all := structural(t, file)
	msgs := map[string]apiextensionsv1.ValidationRule{}
	for _, r := range all {
		msgs[r.Message] = r
	}
	for _, c := range []struct {
		name, obj, refusal string
	}{
		{"absent", `{metadata: {name: c}, spec: {adapter: kubernetes}}`, missing},
		{"empty", `{metadata: {name: c}, spec: {adapter: kubernetes, baseHost: ""}}`, missing},
		{"ip literal", `{metadata: {name: c}, spec: {adapter: kubernetes, baseHost: 10.0.0.1}}`, ipLit},
		{"dns name", `{metadata: {name: c}, spec: {adapter: kubernetes, baseHost: api.example.com}}`, ""},
		{"other adapter without baseHost", `{metadata: {name: c}, spec: {adapter: github_app}}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			for msg, rule := range msgs {
				want := c.refusal != "" && strings.HasPrefix(msg, c.refusal)
				if got := refusedBy(t, s, rule, c.obj, ""); got != want {
					t.Errorf("rule %q refused=%v, want %v", msg, got, want)
				}
			}
		})
	}
}

// TestConnectionAPIKeyRules covers the apikey baseHost rule and the schema's
// secretRef requirement. config.placeholderEnv is validated in the Connection
// webhook, because CEL cannot read the undeclared config fields.
func TestConnectionAPIKeyRules(t *testing.T) {
	const file = "generated/runkora.io_connections.yaml"
	const (
		missing = "apikey connections require a non-empty baseHost."
		ipLit   = "apikey connections must use a DNS hostname as baseHost"
	)
	s, all := structural(t, file)
	msgs := map[string]apiextensionsv1.ValidationRule{}
	for _, r := range all {
		msgs[r.Message] = r
	}
	if _, ok := msgs[missing]; !ok {
		t.Fatalf("CRD has no rule with message %q", missing)
	}
	// secretRef is required by the schema itself (MinLength=1), for every adapter.
	sr := s.Properties["spec"].Properties["secretRef"]
	if sr.ValueValidation == nil || sr.ValueValidation.MinLength == nil || *sr.ValueValidation.MinLength < 1 {
		t.Errorf("spec.secretRef has no MinLength >= 1 in the generated schema")
	}
	if !slices.Contains(s.Properties["spec"].ValueValidation.Required, "secretRef") {
		t.Errorf("spec.secretRef is not required in the generated schema")
	}
	for _, c := range []struct {
		name, obj, refusal string
	}{
		{"no baseHost", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s}}`, missing},
		{"empty baseHost", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: ""}}`, missing},
		{"ipv4 literal", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: 10.0.0.1}}`, ipLit},
		{"ipv4 literal with port", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: "10.0.0.1:443"}}`, ipLit},
		{"ipv6 literal", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: "[::1]"}}`, ipLit},
		{"dns name with port", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: "npm.pkg.github.com:443"}}`, ""},
		{"complete", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: registry.example.com, config: {placeholderEnv: NPM_TOKEN}}}`, ""},
		{"complete without config", `{metadata: {name: c}, spec: {adapter: apikey, secretRef: s, baseHost: registry.example.com}}`, ""},
		{"other adapter without baseHost", `{metadata: {name: c}, spec: {adapter: github_app, secretRef: s}}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			for msg, rule := range msgs {
				want := c.refusal != "" && strings.HasPrefix(msg, c.refusal)
				if got := refusedBy(t, s, rule, c.obj, ""); got != want {
					t.Errorf("rule %q refused=%v, want %v", msg, got, want)
				}
			}
		})
	}
}

// TestIntegrationRules covers the Integration rules: the provider's block is
// required and the other refused, the provider is immutable, the name is a
// DNS label of at most 52 characters and tools.auth takes headers only.
func TestIntegrationRules(t *testing.T) {
	const file = "generated/runkora.io_integrations.yaml"
	const (
		githubBlock = "set spec.github for the github provider and for no other."
		slackBlock  = "set spec.slack for the slack provider and for no other."
		planeBlock  = "set spec.plane for the plane provider and for no other."
		gitlabBlock = "set spec.gitlab for the gitlab provider and for no other."
		atlBlock    = "set spec.atlassian for the atlassian provider and for no other."
		immutable   = "provider is immutable."
		name        = "metadata.name must be a DNS label of at most 52 characters."
		toolsAuth   = "spec.tools.auth takes headers and no connection."
	)
	s, all := structural(t, file)
	if len(all) != 8 {
		t.Fatalf("%s has %d rules, want the 8 this test covers", file, len(all))
	}
	header := `{name: Authorization, secretRef: {name: s, key: k}}`
	withAuth := func(auth string) string {
		return `{metadata: {name: s}, spec: {provider: slack, slack: {teamId: T1}, tools: {auth: ` + auth + `}}}`
	}
	github := `{metadata: {name: github-example-org}, spec: {provider: github, github: {owner: example-org}}}`
	for _, c := range []struct {
		name, obj, old string
		refusals       []string
	}{
		{"github", github, "", nil},
		{"slack", `{metadata: {name: s}, spec: {provider: slack, slack: {teamId: T1}}}`, "", nil},
		{"github without its block", `{metadata: {name: g}, spec: {provider: github}}`, "", []string{githubBlock}},
		{"github with the slack block", `{metadata: {name: g}, spec: {provider: github, slack: {teamId: T1}}}`, "", []string{githubBlock, slackBlock}},
		{"both blocks", `{metadata: {name: g}, spec: {provider: slack, slack: {teamId: T1}, github: {owner: o}}}`, "", []string{githubBlock}},
		{"plane", `{metadata: {name: p}, spec: {provider: plane, plane: {workspaceSlug: kora}}}`, "", nil},
		{"plane without its block", `{metadata: {name: p}, spec: {provider: plane}}`, "", []string{planeBlock}},
		{"slack with the plane block", `{metadata: {name: p}, spec: {provider: slack, slack: {teamId: T1}, plane: {workspaceSlug: kora}}}`, "", []string{planeBlock}},
		{"gitlab", `{metadata: {name: g}, spec: {provider: gitlab, gitlab: {group: example-org}}}`, "", nil},
		{"gitlab without its block", `{metadata: {name: g}, spec: {provider: gitlab}}`, "", []string{gitlabBlock}},
		{"plane with the gitlab block", `{metadata: {name: p}, spec: {provider: plane, plane: {workspaceSlug: kora}, gitlab: {group: example-org}}}`, "", []string{gitlabBlock}},
		{"atlassian", `{metadata: {name: a}, spec: {provider: atlassian, atlassian: {site: example-org.atlassian.net}}}`, "", nil},
		{"atlassian without its block", `{metadata: {name: a}, spec: {provider: atlassian}}`, "", []string{atlBlock}},
		{"gitlab with the atlassian block", `{metadata: {name: g}, spec: {provider: gitlab, gitlab: {group: example-org}, atlassian: {site: example-org.atlassian.net}}}`, "", []string{atlBlock}},
		{"unchanged provider", github, github, nil},
		{"changed provider", `{metadata: {name: github-example-org}, spec: {provider: slack, slack: {teamId: T1}}}`, github, []string{immutable}},
		{"name of 53 characters", `{metadata: {name: ` + strings.Repeat("a", 53) + `}, spec: {provider: github, github: {owner: o}}}`, "", []string{name}},
		{"name with a dot", `{metadata: {name: github.example}, spec: {provider: github, github: {owner: o}}}`, "", []string{name}},
		{"tools auth with headers", withAuth(`{headers: [` + header + `]}`), "", nil},
		{"tools auth with headers and a connection", withAuth(`{headers: [` + header + `], connection: github-example-org}`), "", []string{toolsAuth}},
		{"empty tools auth", withAuth(`{}`), "", []string{toolsAuth}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, rule := range all {
				want := slices.Contains(c.refusals, rule.Message)
				if got := refusedBy(t, s, rule, c.obj, c.old); got != want {
					t.Errorf("rule %q refused=%v, want %v", rule.Message, got, want)
				}
			}
		})
	}
}
