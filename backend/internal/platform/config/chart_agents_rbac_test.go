package config_test

import (
	"slices"
	"strings"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// agentsClusterRoleVerbs renders the chart and returns the kora-agents ClusterRole's verbs on group/resource.
func agentsClusterRoleVerbs(t *testing.T, group, resource string) []string {
	t.Helper()
	out := renderChart(t, "{}\n")
	var role rbacv1.ClusterRole
	for doc := range strings.SplitSeq(out, "\n---\n") {
		if strings.Contains(doc, "kind: ClusterRole\n") && strings.Contains(doc, "name: kora-agents\n") {
			if err := yaml.Unmarshal([]byte(doc), &role); err != nil {
				t.Fatal(err)
			}
		}
	}
	var verbs []string
	for _, r := range role.Rules {
		if slices.Contains(r.APIGroups, group) && slices.Contains(r.Resources, resource) {
			verbs = append(verbs, r.Verbs...)
		}
	}
	slices.Sort(verbs)
	return verbs
}

// kora-agents creates sandbox pods, watches the bound and pool pods into its
// caches, patches a pool pod's labels to bind it and deletes a bound pod to
// drain it (docs/adr/2026-11-22-agent-cold-tier.md).
func TestChartAgentsClusterRoleGrantsPodVerbs(t *testing.T) {
	verbs := agentsClusterRoleVerbs(t, "", "pods")
	for _, want := range []string{"get", "list", "watch", "create", "delete", "patch"} {
		if !slices.Contains(verbs, want) {
			t.Errorf("kora-agents ClusterRole pod verbs = %v, missing %q", verbs, want)
		}
	}
}

// kora-agents only deletes what an earlier release created for each agent: its StatefulSet, HPA and
// PodDisruptionBudget (docs/adr/2026-11-22-agent-cold-tier.md).
func TestChartAgentsClusterRoleRetiresStatefulSets(t *testing.T) {
	for _, r := range []struct{ group, resource string }{
		{"apps", "statefulsets"}, {"autoscaling", "horizontalpodautoscalers"}, {"policy", "poddisruptionbudgets"},
	} {
		if got := agentsClusterRoleVerbs(t, r.group, r.resource); !slices.Equal(got, []string{"delete"}) {
			t.Errorf("%s verbs = %v, want [delete]", r.resource, got)
		}
	}
	if got := agentsClusterRoleVerbs(t, "apps", "statefulsets/scale"); len(got) != 0 {
		t.Errorf("statefulsets/scale verbs = %v, want none", got)
	}
}

// The scaler checks at least one agent at a time.
func TestChartScalerConcurrencyBound(t *testing.T) {
	out, err := helmTemplate(t, "agents:\n  scheduling: {scalerConcurrency: 0}\n")
	if err == nil || !strings.Contains(out, "scalerConcurrency") {
		t.Errorf("scalerConcurrency 0: render err = %v, want the bound check to fail it", err)
	}
}

// minReplicas needs at least one pod and at most maxReplicas.
func TestChartMinReplicasBounds(t *testing.T) {
	for _, v := range []string{"{minReplicas: 0}", "{minReplicas: -1}", "{minReplicas: 11}", "{minReplicas: 3, maxReplicas: 2}"} {
		out, err := helmTemplate(t, "agents:\n  scheduling: "+v+"\n")
		if err == nil || !strings.Contains(out, "minReplicas must be at least 1 and at most maxReplicas") {
			t.Errorf("%s: render err = %v, want the bounds check to fail it", v, err)
		}
	}
	for _, v := range []string{"{minReplicas: 10}", "{minReplicas: 12, maxReplicas: 20}"} {
		if _, err := helmTemplate(t, "agents:\n  scheduling: "+v+"\n"); err != nil {
			t.Errorf("%s: render err = %v, want it accepted", v, err)
		}
	}
}

// kora-agents reconciles each tenant's pool Deployment, watches it for its current template, and reads a
// pool pod's ReplicaSet before the bind (docs/adr/2026-11-22-agent-cold-tier.md).
func TestChartAgentsClusterRolePoolDeployments(t *testing.T) {
	if got := agentsClusterRoleVerbs(t, "apps", "deployments"); !slices.Equal(got, []string{"create", "get", "list", "update", "watch"}) {
		t.Errorf("deployments verbs = %v, want [create get list update watch]", got)
	}
	if got := agentsClusterRoleVerbs(t, "apps", "replicasets"); !slices.Equal(got, []string{"get"}) {
		t.Errorf("replicasets verbs = %v, want [get]", got)
	}
}

func TestChartPoolSizeBounds(t *testing.T) {
	if out, err := helmTemplate(t, "agents:\n  pool: {size: -1}\n"); err == nil || !strings.Contains(out, "agents.pool.size must be at least 0") {
		t.Errorf("size -1: render err = %v, want the bounds check to fail it", err)
	}
	if _, err := helmTemplate(t, "agents:\n  pool: {size: 0}\n"); err != nil {
		t.Errorf("size 0: render err = %v, want it accepted", err)
	}
}

// kora-agents writes the tenant's use of each limit into the status of its KoraTenant. Its role holds patch on
// the status subresource and get on the resource, and no verb on the spec. Patch on the subresource reaches every
// status field, the operator's phase and conditions included, which the ADR accepts
// (docs/adr/2026-12-07-tenant-limits-placement-and-usage.md).
func TestChartAgentsClusterRolePatchesKoraTenantStatus(t *testing.T) {
	if got := agentsClusterRoleVerbs(t, "runkora.io", "koratenants/status"); !slices.Equal(got, []string{"patch"}) {
		t.Errorf("koratenants/status verbs = %v, want [patch]", got)
	}
	if got := agentsClusterRoleVerbs(t, "runkora.io", "koratenants"); !slices.Equal(got, []string{"get"}) {
		t.Errorf("koratenants verbs = %v, want [get]", got)
	}
}

// authPolicyRule is the part of an Istio AuthorizationPolicy rule the caller tests read.
type authPolicyRule struct {
	From []struct {
		Source struct {
			Principals    []string `json:"principals"`
			NotPrincipals []string `json:"notPrincipals"`
		} `json:"source"`
	} `json:"from"`
	To []struct {
		Operation struct {
			Paths []string `json:"paths"`
		} `json:"operation"`
	} `json:"to"`
}

// authPolicyRules renders the chart with the mesh policies on and returns the rules of the named
// AuthorizationPolicy.
func authPolicyRules(t *testing.T, name string) []authPolicyRule {
	t.Helper()
	out := renderChart(t, "platform:\n  spiffe:\n    enabled: true\n")
	for doc := range strings.SplitSeq(out, "\n---\n") {
		if !strings.Contains(doc, "kind: AuthorizationPolicy\n") || !strings.Contains(doc, "  name: "+name+"\n") {
			continue
		}
		var policy struct {
			Spec struct {
				Rules []authPolicyRule `json:"rules"`
			} `json:"spec"`
		}
		if err := yaml.Unmarshal([]byte(doc), &policy); err != nil {
			t.Fatal(err)
		}
		return policy.Spec.Rules
	}
	t.Fatalf("AuthorizationPolicy %s is not rendered", name)
	return nil
}

// ruleAdmits reports whether the rule lists the principal as a caller.
func (r authPolicyRule) ruleAdmits(principal string) bool {
	for _, f := range r.From {
		if slices.ContainsFunc(f.Source.Principals, func(p string) bool { return strings.HasSuffix(p, principal) }) {
			return true
		}
	}
	return false
}

// policy-service refuses its usage count endpoint to every principal but kora-agents. The triggers caller
// allow-list admits kora-agents to the usage count path only: a rule that lists it beside the blanket
// callers would let it reach every triggers route.
func TestChartUsageCountCallers(t *testing.T) {
	// A request through the kora MCP carries a /run/{run_id} prefix that the services strip, so the deny rule names
	// the suffix form of each count path as well.
	for app, name := range map[string]string{"kora-policy-service": "roles", "kora-triggers": "triggers"} {
		rules := authPolicyRules(t, app+"-usage-counts")
		want := []string{"/api/v1/internal/usage/*", "*/api/v1/internal/usage/" + name}
		if len(rules) != 1 || len(rules[0].To) != 1 || !slices.Equal(rules[0].To[0].Operation.Paths, want) {
			t.Errorf("%s usage count rules = %+v, want one rule on paths %v", app, rules, want)
			continue
		}
		if np := rules[0].From[0].Source.NotPrincipals; len(np) != 1 || !strings.HasSuffix(np[0], "/system/kora-agents") {
			t.Errorf("%s usage count rule refuses all but %v, want kora-agents", app, np)
		}
	}

	const agents = "/system/kora-agents"
	var scoped bool
	for _, rule := range authPolicyRules(t, "kora-triggers-callers") {
		if !rule.ruleAdmits(agents) {
			continue
		}
		if len(rule.To) == 0 {
			t.Fatalf("a triggers rule admits kora-agents on every path: %+v", rule)
		}
		for _, to := range rule.To {
			if !slices.Equal(to.Operation.Paths, []string{"/api/v1/internal/usage/*"}) {
				t.Errorf("a triggers rule admits kora-agents on paths %v, want only the usage count path", to.Operation.Paths)
			}
		}
		scoped = true
	}
	if !scoped {
		t.Error("no triggers rule admits kora-agents to the usage count path")
	}
}
