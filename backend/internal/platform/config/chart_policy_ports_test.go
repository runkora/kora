package config_test

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// Only pods with the authorization listener can accept traffic on the new port.
// Older pods have the same selector and expose the policy API alone.
func TestPolicyAuthorizationListener(t *testing.T) {
	var service corev1.Service
	var deploy appsv1.Deployment
	var frontend corev1.ConfigMap
	for doc := range strings.SplitSeq(renderChart(t, ""), "\n---\n") {
		var obj struct {
			Kind     string
			Metadata struct{ Name string }
		}
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			t.Fatal(err)
		}
		var target any
		switch obj.Kind + "/" + obj.Metadata.Name {
		case "Service/kora-policy-service":
			target = &service
		case "Deployment/kora-policy-service":
			target = &deploy
		case "ConfigMap/kora-frontend-config":
			target = &frontend
		default:
			continue
		}
		if err := yaml.Unmarshal([]byte(doc), target); err != nil {
			t.Fatal(err)
		}
	}
	const name = "http-authz"
	found := false
	for _, p := range service.Spec.Ports {
		if p.Port == 8084 && p.TargetPort.StrVal == name {
			found = true
		}
	}
	if !found {
		t.Errorf("missing named authorization target in %v", service.Spec.Ports)
	}
	found = false
	for _, c := range deploy.Spec.Template.Spec.Containers {
		for _, p := range c.Ports {
			if p.Name == name && p.ContainerPort == 8084 {
				found = true
			}
		}
	}
	if !found {
		t.Error("missing authorization container port")
	}
	if got := frontend.Data["POLICY_GATEWAY_URL"]; got != "http://kora-policy-service.kora-system.svc.cluster.local:8084/v1" {
		t.Errorf("authorization URL = %q", got)
	}
}
