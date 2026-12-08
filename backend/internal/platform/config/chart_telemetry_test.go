package config_test

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// Deployments that run no kora service binary and export no telemetry.
var noTelemetryDeployments = map[string]bool{"kora-frontend": true, "kora-gateway": true, "kora-opa-gateway": true}

// renderedWorkloads returns the chart's Deployments and Services.
func renderedWorkloads(t *testing.T, rendered string) ([]appsv1.Deployment, []corev1.Service) {
	t.Helper()
	var deploys []appsv1.Deployment
	var services []corev1.Service
	for doc := range strings.SplitSeq(rendered, "\n---\n") {
		var meta struct{ Kind string }
		if err := yaml.Unmarshal([]byte(doc), &meta); err != nil {
			t.Fatal(err)
		}
		switch meta.Kind {
		case "Deployment":
			var d appsv1.Deployment
			if err := yaml.Unmarshal([]byte(doc), &d); err != nil {
				t.Fatal(err)
			}
			deploys = append(deploys, d)
		case "Service":
			var s corev1.Service
			if err := yaml.Unmarshal([]byte(doc), &s); err != nil {
				t.Fatal(err)
			}
			services = append(services, s)
		}
	}
	return deploys, services
}

// workloadEnv returns each telemetry Deployment's first-container env by name,
// and fails on a name that appears twice.
func workloadEnv(t *testing.T, deploys []appsv1.Deployment) map[string]map[string]corev1.EnvVar {
	t.Helper()
	out := map[string]map[string]corev1.EnvVar{}
	for _, d := range deploys {
		if noTelemetryDeployments[d.Name] {
			continue
		}
		env := map[string]corev1.EnvVar{}
		for _, e := range d.Spec.Template.Spec.Containers[0].Env {
			if _, dup := env[e.Name]; dup {
				t.Errorf("%s: env %s appears twice", d.Name, e.Name)
			}
			env[e.Name] = e
		}
		out[d.Name] = env
	}
	return out
}

// Every kora workload gets the OTLP endpoint and protocol, the metric exporters
// (except the operator, which builds no metrics pipeline), and its pod UID, name
// and namespace as resource attributes, in an order Kubernetes can expand.
func TestChartTelemetryEnvOnEveryWorkload(t *testing.T) {
	deploys, _ := renderedWorkloads(t, renderChart(t, "global:\n  observability:\n    otlpEndpoint: http://collector.observability:4317\n"))
	envs := workloadEnv(t, deploys)
	if len(envs) < 10 {
		t.Errorf("checked %d workloads, want every kora service", len(envs))
	}
	for _, d := range deploys {
		if noTelemetryDeployments[d.Name] {
			continue
		}
		seen := map[string]bool{}
		for _, e := range d.Spec.Template.Spec.Containers[0].Env {
			if e.Name == "OTEL_RESOURCE_ATTRIBUTES" && !(seen["POD_UID"] && seen["POD_NAME"] && seen["POD_NAMESPACE"]) {
				t.Errorf("%s: OTEL_RESOURCE_ATTRIBUTES precedes the downward API entries it references", d.Name)
			}
			seen[e.Name] = true
		}
		env := envs[d.Name]
		for name, path := range map[string]string{"POD_UID": "metadata.uid", "POD_NAME": "metadata.name", "POD_NAMESPACE": "metadata.namespace"} {
			if e := env[name]; e.ValueFrom == nil || e.ValueFrom.FieldRef == nil || e.ValueFrom.FieldRef.FieldPath != path {
				t.Errorf("%s: %s is not the downward API %s", d.Name, name, path)
			}
		}
		if got, want := env["OTEL_RESOURCE_ATTRIBUTES"].Value, "service.instance.id=$(POD_UID),k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(POD_NAMESPACE)"; got != want {
			t.Errorf("%s: OTEL_RESOURCE_ATTRIBUTES = %q, want %q", d.Name, got, want)
		}
		if got := env["OTEL_EXPORTER_OTLP_ENDPOINT"].Value; got != "http://collector.observability:4317" {
			t.Errorf("%s: OTEL_EXPORTER_OTLP_ENDPOINT = %q", d.Name, got)
		}
		if got := env["OTEL_EXPORTER_OTLP_PROTOCOL"].Value; got != "grpc" {
			t.Errorf("%s: OTEL_EXPORTER_OTLP_PROTOCOL = %q, want grpc", d.Name, got)
		}
		exporter, ok := env["OTEL_METRICS_EXPORTER"]
		switch {
		case d.Name == "kora-operator" && ok:
			t.Errorf("kora-operator: OTEL_METRICS_EXPORTER is set; it builds no metrics pipeline")
		case d.Name != "kora-operator" && exporter.Value != "otlp":
			t.Errorf("%s: OTEL_METRICS_EXPORTER = %q, want otlp", d.Name, exporter.Value)
		}
	}
}

// Without an endpoint no workload gets the OTLP variables.
func TestChartTelemetryEnvNoEndpoint(t *testing.T) {
	deploys, _ := renderedWorkloads(t, renderChart(t, "{}\n"))
	for name, env := range workloadEnv(t, deploys) {
		if _, ok := env["OTEL_EXPORTER_OTLP_ENDPOINT"]; ok {
			t.Errorf("%s: OTEL_EXPORTER_OTLP_ENDPOINT set without global.observability.otlpEndpoint", name)
		}
	}
}

// A workload's extraEnv OTEL_RESOURCE_ATTRIBUTES is appended to the identity
// keys, and its OTLP endpoint replaces the global one without a duplicate.
func TestChartTelemetryEnvExtraEnv(t *testing.T) {
	out := renderChart(t, `global:
  observability:
    otlpEndpoint: http://collector.observability:4317
inferenceGateway:
  extraEnv:
    - {name: OTEL_RESOURCE_ATTRIBUTES, value: "team=inference"}
    - {name: OTEL_EXPORTER_OTLP_ENDPOINT, value: "http://other.observability:4318"}
    - {name: OTEL_EXPORTER_OTLP_PROTOCOL, value: "http/protobuf"}
`, "--show-only", "templates/inference-gateway/deployment.yaml")
	deploys, _ := renderedWorkloads(t, out)
	env := workloadEnv(t, deploys)["kora-inference-gateway"]
	want := map[string]string{
		"OTEL_RESOURCE_ATTRIBUTES":    "service.instance.id=$(POD_UID),k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(POD_NAMESPACE),team=inference",
		"OTEL_EXPORTER_OTLP_ENDPOINT": "http://other.observability:4318",
		"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
	}
	for name, v := range want {
		if got := env[name].Value; got != v {
			t.Errorf("%s = %q, want %q", name, got, v)
		}
	}
}

// extraEnv may not set the metric exporters, the downward API variables or an
// identity key. Each fails rendering.
func TestChartTelemetryEnvExtraEnvRejected(t *testing.T) {
	for _, extra := range []string{
		"{name: OTEL_METRICS_EXPORTER, value: prometheus}",
		"{name: POD_UID, value: x}",
		`{name: OTEL_RESOURCE_ATTRIBUTES, value: "team=a,service.instance.id=fixed"}`,
		`{name: OTEL_RESOURCE_ATTRIBUTES, value: "k8s.pod.name=x"}`,
	} {
		if out, err := helmTemplate(t, "inferenceGateway:\n  extraEnv:\n    - "+extra+"\n"); err == nil {
			t.Errorf("extraEnv %s rendered, want a failure:\n%.300s", extra, out)
		}
	}
}

// metricsSurfaces counts the Prometheus scrape surfaces the chart renders.
func metricsSurfaces(t *testing.T, values string) (podPorts, servicePorts, monitors int, scrapePolicy bool, exporter map[string]bool) {
	t.Helper()
	values += "    scraperNamespace: monitoring\n    serviceMonitor:\n      enabled: true\n"
	out := renderChart(t, values, "--api-versions", "monitoring.coreos.com/v1")
	deploys, services := renderedWorkloads(t, out)
	exporter = map[string]bool{}
	for _, d := range deploys {
		if d.Name == "kora-operator" || noTelemetryDeployments[d.Name] {
			continue
		}
		for _, p := range d.Spec.Template.Spec.Containers[0].Ports {
			if p.Name == "http-metrics" {
				podPorts++
			}
		}
		for _, e := range d.Spec.Template.Spec.Containers[0].Env {
			if e.Name == "OTEL_METRICS_EXPORTER" {
				exporter[e.Value] = true
			}
		}
	}
	for _, s := range services {
		for _, p := range s.Spec.Ports {
			if p.Name == "http-metrics" {
				servicePorts++
			}
		}
	}
	monitors = strings.Count(out, "kind: ServiceMonitor")
	scrapePolicy = strings.Contains(out, "name: allow-prometheus-scrape-ingress\n")
	return podPorts, servicePorts, monitors, scrapePolicy, exporter
}

// The default otlp exporter renders no metrics port, ServiceMonitor or scrape
// NetworkPolicy. Naming prometheus, in any case, renders all three.
func TestChartPrometheusSurfacesFollowExporter(t *testing.T) {
	out := renderChart(t, "global:\n  metrics:\n    scraperNamespace: monitoring\n", "--api-versions", "monitoring.coreos.com/v1")
	deploys, services := renderedWorkloads(t, out)
	pods, svcs := 0, 0
	for _, d := range deploys {
		for _, p := range d.Spec.Template.Spec.Containers[0].Ports {
			if p.Name == "http-metrics" && d.Name != "kora-operator" {
				pods++
			}
		}
	}
	for _, svc := range services {
		for _, p := range svc.Spec.Ports {
			if p.Name == "http-metrics" {
				svcs++
			}
		}
	}
	if pods != 0 || svcs != 0 || strings.Contains(out, "kind: ServiceMonitor") || strings.Contains(out, "name: allow-prometheus-scrape-ingress\n") {
		t.Errorf("default: pod ports %d, service ports %d, or a ServiceMonitor or scrape policy rendered; want none", pods, svcs)
	}

	// ServiceMonitors without the prometheus exporter would scrape nothing. The chart refuses.
	if _, err := helmTemplate(t, "global:\n  metrics:\n    serviceMonitor:\n      enabled: true\n", "--api-versions", "monitoring.coreos.com/v1"); err == nil {
		t.Error("serviceMonitor.enabled without prometheus rendered, want a failure")
	}

	pods, svcs, mons, policy, exporter := metricsSurfaces(t, "global:\n  metrics:\n    exporter: Prometheus,otlp\n")
	if pods < 10 || svcs < 10 || mons < 10 || !policy || !exporter["Prometheus,otlp"] || len(exporter) != 1 {
		t.Errorf("Prometheus,otlp: pod ports %d, service ports %d, ServiceMonitors %d, scrape policy %v, exporters %v", pods, svcs, mons, policy, exporter)
	}
}

// The schema rejects the removed enabled key. Exporter names are checked by the
// services, which log and ignore an unknown one.
func TestChartMetricsExporterSchema(t *testing.T) {
	if _, err := helmTemplate(t, "global:\n  metrics:\n    enabled: true\n"); err == nil {
		t.Error("global.metrics.enabled rendered, want a schema error")
	}
	for _, exporter := range []string{"none", "console", "OTLP,Prometheus"} {
		if _, err := helmTemplate(t, "global:\n  metrics:\n    exporter: "+exporter+"\n"); err != nil {
			t.Errorf("exporter %s: %v", exporter, err)
		}
	}
}

// The collector egress rule opens the port of an extraEnv OTLP endpoint,
// including a per-signal URL with a path.
func TestChartCollectorEgressFollowsExtraEnvEndpoint(t *testing.T) {
	out := renderChart(t, `global:
  observability:
    otlpEndpoint: http://collector.observability:4317
    collectorNamespace: observability
inferenceGateway:
  extraEnv:
    - {name: OTEL_EXPORTER_OTLP_TRACES_ENDPOINT, value: "http://other.observability:4318/v1/traces"}
`, "--show-only", "templates/platform/netpols.yaml")
	i := strings.Index(out, "name: allow-otlp-collector-egress")
	if i < 0 {
		t.Fatalf("no collector egress policy:\n%s", out)
	}
	rule := out[i:]
	if j := strings.Index(rule, "\n---"); j > 0 {
		rule = rule[:j]
	}
	for _, port := range []string{"port: 4317", "port: 4318"} {
		if !strings.Contains(rule, port) {
			t.Errorf("collector egress lacks %s:\n%s", port, rule)
		}
	}
}

// An extraEnv OTEL_RESOURCE_ATTRIBUTES from valueFrom cannot be appended. The chart refuses it.
func TestChartTelemetryEnvResourceAttributesValueFrom(t *testing.T) {
	values := "operator:\n  extraEnv:\n    - name: OTEL_RESOURCE_ATTRIBUTES\n      valueFrom: {configMapKeyRef: {name: attrs, key: value}}\n"
	if _, err := helmTemplate(t, values); err == nil {
		t.Error("extraEnv OTEL_RESOURCE_ATTRIBUTES from valueFrom rendered, want a failure")
	}
}
