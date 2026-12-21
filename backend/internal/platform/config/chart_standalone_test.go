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
		if field(template, "metadata", "labels", "spiffe.io/component") == nil {
			continue
		}
		init, _ := field(template, "spec", "initContainers").([]any)
		for i, n := range []string{"kora-capture-check", "workload-identity", "kora-envoy-config"} {
			if len(init) <= i || field(init[i], "name") != n {
				t.Errorf("%s needs %s at init index %d", name, n, i)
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
