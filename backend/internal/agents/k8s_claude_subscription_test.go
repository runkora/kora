package agents

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// sessionManagerEnv returns the session-manager container's env var by name.
func sessionManagerEnv(t *testing.T, ss []corev1.Container, name string) (corev1.EnvVar, bool) {
	t.Helper()
	for _, c := range ss {
		if c.Name != sessionManagerContainerName {
			continue
		}
		for _, e := range c.Env {
			if e.Name == name {
				return e, true
			}
		}
	}
	return corev1.EnvVar{}, false
}

// A named Secret mounts the token optionally, so a tenant without it still
// starts its agents. With none named, the pod gets no token.
func TestSessionManagerClaudeSubscriptionEnv(t *testing.T) {
	at := AgentType{Slug: "coder", TenantID: "acme"}

	p := podSecurityProvisioner()
	ss := p.buildSessionManagerStatefulSet(at, "kora-tenant-acme", podLabels(at))
	if _, ok := sessionManagerEnv(t, ss.Spec.Template.Spec.Containers, "CLAUDE_CODE_OAUTH_TOKEN"); ok {
		t.Error("CLAUDE_CODE_OAUTH_TOKEN set with no Secret named")
	}

	p.cfg.ClaudeSubscriptionSecret = "kora-claude-subscription"
	ss = p.buildSessionManagerStatefulSet(at, "kora-tenant-acme", podLabels(at))
	env, ok := sessionManagerEnv(t, ss.Spec.Template.Spec.Containers, "CLAUDE_CODE_OAUTH_TOKEN")
	if !ok {
		t.Fatal("CLAUDE_CODE_OAUTH_TOKEN not set")
	}
	ref := env.ValueFrom.SecretKeyRef
	if env.Value != "" || ref == nil || ref.Name != "kora-claude-subscription" || ref.Key != "token" || ref.Optional == nil || !*ref.Optional {
		t.Errorf("env = %+v, want an optional reference to kora-claude-subscription/token", env)
	}
	// The gateway settings stay: the session-manager drops them only when the token is present.
	if _, ok := sessionManagerEnv(t, ss.Spec.Template.Spec.Containers, "ANTHROPIC_BASE_URL"); !ok {
		t.Error("ANTHROPIC_BASE_URL removed from the pod")
	}
}
