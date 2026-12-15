package config_test

import (
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// The chart helper gives a container the GOMEMLIMIT the shared table expects
// for its limit. The operator test checks its sidecars against the same table.
func TestChartGoMemLimitTable(t *testing.T) {
	raw, err := os.ReadFile("../../operator/testdata/gomemlimit.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ Limit, GOMEMLIMIT string }
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		out := renderChart(t, "", "--set-string", "policyService.resources.limits.memory="+tc.Limit,
			"--show-only", "templates/policy-service/deployment.yaml")
		var got string
		for _, e := range renderedContainers(t, out)["kora-policy-service/kora-policy-service"].Env {
			if e.Name == "GOMEMLIMIT" {
				got = e.Value
			}
		}
		if got != tc.GOMEMLIMIT {
			t.Errorf("limit %s: GOMEMLIMIT = %q, want %q", tc.Limit, got, tc.GOMEMLIMIT)
		}
	}
}

// renderedContainers returns every container of the rendered Deployments,
// DaemonSets and Jobs, keyed by workload and container name.
func renderedContainers(t *testing.T, out string) map[string]corev1.Container {
	t.Helper()
	containers := map[string]corev1.Container{}
	for doc := range strings.SplitSeq(out, "\n---\n") {
		var w struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Template corev1.PodTemplateSpec `json:"template"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &w); err != nil {
			t.Fatal(err)
		}
		if w.Kind != "Deployment" && w.Kind != "DaemonSet" && w.Kind != "Job" {
			continue
		}
		for _, c := range w.Spec.Template.Spec.Containers {
			containers[w.Metadata.Name+"/"+c.Name] = c
		}
	}
	return containers
}

// Every Go container gets one GOMEMLIMIT at 90% of its memory limit, in any
// quantity form: fractions, plain bytes, exponents, decimal and binary
// suffixes. An extraEnv GOMEMLIMIT replaces it where the workload renders
// extraEnv. A zero limit sets none. The frontend runs Node and the ingress gateway runs Envoy.
func TestChartGoMemLimit(t *testing.T) {
	out := renderChart(t, `sandboxMount:
  enabled: true
  resources: {limits: {memory: 1G}}
triggers:
  resources: {limits: {memory: 134217728}}
policyService:
  resources: {limits: {memory: 1.5Gi}}
identity:
  extraEnv: [{name: GOMEMLIMIT, value: 100MiB}]
koraEvents:
  resources: {limits: {memory: "0"}}
slackMcp:
  resources: {limits: {memory: "1e9"}}
koraMcp:
  resources: {limits: {memory: .5Gi}}
inferenceGateway:
  resources: {limits: {memory: 1Pi}}
opaGateway:
  extraEnv: [{name: GOMEMLIMIT, value: 1MiB}]
egressGateway:
  resources: {limits: {memory: +1.1Gi}}
`)
	ninetyPercent := func(c corev1.Container) []string {
		return []string{strconv.FormatInt(c.Resources.Limits.Memory().Value()*9/10, 10)}
	}
	want := map[string]func(corev1.Container) []string{
		"kora-frontend/kora-frontend":                   func(corev1.Container) []string { return nil },
		"kora-gateway/istio-proxy":                      func(corev1.Container) []string { return nil },
		"kora-events/kora-events":                       func(corev1.Container) []string { return nil },
		"kora-slack-mcp/kora-slack-mcp":                 func(corev1.Container) []string { return []string{"900000000"} },
		"kora-mcp/kora-mcp":                             func(corev1.Container) []string { return []string{"483183820"} },
		"kora-inference-gateway/kora-inference-gateway": func(corev1.Container) []string { return []string{"1013309916158361"} },
		"kora-identity/kora-identity":                   func(corev1.Container) []string { return []string{"100MiB"} },
		"kora-triggers/kora-triggers":                   func(corev1.Container) []string { return []string{"120795955"} },
		"kora-policy-service/kora-policy-service":       func(corev1.Container) []string { return []string{"1449551462"} },
		"kora-sandbox-mount/sandbox-mount":              func(corev1.Container) []string { return []string{"900000000"} },
		"kora-agents/kora-agents":                       ninetyPercent,
		"kora-egress-gateway/kora-egress-gateway":       func(corev1.Container) []string { return []string{"1063004406"} },
		"kora-opa-gateway/opa":                          ninetyPercent,
		"kora-operator/operator":                        ninetyPercent,
		"kora-skills-service/kora-skills-service":       ninetyPercent,
		"kora-tool-gateway/kora-tool-gateway":           ninetyPercent,
		"kora-tool-gateway-publisher/kora-tool-gateway": ninetyPercent,
		"kora-migrate/migrate":                          ninetyPercent,
	}
	containers := renderedContainers(t, out)
	for name, c := range containers {
		wantFor, ok := want[name]
		if !ok {
			t.Errorf("%s: rendered container missing from the expected list", name)
			continue
		}
		var got []string
		for _, e := range c.Env {
			if e.Name == "GOMEMLIMIT" {
				got = append(got, e.Value)
			}
		}
		if w := wantFor(c); !slices.Equal(got, w) {
			t.Errorf("%s: GOMEMLIMIT = %q, want %q (limit %s)", name, got, w, c.Resources.Limits.Memory())
		}
	}
	for name := range want {
		if _, ok := containers[name]; !ok {
			t.Errorf("%s: expected container not rendered", name)
		}
	}
}

// A memory limit that is not a Kubernetes quantity, or too large for
// GOMEMLIMIT, fails the render and names the workload.
func TestChartGoMemLimitRejectsUnreadableLimit(t *testing.T) {
	for _, limit := range []string{"1.5.5Gi", `"1e400"`} {
		out, err := helmTemplate(t, "policyService:\n  resources: {limits: {memory: "+limit+"}}\n")
		if err == nil || !strings.Contains(out, "policyService.resources.limits.memory") {
			t.Errorf("render with memory %s: err = %v, want an error naming the value\n%s", limit, err, out)
		}
	}
}
