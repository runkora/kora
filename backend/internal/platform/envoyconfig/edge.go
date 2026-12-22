package envoyconfig

import (
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation"
)

// Edge carries the ordered public paths from the chart. Upstream destinations
// must resolve to a known cluster in the platform namespace.
type Edge struct {
	APIHost      string      `json:"apiHost"`
	FrontendHost string      `json:"frontendHost"`
	Routes       []EdgeRoute `json:"routes"`
	TLS          bool        `json:"tls"`
	Terminated   bool        `json:"terminated"`
}

// EdgeRoute represents one exact path or prefix, in first-match order.
type EdgeRoute struct {
	Exact   string `json:"exact"`
	Prefix  string `json:"prefix"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Rewrite string `json:"rewrite"`
	Timeout string `json:"timeout"`
	Deny    bool   `json:"deny"`
}

func (b *builder) publicRoute(r EdgeRoute) (object, error) {
	if (r.Exact == "") == (r.Prefix == "") {
		return nil, errors.New("expected one match per edge route")
	}
	match := object{"path": r.Exact}
	if r.Prefix != "" {
		match = object{"prefix": r.Prefix}
	}
	if r.Deny {
		return reject(match), nil
	}
	for _, s := range b.services() {
		if s.host(b.SystemNamespace) != r.Host || s.port != r.Port {
			continue
		}
		result := route(match, s.id())
		action := result["route"].(object)
		if r.Rewrite != "" {
			action["prefix_rewrite"] = r.Rewrite
		}
		if r.Timeout != "" {
			action["timeout"] = r.Timeout
		}
		return result, nil
	}
	return nil, fmt.Errorf("unrecognized edge destination %s:%d", r.Host, r.Port)
}

func reject(match object) object {
	return object{"match": match, "direct_response": object{
		"status": 404, "body": object{"inline_string": `{"code":"not_found","message":"not found"}`},
	}}
}

func (b *builder) edge() error {
	e := b.Edge
	if b.Component != "ingress-gateway" || e.APIHost == e.FrontendHost || len(e.Routes) == 0 || e.TLS && e.Terminated ||
		len(validation.IsDNS1123Subdomain(e.APIHost)) > 0 || len(validation.IsDNS1123Subdomain(e.FrontendHost)) > 0 {
		return errors.New("invalid ingress configuration")
	}
	// The service dispatcher decodes paths. Refuse encoded API path segments
	// before matching public prefixes against protected internal paths.
	routes := objects{reject(object{"safe_regex": object{"regex": "/.*%.*"}})}
	for _, r := range e.Routes {
		rendered, err := b.publicRoute(r)
		if err != nil {
			return err
		}
		routes = append(routes, rendered)
	}
	api := host("api", []string{e.APIHost}, routes...)
	frontend := host("frontend", []string{e.FrontendHost}, through("kora-frontend-80"))
	frontend["typed_per_filter_config"] = object{
		"envoy.filters.http.ext_authz": typed("extensions.filters.http.ext_authz.v3.ExtAuthzPerRoute", object{"disabled": true}),
	}
	authz := filter("ext_authz", "ExtAuthz", object{
		"grpc_service": grpc("kora-opa-gateway-9191"), "failure_mode_allow": false, "transport_api_version": "V3",
	})
	edge := manager("edge", objects{api, frontend}, objects{authz}, false)
	conf := edge["typed_config"].(object)
	conf["use_remote_address"] = true
	conf["forward_client_cert_details"] = "SANITIZE"
	conf["preserve_external_request_id"] = false
	routeConfig := conf["route_config"].(object)
	// The public port may differ from the listener port. Keep the authority
	// intact for the frontend and match the configured DNS name.
	routeConfig["ignore_port_in_host_matching"] = true
	routeConfig["request_headers_to_remove"] = []string{"traceparent", "tracestate", "x-forwarded-client-cert", "x-forwarded-host", "x-envoy-original-path"}
	if e.Terminated {
		routeConfig["request_headers_to_add"] = objects{{
			"header": object{"key": "x-forwarded-proto", "value": "https"}, "append_action": "OVERWRITE_IF_EXISTS_OR_ADD",
		}}
	}
	if e.TLS {
		secure := chain(edge)
		secure["transport_socket"] = object{
			"name": "envoy.transport_sockets.tls",
			"typed_config": typed("extensions.transport_sockets.tls.v3.DownstreamTlsContext", object{
				"common_tls_context": object{
					"alpn_protocols": []string{"h2", "http/1.1"},
					"tls_certificates": objects{{
						"certificate_chain": object{"filename": "/etc/kora/public/tls.crt"},
						"private_key":       object{"filename": "/etc/kora/public/tls.key"},
					}},
				},
			}),
		}
		b.listeners = append(b.listeners, listener("https", anyIP, 8443, objects{secure}))
		domains := []string{e.APIHost, e.FrontendHost}
		redirect := host("redirect", domains, object{"match": object{"prefix": "/"}, "redirect": object{"https_redirect": true}})
		edge = manager("redirect", objects{redirect}, nil, false)
		edge["typed_config"].(object)["route_config"].(object)["ignore_port_in_host_matching"] = true
	}
	b.listeners = append(b.listeners, listener("http", anyIP, 8180, objects{chain(edge)}))
	return nil
}
