package config_test

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	operatorConfig "github.com/runkora/kora/backend/cmd/operator/config"
	"github.com/runkora/kora/backend/internal/operator"
	"github.com/runkora/kora/backend/internal/operator/preflight"
	"github.com/runkora/kora/backend/internal/platform/envoyconfig"
	"github.com/runkora/kora/backend/internal/platform/ports"
)

func TestChartWorkload(t *testing.T) {
	docs := renderDocsWithValues(t, `global:
  nodeSelector: {pool: kora}
  tolerations: [{key: workloads, operator: Exists}]
  imagePullPolicy: Always
  metrics: {scraperNamespace: monitoring}
gateway: {replicas: 2}
`)
	var edge envoyconfig.Edge
	budgets := map[string]bool{}
	var metrics bool
	want := map[string]bool{"kora-workload-identity": false, "kora-cni": false, "kora-gateway": false, "kora-operator": false, "kora-policy-service": false}
	for _, doc := range docs {
		version, _ := doc["apiVersion"].(string)
		name, _ := field(doc, "metadata", "name").(string)
		if strings.Contains(version, "istio.io") || strings.Contains(version, "spire.spiffe.io") {
			t.Errorf("%s still requires %s", name, version)
		}
		if doc["kind"] == "PodDisruptionBudget" {
			budgets[name] = true
		}
		if name == "allow-prometheus-scrape-ingress-operator" {
			rule := field(doc, "spec", "ingress").([]any)[0]
			metrics = field(doc, "spec", "podSelector", "matchLabels", "app") == "kora-operator" &&
				field(field(rule, "ports").([]any)[0], "port") == float64(ports.OperatorMetrics)
		}
		if doc["kind"] != "Deployment" && doc["kind"] != "DaemonSet" {
			continue
		}
		if _, ok := want[name]; ok {
			want[name] = true
		}
		template := field(doc, "spec", "template")
		if doc["kind"] == "Deployment" && field(template, "spec", "nodeSelector", "pool") != "kora" {
			t.Errorf("%s ignores global.nodeSelector", name)
		}
		if name == "kora-operator" && field(template, "metadata", "annotations", "prometheus.io/port") != strconv.Itoa(ports.OperatorMetrics) {
			t.Error("operator scrape annotation differs from the metrics listener")
		}
		if name == "kora-cni" || name == "kora-workload-identity" {
			if ts, _ := field(template, "spec", "tolerations").([]any); len(ts) != 1 || field(ts[0], "key") != "workloads" {
				t.Errorf("%s ignores global tolerations", name)
			}
			containers, _ := field(template, "spec", "containers").([]any)
			if len(containers) != 1 {
				t.Fatalf("expected one container for %s", name)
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
				if field(init[i], "imagePullPolicy") != "Always" {
					t.Errorf("%s ignores global.imagePullPolicy", name)
				}
				checkHTTPProbe(t, init[i], "startupProbe")
				checkHTTPProbe(t, init[i], "readinessProbe")
			}
		}
		if name == "kora-gateway" && len(init) >= 3 {
			for _, e := range field(init[2], "env").([]any) {
				if field(e, "name") == "EDGE_CONFIG" {
					if err := json.Unmarshal([]byte(field(e, "value").(string)), &edge); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		if field(template, "metadata", "annotations", "runkora.io/capture") != "service" {
			t.Errorf("%s missing capture annotation", name)
		}
	}
	if !metrics || !budgets["kora-gateway"] || !budgets["kora-workload-identity"] {
		t.Errorf("operator scrape policy = %v, disruption budgets = %v", metrics, budgets)
	}
	if len(edge.Routes) < 4 || edge.Routes[0].Rewrite != "/v1/.well-known/oauth-protected-resource" ||
		edge.Routes[2].Prefix != "/internal/declared/" || !edge.Routes[2].Deny || edge.Routes[len(edge.Routes)-1].Prefix != "/" {
		t.Errorf("unexpected API route order or actions: %+v", edge.Routes)
	}
	checkEdgeRoutes(t, edge.Routes)
	for name, seen := range want {
		if !seen {
			t.Errorf("%s missing", name)
		}
	}
}

func checkHTTPProbe(t *testing.T, container any, kind string) {
	t.Helper()
	probe := field(container, kind)
	if field(probe, "exec") != nil || field(probe, "httpGet", "path") != "/readyz" || field(probe, "httpGet", "port") != float64(ports.WorkloadReadiness) {
		t.Errorf("%v %s must use the in-process readiness listener, got %v", field(container, "name"), kind, probe)
	}
}

func TestChartWorkloadGuards(t *testing.T) {
	installer := renderChart(t, "cni: {createNamespace: false}\n", "-s", "templates/capture/installer.yaml")
	if strings.Contains(installer, "kind: Namespace") || !strings.Contains(installer, "kind: DaemonSet") {
		t.Fatal("expected the CNI installer in a pre-created namespace")
	}
	for _, setting := range []string{
		"workloadIdentity.provider=unknown", "workloadIdentity.kora.replicas=0", "envoy.concurrency=invalid",
		"standalone.enabled=true", "istio.namespace=mesh", "gateway.create=false", "frontend.ingress.enabled=true",
		"networkPolicy.enabled=false", "platform.spiffe.enabled=false", "triggers.authorizationPolicy.enabled=false",
		"egressGateway.connectPort=9085", "egressGateway.adminPort=9086",
	} {
		if _, err := helmTemplate(t, "", "--set", setting); err == nil {
			t.Errorf("accepted %s", setting)
		}
	}
}

func TestChartWorkloadEndpoints(t *testing.T) {
	tls := renderChart(t, "", "--set", "gateway.tls.enabled=true")
	cfg := loadRendered[operatorConfig.Config](t, tls, "cmd/operator")
	if _, err := operator.ParsePodInjection(cfg.Install.PodInjection); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"targetPort: edge-https", "port: edge-https", "secretName: \"kora-gateway-tls\"", "containerPort: " + strconv.Itoa(ports.OperatorMetrics)} {
		if !strings.Contains(tls, want) {
			t.Errorf("missing %q", want)
		}
	}
	ingress := renderChart(t, "", "--set", "gateway.ingress.enabled=true,gateway.ports.http=8888", "-s", "templates/platform/gateway-ingress.yaml")
	if strings.Count(ingress, "number: 8888") != 2 {
		t.Error("ingress does not route both hosts to the gateway Service port")
	}
}

func TestChartWorkloadCiliumWebhook(t *testing.T) {
	const capability = "cilium.io/v2/CiliumNetworkPolicy"
	policy := renderChart(t, "", "--api-versions", capability, "-s", "templates/capture/api-policy.yaml", "-s", "templates/workload-identity/networkpolicy.yaml")
	for _, rule := range []string{"name: workload-kube-api", "toEntities:\n        - kube-apiserver", "port: \"6443\"", "name: workload-enrollment", "name: workload-issuer-egress", "port: " + strconv.Itoa(ports.WorkloadIssuer), "app: kora-operator", "fromEntities:\n        - kube-apiserver", "port: \"9443\""} {
		if !strings.Contains(policy, rule) {
			t.Errorf("missing API or issuer rule %q in %s", rule, policy)
		}
	}
	if strings.Contains(renderChart(t, ""), "kind: CiliumNetworkPolicy") {
		t.Error("Cilium policy requires the Cilium API")
	}
}

func TestSPIRESystemComponentAdmission(t *testing.T) {
	docs := renderDocsWithValues(t, "workloadIdentity: {provider: spire}\n", "templates/workload-identity/admission.yaml")
	admit := admissionPolicyFrom(t, docs, "kora-system-component")
	component := map[string]any{"spiffe.io/component": "operator"}
	preflight := func(name string) map[string]any {
		return map[string]any{
			"metadata": map[string]any{"name": "kora-preflight-test", "labels": map[string]any{"spiffe.io/component": name}},
			"spec":     map[string]any{"serviceAccountName": "kora-" + name},
		}
	}
	for _, tc := range []struct {
		name    string
		request admission
		want    bool
	}{
		{"unlabelled", admission{op: "CREATE"}, true},
		{"controller", admission{op: "CREATE", user: rsCtrl, new: component, newSpec: "kora-operator"}, true},
		{"wrong account", admission{op: "CREATE", user: rsCtrl, new: component, newSpec: "default"}, false},
		{"direct pod", admission{op: "CREATE", user: "installer", new: component, newSpec: "kora-operator"}, false},
		{"installer", admission{op: "CREATE", user: "installer", obj: preflight("operator")}, true},
		{"installer claiming identity", admission{op: "CREATE", user: "installer", obj: preflight("identity")}, false},
		{"unauthorised preflight", admission{op: "CREATE", obj: preflight("operator")}, false},
		{"relabel", admission{op: "UPDATE", old: component, new: map[string]any{"spiffe.io/component": "identity"}, newSpec: "kora-identity"}, false},
		{"remove", admission{op: "UPDATE", old: component}, false},
	} {
		if got := admit(tc.request); got != tc.want {
			t.Errorf("%s: admitted = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestChartWorkloadSPIRE(t *testing.T) {
	const values = "workloadIdentity: {provider: spire}\n"
	raw := renderChart(t, values)
	cfg := loadRendered[operatorConfig.Config](t, raw, "cmd/operator")
	injection, err := operator.ParsePodInjection(cfg.Install.PodInjection)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Install.SPIRE || len(injection.Bootstrap) != 2 || injection.Bootstrap[0].Name != "kora-capture-check" {
		t.Fatal("expected SPIRE and capture with a workload helper")
	}
	containers := slices.Concat(injection.Bootstrap, injection.Agent, injection.Service, []corev1.Container{{Name: "identity-proxy", VolumeMounts: injection.ProxyMounts}})
	mounted := false
	for _, volume := range injection.Volumes {
		if volume.CSI == nil || volume.CSI.Driver != "csi.spiffe.io" {
			continue
		}
		for _, c := range containers {
			for _, m := range c.VolumeMounts {
				if m.Name != volume.Name {
					continue
				}
				if mounted || c.Name != "workload-identity" || !m.ReadOnly {
					t.Fatalf("unexpected SPIFFE socket mount in %s", c.Name)
				}
				mounted = true
			}
		}
	}
	if !mounted || strings.Contains(raw, "name: kora-proof") {
		t.Fatal("expected the SPIFFE socket in place of a projected token")
	}
	var registrations []string
	for _, doc := range renderDocsWithValues(t, values, "templates/platform/clusterspiffeids.yaml") {
		if doc["kind"] == "ClusterSPIFFEID" {
			registrations = append(registrations, field(doc, "metadata", "name").(string))
		}
	}
	want := preflight.SPIRERegistrations()
	slices.Sort(registrations)
	slices.Sort(want)
	if !slices.Equal(registrations, want) {
		t.Errorf("chart registers %v, preflight expects %v", registrations, want)
	}
	if !strings.Contains(raw, "name: kora-cni") || !strings.Contains(raw, "policyName: kora-system-component") {
		t.Fatal("missing workload registrations or capture")
	}
	for _, unwanted := range []string{"kora-workload-issuer", "kora-workload-bundle", "runkora.io/workload-identity", "kind: VirtualService", "kind: EnvoyFilter", "name: workload-enrollment"} {
		if strings.Contains(raw, unwanted) {
			t.Errorf("unexpected %q", unwanted)
		}
	}
}

func checkEdgeRoutes(t *testing.T, routes []envoyconfig.EdgeRoute) {
	t.Helper()
	for _, path := range []string{"/internal/declared/agents", "/v1/internal/declared/virtualmodels", "/api/v1/internal/declared/triggers/acme/t1", "/api/v1/internal/declared/policyroles/acme", "/v1/chat/completions"} {
		i := slices.IndexFunc(routes, func(r envoyconfig.EdgeRoute) bool {
			return r.Exact == path || r.Prefix != "" && strings.HasPrefix(path, r.Prefix)
		})
		if i < 0 || routes[i].Deny != strings.Contains(path, "/internal/declared/") {
			t.Errorf("unexpected edge route for %s", path)
		}
	}
	var matches []string
	for _, r := range routes {
		if strings.HasPrefix(r.Host, "kora-skills-service.") {
			if r.Exact != "" {
				matches = append(matches, "exact "+r.Exact)
			} else {
				matches = append(matches, "prefix "+r.Prefix)
			}
		}
	}
	slices.Sort(matches)
	want := []string{"exact /v1/bundles", "exact /v1/marketplaces", "prefix /v1/bundles/", "prefix /v1/marketplaces/"}
	if !slices.Equal(matches, want) {
		t.Errorf("skills-service matches = %v, want %v", matches, want)
	}
}
