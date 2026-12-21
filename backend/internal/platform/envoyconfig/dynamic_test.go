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
			if up["auto_san_validation"] != true || up["override_auto_sni_header"] != peerHeader || opts["common_http_protocol_options"].(object)["max_requests_per_connection"] != 1 {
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
	both := run["permissions"].(objects)[0]["and_rules"].(object)["rules"].(objects)
	pattern := func(rule object) *regexp.Regexp {
		return regexp.MustCompile("^(" + rule["url_path"].(object)["path"].(object)["safe_regex"].(object)["regex"].(string) + ")$")
	}
	prefix := pattern(both[0])
	allowed := pattern(both[1]["not_rule"].(object))
	encoded := pattern(policies["encoded"].(object)["permissions"].(objects)[0])
	for path, denied := range map[string]bool{
		"/run/abc/internal/v1/blobs":           false,
		"/run/abc/extra/internal/v1/blobs":     true,
		"/run/abc/internal/v1/blobs/":          true,
		"/run/abc/internal/v1/other":           true,
		"/r%75n/abc/internal/v1/other":         true,
		"/public/../run/abc/internal/v1/other": true,
	} {
		if got := encoded.MatchString(path) || prefix.MatchString(path) && !allowed.MatchString(path); got != denied {
			t.Errorf("unexpected denial for %s: %t", path, got)
		}
	}
}
