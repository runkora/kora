package envoyconfig

import (
	"bytes"
	"regexp"
	"testing"
)

func TestDynamicRoutesPinOnePeerPerRequest(t *testing.T) {
	for role, name := range map[string]string{agents: "session", "tool-gateway": "tenant-mcp"} {
		b := &builder{Config: workload(role)}
		b.outbound()
		found := false
		for _, c := range b.clusters {
			if c["type"] != "ORIGINAL_DST" {
				continue
			}
			if c["name"] != name || found {
				t.Fatalf("unexpected dynamic cluster: %v", c)
			}
			found = true
			opts := c["typed_extension_protocol_options"].(object)["envoy.extensions.upstreams.http.v3.HttpProtocolOptions"].(object)
			up := opts["upstream_http_protocol_options"].(object)
			if up["auto_san_validation"] != true || up["override_auto_sni_header"] != PeerHeader || opts["common_http_protocol_options"].(object)["max_requests_per_connection"] != 1 {
				t.Fatalf("missing TLS pin on %s", name)
			}
			if (c["original_dst_lb_config"] != nil) != (role == "tool-gateway") {
				t.Fatalf("unexpected address override on %s", name)
			}
		}
		if !found {
			t.Fatalf("missing cluster %s", name)
		}
	}
	for _, role := range []string{agents, "tool-gateway", SessionManager, Sandbox, identity} {
		data := mustRender(t, workload(role))
		if bytes.Contains(data, []byte("/run/kora/mcp/peer.sock")) != (role == "tool-gateway") {
			t.Fatalf("unexpected MCP routing for %s", role)
		}
		if role == agents && (!bytes.Contains(data, []byte("headers:remove")) || !bytes.Contains(data, []byte("spiffe://test.internal/tenant/")) || bytes.Contains(data, []byte("pool"))) {
			t.Fatalf("missing bound agent identity derivation for %s", role)
		}
	}
}

func TestSkillsRunRestrictions(t *testing.T) {
	b := &builder{Config: workload("skills-service")}
	secure := b.application(8098)[0]["filters"].(objects)[0]["typed_config"].(object)
	if secure["normalize_path"] != false {
		t.Fatal("request path normalized before escape checks")
	}
	rules := secure["http_filters"].(objects)[0]["typed_config"].(object)["rules"].(object)
	policies := rules["policies"].(object)
	run := policies["run"].(object)
	if rules["action"] != "DENY" || run["principals"].(objects)[0]["any"] != true {
		t.Fatal("expected denial for every principal")
	}
	permission := run["permissions"].(objects)[0]
	encoded := policies["encoded"].(object)["permissions"].(objects)[0]
	for path, denied := range map[string]bool{
		"/run/abc/internal/v1/blobs":           false,
		"/run/abc/extra/internal/v1/blobs":     true,
		"/run/abc/internal/v1/blobs/":          true,
		"/run/abc/internal/v1/other":           true,
		"/r%75n/abc/internal/v1/other":         true,
		"/public/../run/abc/internal/v1/other": true,
	} {
		if got := matchesPath(encoded, path) || matchesPath(permission, path); got != denied {
			t.Errorf("unexpected denial for %s: %t", path, got)
		}
	}
}

// Evaluate the URL permissions in a rendered policy using Envoy's full match.
func matchesPath(rule object, path string) bool {
	if except, ok := rule["not_rule"].(object); ok {
		return !matchesPath(except, path)
	}
	if all, ok := rule["and_rules"].(object); ok {
		for _, r := range all["rules"].(objects) {
			if !matchesPath(r, path) {
				return false
			}
		}
		return true
	}
	pattern := rule["url_path"].(object)["path"].(object)["safe_regex"].(object)["regex"].(string)
	return regexp.MustCompile("^(" + pattern + ")$").MatchString(path)
}

func TestInboundPolicies(t *testing.T) {
	for _, tt := range []struct {
		component, name, restricted, exception string
		callers                                []string
	}{
		{policy, "gateway-bundle", "/api/v1/policy/bundles/gateway", "/api/v1/policy/bundles/a", []string{opa}},
		{"kora-events", "event-stream", "/internal/stream", "/api/v1/events", []string{agents, "kora-triggers"}},
		{"kora-triggers", "trigger-api", "/api/v1/triggers", "/api/v1/internal/declared/a", []string{"frontend", "kora-mcp", "ingress-gateway"}},
		{policy, "declared", "/api/v1/internal/declared/policyroles", "/api/v1/policy/roles", []string{"operator"}},
		{"inference-gateway", "declared", "/v1/internal/declared/virtualmodels", "/v1/models", []string{"operator"}},
		{"skills-service", "declared", "/internal/declared/bundles", "/internal/v1/bundles", []string{"operator"}},
		{"kora-triggers", "declared", "/api/v1/internal/declared/a", "/api/v1/triggers", []string{"operator"}},
		{"inference-gateway", "run", "/run/a/internal/secret", "/run/a/v1/messages", []string{"kora-mcp"}},
		{egress, "mint", "/api/v1/internal/mint", "/health", []string{"tool-gateway", "kora-triggers"}},
		{"skills-service", "skills", "/internal/v1/bundles", "/internal/v1/blobs", []string{agents}},
		{agents, "declared", "/v1/internal/declared/a", "/v1/runs", []string{"operator"}},
		{identity, "run", "/run/a/private", "/api/v1/identity/exchange", []string{"kora-mcp"}},
	} {
		t.Run(tt.component+"/"+tt.name, func(t *testing.T) {
			c := workload(tt.component)
			rules := c.restrictions()[0]["typed_config"].(object)["rules"].(object)
			policy := rules["policies"].(object)[tt.name].(object)
			permission := policy["permissions"].(objects)[0]
			if rules["action"] != "DENY" || !matchesPath(permission, tt.restricted) || matchesPath(permission, tt.exception) {
				t.Fatalf("unexpected restriction %v", permission)
			}
			callers := policy["principals"].(objects)[0]["not_id"].(object)["or_ids"].(object)["ids"].(objects)
			if len(callers) != len(tt.callers) {
				t.Fatalf("unexpected allowed identities %v", callers)
			}
			for i, caller := range callers {
				if caller["authenticated"].(object)["principal_name"].(object)["exact"] != c.principal(tt.callers[i]) {
					t.Errorf("unexpected permitted caller %v", caller)
				}
			}
		})
	}
}
