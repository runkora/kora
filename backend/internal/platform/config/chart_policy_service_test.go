package config_test

import (
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"
)

// policyServiceRender holds the rendered policy-service objects that the replica count and the second port shape.
type policyServiceRender struct {
	pdbRendered   bool
	minAvailable  int
	servicePorts  []int32
	readinessPort int32
	livenessPort  int32
}

func renderPolicyService(t *testing.T, values string) policyServiceRender {
	t.Helper()
	var got policyServiceRender
	for doc := range strings.SplitSeq(renderChart(t, values), "\n---\n") {
		var obj struct {
			Kind     string                `json:"kind"`
			Metadata struct{ Name string } `json:"metadata"`
			Spec     struct {
				MinAvailable int                  `json:"minAvailable"`
				Ports        []corev1.ServicePort `json:"ports"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &obj); err != nil {
			t.Fatalf("parse rendered manifest: %v", err)
		}
		if obj.Metadata.Name != "kora-policy-service" {
			continue
		}
		switch obj.Kind {
		case "PodDisruptionBudget":
			got.pdbRendered, got.minAvailable = true, obj.Spec.MinAvailable
		case "Deployment":
			var dep appsv1.Deployment
			if err := yaml.Unmarshal([]byte(doc), &dep); err != nil {
				t.Fatal(err)
			}
			for _, c := range dep.Spec.Template.Spec.Containers {
				if c.Name == "kora-policy-service" {
					got.readinessPort = c.ReadinessProbe.HTTPGet.Port.IntVal
					got.livenessPort = c.LivenessProbe.HTTPGet.Port.IntVal
				}
			}
		case "Service":
			for _, p := range obj.Spec.Ports {
				if p.Port == 80 && p.TargetPort.IntVal != 8083 {
					t.Errorf("policy API target = %v, want 8083", p.TargetPort)
				}
				got.servicePorts = append(got.servicePorts, p.Port)
			}
		}
	}
	return got
}

// The PodDisruptionBudget exists only with more than one replica, and the
// Service exposes the policy API (8083) and the authorization API (8084).
func TestChartPolicyServiceReplicas(t *testing.T) {
	tests := []struct {
		name    string
		values  string
		wantPDB bool
	}{
		{name: "default", values: "", wantPDB: true},
		{name: "one replica", values: "policyService:\n  replicas: 1\n", wantPDB: false},
		{name: "budget disabled", values: "policyService:\n  podDisruptionBudget:\n    enabled: false\n", wantPDB: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := renderPolicyService(t, tt.values)
			if got.pdbRendered != tt.wantPDB {
				t.Errorf("PodDisruptionBudget rendered = %v, want %v", got.pdbRendered, tt.wantPDB)
			}
			if tt.wantPDB && got.minAvailable != 1 {
				t.Errorf("minAvailable = %d, want 1", got.minAvailable)
			}
			if got.readinessPort != 8083 || got.livenessPort != 8084 {
				t.Errorf("readiness port %d, liveness port %d", got.readinessPort, got.livenessPort)
			}
			for _, port := range []int32{80, 8084} {
				if !slices.Contains(got.servicePorts, port) {
					t.Errorf("Service ports = %v, want %d", got.servicePorts, port)
				}
			}
		})
	}
}
