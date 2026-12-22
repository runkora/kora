package envoyconfig

import "regexp"

// The gateway and its Envoy exchange these headers over a private socket.
const (
	PeerHeader       = "x-kora-expected-peer"
	MCPAddressHeader = "x-kora-mcp-address"
	MCPPeerSocket    = "/run/kora/mcp/peer.sock"
)

// A dynamic address is only a routing hint. Require both the workload role
// and the exact URI supplied by the trusted caller on every TLS connection.
func (b *builder) dynamicPeer(name, role string) object {
	pattern := "spiffe://" + regexp.QuoteMeta(b.TrustDomain) + "/tenant/[^/]+/" + role + "/[^/]+"
	cluster := b.cluster(name, nil, tlsContext(false, matcher(pattern)), false)
	opts := cluster["typed_extension_protocol_options"].(object)["envoy.extensions.upstreams.http.v3.HttpProtocolOptions"].(object)
	opts["upstream_http_protocol_options"] = object{"auto_san_validation": true, "override_auto_sni_header": PeerHeader}
	opts["common_http_protocol_options"].(object)["max_requests_per_connection"] = 1
	return cluster
}

// The scheduler sets the logical authority even when sessionmanager.PodAt
// dials a PodIP. A recycled IP must never receive another agent's work.
func (b *builder) sessionChain() object {
	b.dynamicPeer("session", "agent")
	script := `
function envoy_on_request(h)
  local headers = h:headers()
  headers:remove("` + PeerHeader + `")
  local agent, ns = string.match(headers:get(":authority") or "", "^([a-z0-9%-]+)%.([a-z0-9%-]+)%.svc%.cluster%.local:8090$")
  if not agent then
    h:respond({[":status"]="403"}, "invalid session authority")
    return
  end
  headers:add("` + PeerHeader + `", "spiffe://` + b.TrustDomain + `/tenant/" .. ns .. "/agent/" .. agent)
end`
	lua := filter("lua", "Lua", object{"default_source_code": object{"inline_string": script}})
	return chain(manager("session", objects{fallback("session", through("session"))}, objects{lua}, false))
}

// Only the trusted gateway process mounts this socket. It resolves each
// registered Service and checks any Integration address pin before dialing.
func (b *builder) tenantMCP() {
	const name = "tenant-mcp"
	cluster := b.dynamicPeer(name, "service")
	cluster["original_dst_lb_config"] = object{"use_http_header": true, "http_header_name": MCPAddressHeader}
	pattern := "spiffe://" + regexp.QuoteMeta(b.TrustDomain) + "/tenant/[a-z0-9-]+/service/[a-z0-9.-]+"
	match := object{"prefix": "/", "headers": objects{{"name": PeerHeader, "string_match": matcher(pattern)}}}
	h := manager(name, objects{fallback(name, route(match, name))}, nil, false)
	b.listeners = append(b.listeners, object{
		"name": name, "address": object{"pipe": object{"path": MCPPeerSocket, "mode": 0666}},
		"filter_chains": objects{chain(h)},
	})
}
