package config_test

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"sigs.k8s.io/yaml"

	skillsConfig "github.com/runkora/kora/backend/cmd/skills-service/config"
	"github.com/runkora/kora/backend/internal/platform/config"
	"github.com/runkora/kora/backend/internal/platform/marketplace"
)

func TestChartSkillsServiceWiring(t *testing.T) {
	cfg, err := config.LoadService[skillsConfig.Config]("cmd/skills-service", "production")
	if err != nil {
		t.Fatal(err)
	}
	values := `skillsService:
  extraEnv:
    - name: EXTRA_SETTING
      value: 15m
`
	decode := func(template string, target any) {
		t.Helper()
		out := renderChart(t, values, "--show-only", template)
		if err := yaml.Unmarshal([]byte(out), target); err != nil {
			t.Fatal(err)
		}
	}
	var deploy appsv1.Deployment
	decode("templates/skills-service/deployment.yaml", &deploy)
	if len(deploy.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("expected one skills-service container, got %d", len(deploy.Spec.Template.Spec.Containers))
	}
	container := deploy.Spec.Template.Spec.Containers[0]
	port := int32(cfg.Server.Port)
	if len(container.Ports) == 0 || container.Ports[0].ContainerPort != port {
		t.Errorf("container ports = %v, want backend port %d", container.Ports, port)
	}
	for name, probe := range map[string]*corev1.Probe{
		"liveness": container.LivenessProbe, "readiness": container.ReadinessProbe,
	} {
		if probe == nil || probe.HTTPGet == nil || probe.HTTPGet.Port.IntVal != port {
			t.Errorf("%s probe = %v, want HTTP backend port %d", name, probe, port)
		}
	}
	envCounts := make(map[string]int)
	for _, env := range container.Env {
		envCounts[env.Name]++
		if envCounts[env.Name] > 1 {
			t.Errorf("environment variable %s is duplicated", env.Name)
		}
	}
	if envCounts["EXTRA_SETTING"] != 1 {
		t.Error("custom environment variable was not rendered exactly once")
	}
	mounts := map[string]string{}
	for _, m := range container.VolumeMounts {
		mounts[m.Name] = m.MountPath
	}
	if mounts["skill-marketplaces"] != filepath.Dir(cfg.Marketplace.SourcesPath) || mounts["skill-marketplace-secrets"] != cfg.Marketplace.KeysDir {
		t.Errorf("mounts = %v, want the config's sourcesPath directory and keysDir", mounts)
	}
	sources := map[string]string{}
	for _, v := range deploy.Spec.Template.Spec.Volumes {
		switch {
		case v.ConfigMap != nil:
			sources[v.Name] = v.ConfigMap.Name
		case v.Secret != nil:
			sources[v.Name] = v.Secret.SecretName
		}
	}
	if sources["skill-marketplaces"] != marketplace.ConfigMapName || sources["skill-marketplace-secrets"] != marketplace.SecretName {
		t.Errorf("volumes = %v, want the operator's ConfigMap and Secret", sources)
	}
	var service corev1.Service
	decode("templates/skills-service/service.yaml", &service)
	if len(service.Spec.Ports) == 0 || service.Spec.Ports[0].Port != port || service.Spec.Ports[0].TargetPort.IntVal != port {
		t.Errorf("service ports = %v, want backend port %d", service.Spec.Ports, port)
	}
	var frontend corev1.ConfigMap
	decode("templates/frontend/configmap.yaml", &frontend)
	want := fmt.Sprintf("http://kora-skills-service.kora-system.svc.cluster.local:%d/v1", port)
	if got := frontend.Data["SKILLS_SERVICE_URL"]; got != want {
		t.Errorf("frontend Skills URL = %q, want %q", got, want)
	}
}

// The chart renders skillsService.limits into the service config, and an empty
// value renders zero, which skills-service reads as no cap.
func TestChartSkillsServiceLimits(t *testing.T) {
	render := func(values string) map[string]int64 {
		t.Helper()
		var cm corev1.ConfigMap
		if err := yaml.Unmarshal([]byte(renderChart(t, values, "--show-only", "templates/skills-service/config.yaml")), &cm); err != nil {
			t.Fatal(err)
		}
		var module struct {
			Marketplace struct {
				Limits map[string]int64 `json:"limits"`
			} `json:"marketplace"`
		}
		if err := yaml.Unmarshal([]byte(cm.Data["cmd.skills-service.yaml"]), &module); err != nil {
			t.Fatal(err)
		}
		return module.Marketplace.Limits
	}
	want := map[string]int64{"skillsPerMarketplace": 500, "filesPerSkill": 500, "bytesPerFile": 131072, "skillMdBytesPerMarketplace": 8388608, "archiveBytes": 268435456, "fallbackReads": 500, "bytesPerTenant": 536870912}
	if got := render("{}\n"); !maps.Equal(got, want) {
		t.Errorf("default limits = %v, want %v", got, want)
	}
	want["filesPerSkill"] = 0
	if got := render("skillsService:\n  limits:\n    filesPerSkill:\n"); !maps.Equal(got, want) {
		t.Errorf("empty filesPerSkill = %v, want %v", got, want)
	}
}

// With the prometheus exporter, skills-service exposes its metrics port on the
// pod and the Service, and the ServiceMonitor list scrapes it.
func TestChartSkillsServiceMetrics(t *testing.T) {
	const prometheus = "global:\n  metrics:\n    exporter: prometheus\n"
	var deploy appsv1.Deployment
	if err := yaml.Unmarshal([]byte(renderChart(t, prometheus, "--show-only", "templates/skills-service/deployment.yaml")), &deploy); err != nil {
		t.Fatal(err)
	}
	var podPort int32
	for _, p := range deploy.Spec.Template.Spec.Containers[0].Ports {
		if p.Name == "http-metrics" {
			podPort = p.ContainerPort
		}
	}
	var service corev1.Service
	if err := yaml.Unmarshal([]byte(renderChart(t, prometheus, "--show-only", "templates/skills-service/service.yaml")), &service); err != nil {
		t.Fatal(err)
	}
	var servicePort int32
	for _, p := range service.Spec.Ports {
		if p.Name == "http-metrics" && p.TargetPort.StrVal == "http-metrics" {
			servicePort = p.Port
		}
	}
	if podPort != 9464 || servicePort != 9464 || service.Labels["app.kubernetes.io/name"] != "kora-skills-service" {
		t.Errorf("metrics ports pod %d service %d, labels %v, want 9464 and the ServiceMonitor label", podPort, servicePort, service.Labels)
	}

	monitors := renderChart(t, "global:\n  metrics:\n    exporter: prometheus\n    serviceMonitor:\n      enabled: true\n",
		"--show-only", "templates/platform/servicemonitors.yaml", "--api-versions", "monitoring.coreos.com/v1")
	if !strings.Contains(monitors, "name: kora-skills-service") || !strings.Contains(monitors, "app.kubernetes.io/name: kora-skills-service") {
		t.Errorf("no skills-service ServiceMonitor:\n%s", monitors)
	}
}

// skills-service runs two replicas under a disruption budget that keeps one
// serving. One replica renders no budget, which would block every drain.
func TestChartSkillsServiceAvailability(t *testing.T) {
	var deploy appsv1.Deployment
	if err := yaml.Unmarshal([]byte(renderChart(t, "{}\n", "--show-only", "templates/skills-service/deployment.yaml")), &deploy); err != nil {
		t.Fatal(err)
	}
	if deploy.Spec.Replicas == nil || *deploy.Spec.Replicas != 2 {
		t.Errorf("replicas = %v, want 2", deploy.Spec.Replicas)
	}
	var pdb policyv1.PodDisruptionBudget
	if err := yaml.Unmarshal([]byte(renderChart(t, "{}\n", "--show-only", "templates/skills-service/poddisruptionbudget.yaml")), &pdb); err != nil {
		t.Fatal(err)
	}
	if pdb.Spec.MinAvailable == nil || pdb.Spec.MinAvailable.IntValue() != 1 || pdb.Spec.Selector == nil || pdb.Spec.Selector.MatchLabels["app"] != "kora-skills-service" {
		t.Errorf("disruption budget = %+v, want minAvailable 1 over the skills-service pods", pdb.Spec)
	}
	out, err := helmTemplate(t, "skillsService:\n  replicas: 1\n")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "kind: PodDisruptionBudget\nmetadata:\n  name: kora-skills-service") {
		t.Error("one replica rendered a disruption budget")
	}
}
