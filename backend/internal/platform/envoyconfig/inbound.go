package envoyconfig

import "strconv"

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
		b.listeners = append(b.listeners, listener("inbound", anyIP, 16006, chains, "original_dst", "tls_inspector"))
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
	b.cluster(target, socket(loopback, port), nil, b.Component == opa)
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
	if port == b.ConnectPort && b.Component == egress {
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

// Each rule denies a path to all identities except its explicit callers.
// The matcher uses the authenticated principal from TLS and the request path.
func (c Config) restrictions() objects {
	policies := object{}
	deny := func(key, path string, allow ...string) {
		var callers objects
		for _, principal := range allow {
			callers = append(callers, object{"authenticated": object{"principal_name": object{"exact": c.principal(principal)}}})
		}
		policies[key] = object{
			"principals":  objects{{"not_id": object{"or_ids": object{"ids": callers}}}},
			"permissions": objects{{"url_path": object{"path": matcher(path)}}},
		}
	}
	const run = "/run/.*"
	const declared = "(/api/v1|/v1)?/internal/declared(/.*)?"
	switch c.Component {
	case agents, policy, "kora-triggers", "inference-gateway", "skills-service":
		deny("declared", declared, "operator")
	}
	switch c.Component {
	case agents, policy, "kora-triggers", identity, "kora-events":
		deny("run", run, "kora-mcp")
	case "inference-gateway":
		deny("run", run, "kora-mcp")
		policies["run"].(object)["permissions"] = objects{{"and_rules": object{"rules": objects{
			{"url_path": object{"path": matcher(run)}},
			{"not_rule": object{"url_path": object{"path": matcher("/run/[^/]+/v1/(messages|chat/completions|responses|embeddings|systemone|models)")}}},
		}}}}
	}
	switch c.Component {
	case policy:
		deny("gateway-bundle", "(.*/)?api/v1/policy/bundles/gateway/?", opa)
	case "kora-events":
		deny("event-stream", "/internal/.*", agents, "kora-triggers")
	case "skills-service":
		policies["run"] = object{
			"principals": objects{{"any": true}},
			"permissions": objects{{"and_rules": object{"rules": objects{
				{"url_path": object{"path": matcher(run)}},
				{"not_rule": object{"url_path": object{"path": matcher("/run/[^/]+/internal/v1/blobs")}}},
			}}}},
		}
		deny("skills", "/internal/v1/.*", agents)
		policies["skills"].(object)["permissions"] = objects{{"and_rules": object{"rules": objects{
			{"url_path": object{"path": matcher("/internal/v1/.*")}},
			{"not_rule": object{"url_path": object{"path": object{"exact": "/internal/v1/blobs"}}}},
		}}}}
	case egress:
		deny("mint", "/api/v1/internal/.*", "tool-gateway", "kora-triggers")
	case "kora-triggers":
		deny("trigger-api", "/.*", "frontend", "kora-mcp", "ingress-gateway")
		policies["trigger-api"].(object)["permissions"] = objects{{"not_rule": object{"url_path": object{"path": matcher("/api/v1/internal/declared/.*")}}}}
	}
	if len(policies) == 0 {
		return nil
	}
	// Reject escapes, backslashes and dot segments before service dispatch.
	policies["encoded"] = object{
		"principals":  objects{{"any": true}},
		"permissions": objects{{"url_path": object{"path": matcher(`/.*[%\\].*|/(.*/)?[.]{1,2}(/.*)?`)}}},
	}
	return objects{filter("rbac", "RBAC", object{"rules": object{"action": "DENY", "policies": policies}})}
}
