package envoyconfig

import (
	"strconv"

	"github.com/runkora/kora/backend/internal/platform/ports"
)

func (b *builder) inbound() {
	var chains objects
	switch b.Component {
	case SessionManager:
		chains = b.application(8090)
	case TenantService:
		chains = b.application(b.MCPPort)
	case "operator":
		chains = b.application(8081)
	default:
		for _, s := range b.services() {
			if s.component == b.Component {
				chains = append(chains, b.application(s.target)...)
			}
		}
	}
	if len(chains) > 0 {
		b.listeners = append(b.listeners, listener("inbound", anyIP, ports.CaptureInbound, chains, "original_dst", "tls_inspector"))
	}
}

func (c Config) peers() objects {
	switch c.Component {
	case SessionManager:
		return objects{{"exact": c.principal(agents)}}
	case TenantService, "kora-slack-mcp":
		return objects{{"exact": c.principal("tool-gateway")}}
	case opa, "frontend":
		return objects{{"exact": c.principal("ingress-gateway")}}
	case "kora-triggers":
		return objects{
			{"exact": c.principal("operator")}, {"exact": c.principal("kora-mcp")},
			{"exact": c.principal("frontend")}, {"exact": c.principal("ingress-gateway")},
		}
	case identity, policy, agents, "inference-gateway", "tool-gateway", "skills-service", egress:
		return objects{{"prefix": c.principal("")}, {"prefix": "spiffe://" + c.TrustDomain + "/tenant/"}}
	default:
		return objects{{"prefix": c.principal("")}}
	}
}

func (b *builder) application(port int) objects {
	target := "app-" + strconv.Itoa(port)
	app := b.cluster(target, socket(loopback, port), nil, b.Component == opa)
	// Session and policy endpoints reserve 127.0.0.1 for in-pod callers.
	app["upstream_bind_config"] = object{"source_address": socket("127.0.0.6", 0)["socket_address"]}
	var probes objects
	paths := []string{"/health", "/healthz"}
	switch b.Component {
	case "frontend":
		paths = []string{"/api/health"}
	case "operator":
		paths = []string{"/healthz", "/readyz"}
	}
	for _, p := range paths {
		probes = append(probes, route(get(p), target))
	}
	health := chain(manager("probe-"+target, objects{fallback("probe", probes...)}, nil, false))
	health["filter_chain_match"] = object{"destination_port": port, "transport_protocol": "raw_buffer"}
	if b.Component == "operator" {
		return objects{health}
	}
	routes := objects{through(target)}
	if port == ports.EgressGatewayCONNECT && b.Component == egress {
		routes = objects{connectRoute(target)}
	}
	restrictions := b.restrictions()
	h := manager(target, objects{fallback(target, routes...)}, restrictions, true)
	if len(restrictions) != 0 {
		// Check the raw path in RBAC before normalization can hide escapes.
		h["typed_config"].(object)["normalize_path"] = false
	}
	inbound := chain(h)
	inbound["filter_chain_match"] = object{"destination_port": port, "transport_protocol": "tls"}
	inbound["transport_socket"] = tlsContext(true, b.peers()...)
	return objects{inbound, health}
}

func pathRule(pattern string) object {
	return object{"url_path": object{"path": matcher(pattern)}}
}

func notPath(pattern string) object {
	return object{"not_rule": pathRule(pattern)}
}

func pathExcept(pattern, exception string) object {
	return object{"and_rules": object{"rules": objects{pathRule(pattern), notPath(exception)}}}
}

// Each rule denies a path to all identities except its explicit callers.
// The matcher uses the authenticated principal from TLS and the request path.
func (c Config) restrictions() objects {
	policies := object{}
	deny := func(key string, permission object, allow ...string) {
		principal := object{"any": true}
		if len(allow) > 0 {
			var callers objects
			for _, component := range allow {
				callers = append(callers, object{"authenticated": object{"principal_name": object{"exact": c.principal(component)}}})
			}
			principal = object{"not_id": object{"or_ids": object{"ids": callers}}}
		}
		policies[key] = object{"principals": objects{principal}, "permissions": objects{permission}}
	}
	const run = "/run/.*"
	switch c.Component {
	case agents, policy, "kora-triggers", "inference-gateway", "skills-service":
		deny("declared", pathRule("(/api/v1|/v1)?/internal/declared(/.*)?"), "operator")
	}
	switch c.Component {
	case agents, policy, "kora-triggers", identity, "kora-events":
		deny("run", pathRule(run), "kora-mcp")
	case "inference-gateway":
		deny("run", pathExcept(run, "/run/[^/]+/v1/(messages|chat/completions|responses|embeddings|systemone|models)"), "kora-mcp")
	}
	switch c.Component {
	case policy:
		deny("gateway-bundle", pathRule("(.*/)?api/v1/policy/bundles/gateway/?"), opa)
	case "kora-events":
		deny("event-stream", pathRule("/internal/.*"), agents, "kora-triggers")
	case "skills-service":
		deny("run", pathExcept(run, "/run/[^/]+/internal/v1/blobs"))
		deny("skills", pathExcept("/internal/v1/.*", "/internal/v1/blobs"), agents)
	case egress:
		deny("mint", pathRule("/api/v1/internal/.*"), "tool-gateway", "kora-triggers")
	case "kora-triggers":
		deny("trigger-api", notPath("/api/v1/internal/declared/.*"), "frontend", "kora-mcp", "ingress-gateway")
	}
	if len(policies) == 0 {
		return nil
	}
	// Reject escapes, backslashes and dot segments before service dispatch.
	deny("encoded", pathRule(`/.*[%\\].*|/(.*/)?[.]{1,2}(/.*)?`))
	return objects{filter("rbac", "RBAC", object{"rules": object{"action": "DENY", "policies": policies}})}
}
