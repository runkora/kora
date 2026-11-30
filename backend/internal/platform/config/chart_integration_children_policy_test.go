package config_test

import "testing"

// GitHub and Slack trigger sources and GitHub App connections are admitted
// only as an Integration's child. Every other source and connection is admitted as before.
func TestChartIntegrationChildrenPolicy(t *testing.T) {
	allowed := admissionPolicyIn(t, "templates/operator/integration-children-policy.yaml", "kora-integration-children")

	owner := func(kind, apiVersion, name string, controller any) map[string]any {
		ref := map[string]any{"kind": kind, "apiVersion": apiVersion, "name": name, "uid": "u-1"}
		if controller != nil {
			ref["controller"] = controller
		}
		return ref
	}
	integration := owner("Integration", "runkora.io/v1alpha1", "github-example-org", true)
	resource := func(spec map[string]any, refs ...map[string]any) map[string]any {
		meta := map[string]any{"name": "github-example-org"}
		if len(refs) > 0 {
			list := make([]any, len(refs))
			for i, r := range refs {
				list[i] = r
			}
			meta["ownerReferences"] = list
		}
		return map[string]any{"metadata": meta, "spec": spec}
	}
	source := func(provider string, refs ...map[string]any) map[string]any {
		return resource(map[string]any{"provider": provider}, refs...)
	}
	connection := func(adapter string, refs ...map[string]any) map[string]any {
		return resource(map[string]any{"adapter": adapter}, refs...)
	}
	deleting := func(obj map[string]any) map[string]any {
		obj["metadata"].(map[string]any)["deletionTimestamp"] = "2026-12-01T00:00:00Z"
		return obj
	}

	tests := []struct {
		name, kind, op string
		obj            map[string]any
		want           bool
	}{
		{"standalone github source", "TriggerSource", "CREATE", source("github"), false},
		{"standalone slack source", "TriggerSource", "CREATE", source("slack"), false},
		{"update of a standalone github source", "TriggerSource", "UPDATE", source("github"), false},
		{"github source an Integration projects", "TriggerSource", "CREATE", source("github", integration), true},
		{"slack source an Integration projects", "TriggerSource", "UPDATE", source("slack", integration), true},
		{"alertmanager source", "TriggerSource", "CREATE", source("alertmanager"), true},
		{"generic webhook source", "TriggerSource", "CREATE", source("generic"), true},
		{"standalone github_app connection", "Connection", "CREATE", connection("github_app"), false},
		{"update of a standalone github_app connection", "Connection", "UPDATE", connection("github_app"), false},
		{"github_app connection an Integration projects", "Connection", "CREATE", connection("github_app", integration), true},
		{"apikey connection", "Connection", "CREATE", connection("apikey"), true},
		{"kubernetes connection", "Connection", "CREATE", connection("kubernetes"), true},
		{"owner that is not the controller", "TriggerSource", "CREATE", source("github", owner("Integration", "runkora.io/v1alpha1", "github-example-org", nil)), false},
		{"owner with controller false", "Connection", "CREATE", connection("github_app", owner("Integration", "runkora.io/v1alpha1", "github-example-org", false)), false},
		{"owner of another kind", "TriggerSource", "CREATE", source("github", owner("ConfigMap", "v1", "github-example-org", true)), false},
		{"Integration kind of another group", "TriggerSource", "CREATE", source("slack", owner("Integration", "example.com/v1", "github-example-org", true)), false},
		{"owner under another name", "Connection", "CREATE", connection("github_app", owner("Integration", "runkora.io/v1alpha1", "other", true)), false},
		{"a second owner beside the Integration", "TriggerSource", "CREATE", source("github", owner("ConfigMap", "v1", "x", nil), integration), true},
		{"standalone github source being deleted", "TriggerSource", "UPDATE", deleting(source("github")), true},
		{"standalone github_app connection being deleted", "Connection", "UPDATE", deleting(connection("github_app")), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := admission{op: tc.op, kind: tc.kind, obj: tc.obj}
			if tc.op == "UPDATE" {
				a.oldObj = tc.obj
			}
			if got := allowed(a); got != tc.want {
				t.Errorf("admitted = %v, want %v", got, tc.want)
			}
		})
	}
}
