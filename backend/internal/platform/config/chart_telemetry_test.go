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

// Every kora workload gets the metric exporters and its pod UID, name and
// namespace as resource attributes, in an order Kubernetes can expand.
func TestChartTelemetryEnvOnEveryWorkload(t *testing.T) {
	deploys, _ := renderedWorkloads(t, renderChart(t, "{}\n"))
	checked := 0
	for _, d := range deploys {
		if noTelemetryDeployments[d.Name] {
			continue
		}
		checked++
		c := d.Spec.Template.Spec.Containers[0]
		fields := map[string]string{}
		values := map[string]string{}
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.FieldRef != nil {
				fields[e.Name] = e.ValueFrom.FieldRef.FieldPath
			}
			if e.Name == "OTEL_RESOURCE_ATTRIBUTES" && (fields["POD_UID"] == "" || fields["POD_NAME"] == "" || fields["POD_NAMESPACE"] == "") {
				t.Errorf("%s: OTEL_RESOURCE_ATTRIBUTES precedes the downward API entries it references", d.Name)
			}
			values[e.Name] = e.Value
		}
		if fields["POD_UID"] != "metadata.uid" || fields["POD_NAME"] != "metadata.name" || fields["POD_NAMESPACE"] != "metadata.namespace" {
			t.Errorf("%s: downward API env = %v", d.Name, fields)
		}
		if got, want := values["OTEL_RESOURCE_ATTRIBUTES"], "service.instance.id=$(POD_UID),k8s.pod.name=$(POD_NAME),k8s.namespace.name=$(POD_NAMESPACE)"; got != want {
			t.Errorf("%s: OTEL_RESOURCE_ATTRIBUTES = %q, want %q", d.Name, got, want)
		}
		if got := values["OTEL_METRICS_EXPORTER"]; got != "otlp" {
			t.Errorf("%s: OTEL_METRICS_EXPORTER = %q, want otlp", d.Name, got)
		}
	}
	if checked < 10 {
		t.Errorf("checked %d workloads, want every kora service", checked)
	}
}

// An extraEnv entry replaces the chart's telemetry entry instead of duplicating it.
func TestChartTelemetryEnvExtraEnvWins(t *testing.T) {
	out := renderChart(t, "inferenceGateway:\n  extraEnv:\n    - {name: OTEL_METRICS_EXPORTER, value: none}\n",
		"--show-only", "templates/inference-gateway/deployment.yaml")
	if n := strings.Count(out, "name: OTEL_METRICS_EXPORTER"); n != 1 {
		t.Errorf("OTEL_METRICS_EXPORTER appears %d times, want 1:\n%s", n, out)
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
// NetworkPolicy. Naming prometheus renders all three.
func TestChartPrometheusSurfacesFollowExporter(t *testing.T) {
	pods, svcs, mons, policy, exporter := metricsSurfaces(t, "global:\n  metrics:\n")
	if pods != 0 || svcs != 0 || mons != 0 || policy || !exporter["otlp"] || len(exporter) != 1 {
		t.Errorf("default: pod ports %d, service ports %d, ServiceMonitors %d, scrape policy %v, exporters %v; want none and otlp", pods, svcs, mons, policy, exporter)
	}

	pods, svcs, mons, policy, exporter = metricsSurfaces(t, "global:\n  metrics:\n    exporter: prometheus,otlp\n")
	if pods < 10 || svcs < 10 || mons < 10 || !policy || !exporter["prometheus,otlp"] || len(exporter) != 1 {
		t.Errorf("prometheus,otlp: pod ports %d, service ports %d, ServiceMonitors %d, scrape policy %v, exporters %v", pods, svcs, mons, policy, exporter)
	}
}

// The schema rejects an unknown exporter, none in a list, and the removed enabled key.
func TestChartMetricsExporterSchema(t *testing.T) {
	for _, values := range []string{
		"global:\n  metrics:\n    exporter: console\n",
		"global:\n  metrics:\n    exporter: none,otlp\n",
		"global:\n  metrics:\n    enabled: true\n",
	} {
		if _, err := helmTemplate(t, values); err == nil {
			t.Errorf("values %q rendered, want a schema error", values)
		}
	}
	if _, err := helmTemplate(t, "global:\n  metrics:\n    exporter: none\n"); err != nil {
		t.Errorf("exporter none: %v", err)
	}
}
