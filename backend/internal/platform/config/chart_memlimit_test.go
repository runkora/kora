package config_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// goMemLimits returns the values of every GOMEMLIMIT env entry.
func goMemLimits(c corev1.Container) []string {
	var out []string
	for _, e := range c.Env {
		if e.Name == "GOMEMLIMIT" {
			out = append(out, e.Value)
		}
	}
	return out
}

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
		if got := strings.Join(goMemLimits(workloadContainers(out)["kora-policy-service"]), ","); got != tc.GOMEMLIMIT {
			t.Errorf("limit %s: GOMEMLIMIT = %q, want %q", tc.Limit, got, tc.GOMEMLIMIT)
		}
	}
}

// Every Go workload gets one GOMEMLIMIT at 90% of its default memory limit. An
// extraEnv GOMEMLIMIT replaces it where the workload renders extraEnv, and a
// zero limit sets none. The frontend runs Node and the ingress gateway runs Envoy.
func TestChartGoMemLimit(t *testing.T) {
	out := renderChart(t, `sandboxMount:
  enabled: true
identity:
  extraEnv: [{name: GOMEMLIMIT, value: 100MiB}]
opaGateway:
  extraEnv: [{name: GOMEMLIMIT, value: 1MiB}]
koraEvents:
  resources: {limits: {memory: "0"}}
`)
	const mi128, mi256, mi512 = "120795955", "241591910", "483183820"
	want := map[string][]string{
		"kora-workload-identity":      {mi256},
		"kora-cni":                    {mi128},
		"kora-frontend":               nil,
		"kora-gateway":                nil,
		"kora-events":                 nil,
		"kora-identity":               {"100MiB"},
		"kora-opa-gateway":            {mi256},
		"kora-agents":                 {mi256},
		"kora-egress-gateway":         {mi256},
		"kora-inference-gateway":      {mi256},
		"kora-skills-service":         {mi256},
		"kora-triggers":               {mi256},
		"kora-migrate":                {mi256},
		"kora-operator":               {mi512},
		"kora-mcp":                    {mi128},
		"kora-slack-mcp":              {mi128},
		"kora-policy-service":         {mi128},
		"kora-tool-gateway":           {mi128},
		"kora-tool-gateway-publisher": {mi128},
		"kora-sandbox-mount":          {mi128},
	}
	containers := workloadContainers(out)
	for name, c := range containers {
		if w, ok := want[name]; !ok {
			t.Errorf("%s: rendered workload missing from the expected list", name)
		} else if got := goMemLimits(c); !slices.Equal(got, w) {
			t.Errorf("%s: GOMEMLIMIT = %q, want %q", name, got, w)
		}
	}
	for name := range want {
		if _, ok := containers[name]; !ok {
			t.Errorf("%s: expected workload not rendered", name)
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
