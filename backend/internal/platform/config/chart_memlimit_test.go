package config_test

import (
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

// Every Go container gets GOMEMLIMIT at 90% of its memory limit. The frontend
// runs Node and the ingress gateway runs Envoy, so they get none.
func TestChartGoMemLimit(t *testing.T) {
	out := renderChart(t, "sandboxMount:\n  enabled: true\n  resources:\n    limits:\n      memory: 1G\n")
	notGo := map[string]bool{"kora-frontend/kora-frontend": true, "kora-gateway/istio-proxy": true}
	checked := 0
	for name, c := range renderedContainers(t, out) {
		var got string
		for _, e := range c.Env {
			if e.Name == "GOMEMLIMIT" {
				got = e.Value
			}
		}
		if notGo[name] {
			if got != "" {
				t.Errorf("%s: GOMEMLIMIT = %q, want none", name, got)
			}
			continue
		}
		limit := c.Resources.Limits.Memory()
		if limit.IsZero() {
			t.Errorf("%s: no memory limit", name)
			continue
		}
		if want := strconv.FormatInt(limit.Value()*9/10, 10); got != want {
			t.Errorf("%s: GOMEMLIMIT = %q, want %s (90%% of %s)", name, got, want, limit)
		}
		checked++
	}
	if checked < 16 {
		t.Errorf("checked %d Go containers, want every Go workload of the chart", checked)
	}
}

// A memory limit the helper cannot read in whole units fails the render.
func TestChartGoMemLimitRejectsFractionalLimit(t *testing.T) {
	if out, err := helmTemplate(t, "policyService:\n  resources:\n    limits:\n      memory: 1.5Gi\n"); err == nil || !strings.Contains(out, "memory limit") {
		t.Errorf("render with a fractional limit: err = %v, want the memory limit error\n%s", err, out)
	}
}
