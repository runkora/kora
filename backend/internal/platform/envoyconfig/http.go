package envoyconfig

const (
	connect    = "CONNECT"
	exchange   = "/api/v1/identity/exchange"
	delegation = "/api/v1/identity/delegation/run/"
	bundle     = "/api/v1/policy/bundles/"
	jwks       = "/api/v1/identity/.well-known/jwks.json"
	adminPipe  = "/tmp/envoy/admin.sock"
)

func filter(name, typ string, config object) object {
	return object{"name": "envoy.filters.http." + name, "typed_config": typed("extensions.filters.http."+name+".v3."+typ, config)}
}

func manager(name string, vhosts objects, filters objects, inbound bool) object {
	conf := object{
		"stat_prefix":    name,
		"normalize_path": true, "merge_slashes": true,
		"path_with_escaped_slashes_action": "REJECT_REQUEST",
		"route_config":                     object{"name": name, "virtual_hosts": vhosts},
		"http_filters":                     append(filters, filter("router", "Router", object{})),
		"upgrade_configs":                  objects{{"upgrade_type": "websocket"}, {"upgrade_type": connect, "enabled": false}},
		"common_http_protocol_options":     object{"max_connection_duration": "300s", "max_stream_duration": "3600s"},
	}
	if inbound {
		conf["forward_client_cert_details"] = "SANITIZE_SET"
		conf["set_current_client_cert_details"] = object{"uri": true}
	}
	return netFilter("http_connection_manager", "HttpConnectionManager", conf)
}

func route(match object, cluster string) object {
	return object{"match": match, "route": object{"cluster": cluster, "timeout": "0s"}}
}

func through(cluster string) object { return route(object{"prefix": "/"}, cluster) }

func connectRoute(cluster string) object {
	r := route(object{"connect_matcher": object{}}, cluster)
	r["route"].(object)["upgrade_configs"] = objects{{"upgrade_type": connect}}
	return r
}

func host(name string, domains []string, routes ...object) object {
	return object{"name": name, "domains": domains, "routes": routes}
}

func fallback(name string, routes ...object) object { return host(name, []string{"*"}, routes...) }

func get(path string) object {
	return object{"path": path, "headers": objects{{"name": ":method", "string_match": object{"exact": "GET"}}}}
}

func (b *builder) health() {
	b.cluster("admin", pipe(adminPipe), nil, false)
	r := route(get("/healthz/ready"), "admin")
	r["route"].(object)["prefix_rewrite"] = "/ready"
	h := manager("ready", objects{fallback("ready", r)}, nil, false)
	b.listeners = append(b.listeners, listener("ready", anyIP, 15021, objects{chain(h)}))
}

func grpc(cluster string) object {
	return object{"envoy_grpc": object{"cluster_name": cluster}, "timeout": "2s"}
}

func enforcement() objects {
	return objects{
		filter("ext_proc", "ExternalProcessor", object{
			"failure_mode_allow": false, "grpc_service": grpc("id-proxy"), "message_timeout": "2s",
			"processing_mode": object{"request_header_mode": "SEND", "response_header_mode": "SKIP"},
		}),
		filter("ext_authz", "ExtAuthz", object{
			"failure_mode_allow": false, "grpc_service": grpc("opa"), "transport_api_version": "V3",
		}),
	}
}

// Only GETs for public keys and policy bundles can initialize OPA. The policy
// service checks the workload certificate against the requested bundle.
func bootstrapRoute(match object, cluster string) object {
	r := route(match, cluster)
	r["typed_per_filter_config"] = object{
		"envoy.filters.http.ext_proc":  typed("extensions.filters.http.ext_proc.v3.ExtProcPerRoute", object{"disabled": true}),
		"envoy.filters.http.ext_authz": typed("extensions.filters.http.ext_authz.v3.ExtAuthzPerRoute", object{"disabled": true}),
	}
	return r
}
