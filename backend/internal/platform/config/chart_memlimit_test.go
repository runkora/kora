package config_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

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

// Every Go container gets one GOMEMLIMIT at 90% of its memory limit, a plain
// byte count included. An extraEnv GOMEMLIMIT replaces it, and a zero limit
// sets none. The frontend runs Node and the ingress gateway runs Envoy.
func TestChartGoMemLimit(t *testing.T) {
	out := renderChart(t, `sandboxMount:
  enabled: true
  resources: {limits: {memory: 1G}}
triggers:
  resources: {limits: {memory: 134217728}}
identity:
  extraEnv: [{name: GOMEMLIMIT, value: 100MiB}]
koraEvents:
  resources: {limits: {memory: "0"}}
`)
	fixed := map[string][]string{
		"kora-frontend/kora-frontend": nil,
		"kora-gateway/istio-proxy":    nil,
		"kora-events/kora-events":     nil,
		"kora-identity/kora-identity": {"100MiB"},
		"kora-triggers/kora-triggers": {"120795955"},
	}
	checked := 0
	for name, c := range renderedContainers(t, out) {
		var got []string
		for _, e := range c.Env {
			if e.Name == "GOMEMLIMIT" {
				got = append(got, e.Value)
			}
		}
		want, ok := fixed[name]
		if !ok {
			want = []string{strconv.FormatInt(c.Resources.Limits.Memory().Value()*9/10, 10)}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: GOMEMLIMIT = %q, want %q (limit %s)", name, got, want, c.Resources.Limits.Memory())
		}
		checked++
	}
	if checked < 18 {
		t.Errorf("checked %d containers, want every workload of the chart", checked)
	}
}

// A memory limit the helper cannot read in whole units fails the render.
func TestChartGoMemLimitRejectsFractionalLimit(t *testing.T) {
	if out, err := helmTemplate(t, "policyService:\n  resources:\n    limits:\n      memory: 1.5Gi\n"); err == nil || !strings.Contains(out, "memory limit") {
		t.Errorf("render with a fractional limit: err = %v, want the memory limit error\n%s", err, out)
	}
}
