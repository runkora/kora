package config_test

import (
	"strings"
	"testing"
)

func TestStandaloneChart(t *testing.T) {
	docs := renderDocsWithValues(t, "standalone: {enabled: true}\ngateway: {create: false}\n")
	want := map[string]bool{"kora-workload-identity": false, "kora-cni": false, "kora-gateway": false, "kora-operator": false, "kora-policy-service": false}
	for _, doc := range docs {
		version, _ := doc["apiVersion"].(string)
		name, _ := field(doc, "metadata", "name").(string)
		if strings.Contains(version, "istio.io") || strings.Contains(version, "spire.spiffe.io") {
			t.Errorf("%s still requires %s", name, version)
		}
		if doc["kind"] != "Deployment" && doc["kind"] != "DaemonSet" {
			continue
		}
		if _, ok := want[name]; ok {
			want[name] = true
		}
		template := field(doc, "spec", "template")
		if name == "kora-cni" {
			containers, _ := field(template, "spec", "containers").([]any)
			if len(containers) != 1 {
				t.Fatal("expected one capture installer")
			}
			checkHTTPProbe(t, containers[0], "readinessProbe")
		}
		if field(template, "metadata", "labels", "spiffe.io/component") == nil {
			continue
		}
		init, _ := field(template, "spec", "initContainers").([]any)
		for i, n := range []string{"kora-capture-check", "workload-identity", "kora-envoy-config"} {
			if len(init) <= i || field(init[i], "name") != n {
				t.Errorf("%s needs %s at init index %d", name, n, i)
			} else if n == "workload-identity" {
				checkHTTPProbe(t, init[i], "startupProbe")
				checkHTTPProbe(t, init[i], "readinessProbe")
			}
		}
		if field(template, "metadata", "annotations", "runkora.io/capture") != "service" {
			t.Errorf("%s missing capture annotation", name)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("%s missing", name)
		}
	}
}

func checkHTTPProbe(t *testing.T, container any, kind string) {
	t.Helper()
	probe := field(container, kind)
	if field(probe, "exec") != nil || field(probe, "httpGet", "path") != "/readyz" || field(probe, "httpGet", "port") != float64(15022) {
		t.Errorf("%v %s must use the in-process readiness listener, got %v", field(container, "name"), kind, probe)
	}
}

func TestStandaloneCiliumWebhook(t *testing.T) {
	const values = "standalone: {enabled: true}\ngateway: {create: false}\n"
	const capability = "cilium.io/v2/CiliumNetworkPolicy"
	policy := renderChart(t, values, "--api-versions", capability, "-s", "templates/capture/api-policy.yaml")
	for _, rule := range []string{"app: kora-operator", "fromEntities:\n        - kube-apiserver", "port: \"9443\""} {
		if !strings.Contains(policy, rule) {
			t.Errorf("missing webhook rule %q in %s", rule, policy)
		}
	}
	for _, other := range []string{renderChart(t, values), renderChart(t, "", "--api-versions", capability)} {
		if strings.Contains(other, "kind: CiliumNetworkPolicy") {
			t.Error("Cilium policy requires standalone enforcement and the Cilium API")
		}
	}
}
