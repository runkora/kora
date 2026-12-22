package config_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"
	"sigs.k8s.io/yaml"
)

// Keep scrape access separate from application ports.
func TestChartMetricsNetworkPolicies_ScopesOperatorSeparately(t *testing.T) {
	chart := filepath.Join("..", "..", "..", "..", "charts", "kora")
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}

	overrides := filepath.Join(t.TempDir(), "metrics-netpol.yaml")
	overridesYAML := "global:\n" +
		"  networkPolicy:\n" +
		"    enabled: true\n" +
		"  metrics:\n" +
		"    exporter: prometheus,otlp\n" +
		"    port: 9464\n" +
		"    scraperNamespace: monitoring\n"
	if err := os.WriteFile(overrides, []byte(overridesYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	args := []string{
		"template", "kora", chart, "-n", "kora-system",
		"-f", filepath.Join(chart, "ci", "default-values.yaml"),
		"-f", overrides,
		"-s", "templates/platform/netpols.yaml",
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}

	policies := map[string]networkingv1.NetworkPolicy{}
	for doc := range strings.SplitSeq(string(out), "\n---\n") {
		if strings.TrimSpace(doc) == "" {
			continue
		}
		var np networkingv1.NetworkPolicy
		if err := yaml.Unmarshal([]byte(doc), &np); err != nil {
			t.Fatalf("parse rendered NetworkPolicy: %v\n%s", err, doc)
		}
		if np.Kind == "NetworkPolicy" {
			policies[np.Name] = np
		}
	}

	generic, ok := policies["allow-prometheus-scrape-ingress"]
	if !ok {
		t.Fatal("allow-prometheus-scrape-ingress not rendered")
	}
	expr := generic.Spec.PodSelector.MatchExpressions
	if len(generic.Spec.PodSelector.MatchLabels) != 0 || len(expr) != 1 || expr[0].Key != "app" || expr[0].Operator != "NotIn" || len(expr[0].Values) != 1 || expr[0].Values[0] != "kora-triggers" {
		t.Errorf("unexpected scrape selector: %+v", generic.Spec.PodSelector)
	}
	if ports := collectPorts(t, generic); !equalPortSets(ports, []string{"9464"}) {
		t.Errorf("allow-prometheus-scrape-ingress ports = %v, want [9464]", ports)
	}

	operator, ok := policies["allow-prometheus-scrape-ingress-operator"]
	if !ok {
		t.Fatal("allow-prometheus-scrape-ingress-operator not rendered")
	}
	if got := operator.Spec.PodSelector.MatchLabels["app"]; got != "kora-operator" {
		t.Errorf("allow-prometheus-scrape-ingress-operator podSelector app label = %q, want kora-operator", got)
	}
	if ports := collectPorts(t, operator); !equalPortSets(ports, []string{"9465"}) {
		t.Errorf("allow-prometheus-scrape-ingress-operator ports = %v, want [9465]", ports)
	}
}

// collectPorts flattens every port named across a NetworkPolicy's ingress
// rules to strings, for an order-independent comparison.
func collectPorts(t *testing.T, np networkingv1.NetworkPolicy) []string {
	t.Helper()
	var ports []string
	for _, rule := range np.Spec.Ingress {
		for _, p := range rule.Ports {
			if p.Port != nil {
				ports = append(ports, p.Port.String())
			}
		}
	}
	return ports
}

func equalPortSets(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]bool{}
	for _, p := range got {
		seen[p] = true
	}
	for _, p := range want {
		if !seen[p] {
			return false
		}
	}
	return true
}
