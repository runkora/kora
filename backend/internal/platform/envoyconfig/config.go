// Package envoyconfig builds the standalone sidecar bootstrap for an admitted pod.
package envoyconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/runkora/kora/backend/internal/platform/ports"
)

// Config is the trusted workload classification from admission and the chart.
type Config struct {
	Edge            *Edge
	SystemNamespace string
	TrustDomain     string
	Component       string
	MCPPort         int
}

const (
	// SessionManager is also the role of a pool before binding.
	SessionManager = "session-manager"
	// Sandbox has outbound HTTP and no inbound application HTTP listener.
	Sandbox = "sandbox"
	// TenantService is an MCP server protected by the tool gateway boundary.
	TenantService  = "tenant-service"
	egress         = "egress-gateway"
	identity       = "identity"
	policy         = "policy-service"
	agents         = "kora-agents"
	opa            = "opa-gateway"
	loopback       = "127.0.0.1"
	anyIP          = "0.0.0.0"
	sds            = "/var/run/kora/sds/"
	internalTunnel = "broker-connect"
)

type service struct {
	component, name string
	port, target    int
}

func (c Config) services() []service {
	return []service{
		{identity, "kora-identity", 80, 8080},
		{agents, agents, 80, 8080},
		{"inference-gateway", "kora-inference-gateway", 80, 8081},
		{policy, "kora-policy-service", 80, 8083},
		{policy, "kora-policy-service", 8084, 8084},
		{egress, "kora-egress-gateway", ports.EgressGatewayCONNECT, ports.EgressGatewayCONNECT},
		{egress, "kora-egress-gateway", ports.EgressGatewayAdmin, ports.EgressGatewayAdmin},
		{"kora-mcp", "kora-mcp", 8095, 8095},
		{"tool-gateway", "kora-tool-gateway", 80, 8096},
		{"kora-triggers", "kora-triggers", 80, 8097},
		{"skills-service", "kora-skills-service", 8098, 8098},
		{"kora-events", "kora-events", 8099, 8099},
		{"kora-slack-mcp", "kora-slack-mcp", 8100, 8100},
		{"frontend", "kora-frontend", 80, 3000},
		{opa, "kora-opa-gateway", 9191, 9191},
	}
}

func (s service) id() string { return s.name + "-" + strconv.Itoa(s.port) }

// The chart, sessionmanager.PodAt and MCP registration use the same
// cluster.local DNS suffix. The SPIFFE trust domain is independent of DNS.
func (s service) host(ns string) string { return s.name + "." + ns + ".svc.cluster.local" }

func (s service) domains(ns string) []string {
	var domains []string
	for _, alias := range []string{s.name, s.name + "." + ns, s.name + "." + ns + ".svc", s.host(ns)} {
		if s.port == 80 {
			domains = append(domains, alias)
		}
		domains = append(domains, net.JoinHostPort(alias, strconv.Itoa(s.port)))
	}
	return domains
}

func (c Config) agent() bool { return c.Component == SessionManager || c.Component == Sandbox }

func (c Config) principal(component string) string {
	return "spiffe://" + c.TrustDomain + "/system/" + component
}

func (c Config) check() error {
	if (c.Component == "ingress-gateway") != (c.Edge != nil) {
		return errors.New("ingress config and workload role disagree")
	}
	if len(validation.IsDNS1123Label(c.SystemNamespace)) > 0 || len(validation.IsDNS1123Subdomain(c.TrustDomain)) > 0 {
		return errors.New("invalid system namespace or trust domain")
	}
	if c.Component == TenantService && (c.MCPPort < 1 || c.MCPPort > 65535) {
		return errors.New("MCP_PORT must be between 1 and 65535")
	}
	switch c.Component {
	case SessionManager, Sandbox, TenantService, "ingress-gateway", "operator":
		return nil
	}
	for _, svc := range c.services() {
		if c.Component == svc.component {
			return nil
		}
	}
	return fmt.Errorf("unknown workload component %q", c.Component)
}

type object = map[string]any
type objects = []object

// Render returns a complete bootstrap. No authentication material enters the
// bootstrap. Envoy reads secrets and trust roots through separate SDS files.
func Render(c Config) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	out := &builder{Config: c}
	out.health()
	if c.Edge != nil {
		if err := out.edge(); err != nil {
			return nil, err
		}
	}
	out.outbound()
	out.inbound()
	bootstrap := object{
		"node":             object{"id": c.Component, "cluster": c.Component},
		"static_resources": object{"clusters": out.clusters, "listeners": out.listeners},
		"admin":            object{"address": pipe(adminPipe)},
	}
	if c.agent() {
		bootstrap["bootstrap_extensions"] = objects{{"name": "envoy.bootstrap.internal_listener", "typed_config": typed("extensions.bootstrap.internal_listener.v3.InternalListener", object{})}}
	}
	b, err := json.Marshal(bootstrap)
	if err != nil {
		return nil, fmt.Errorf("encode Envoy bootstrap: %w", err)
	}
	return b, nil
}

type builder struct {
	Config
	listeners, clusters objects
}

func typed(t string, value object) object {
	value["@type"] = "type.googleapis.com/envoy." + t
	return value
}

func socket(ip string, port int) object {
	return object{"socket_address": object{"address": ip, "port_value": port}}
}

func pipe(path string) object { return object{"pipe": object{"path": path}} }

func (b *builder) cluster(name string, address object, tls object, h2 bool) object {
	cluster := object{"name": name, "type": "STATIC", "connect_timeout": "5s"}
	if address == nil {
		cluster["type"] = "ORIGINAL_DST"
		cluster["lb_policy"] = "CLUSTER_PROVIDED"
	} else {
		if s, ok := address["socket_address"].(object); ok && s["address"] != loopback {
			cluster["type"] = "STRICT_DNS"
		}
		cluster["load_assignment"] = object{"cluster_name": name, "endpoints": objects{{"lb_endpoints": objects{{"endpoint": object{"address": address}}}}}}
	}
	if tls != nil {
		cluster["transport_socket"] = tls
	}
	if h2 || tls != nil {
		protocol := "http_protocol_options"
		if h2 {
			protocol = "http2_protocol_options"
		}
		common := object{"max_connection_duration": "300s", "max_stream_duration": "3600s"}
		// Retire connections between requests on a pool identity transition.
		if b.agent() && tls != nil {
			common["max_requests_per_connection"] = 1
		}
		const kind = "extensions.upstreams.http.v3.HttpProtocolOptions"
		cluster["typed_extension_protocol_options"] = object{"envoy." + kind: typed(kind, object{
			"common_http_protocol_options": common,
			"explicit_http_config":         object{protocol: object{}},
		})}
	}
	b.clusters = append(b.clusters, cluster)
	return cluster
}

func secret(name, file string) object {
	return object{"name": name, "sds_config": object{"path_config_source": object{"path": sds + file}, "resource_api_version": "V3"}}
}

func tlsContext(server bool, matchers ...object) object {
	var sans objects
	for _, m := range matchers {
		sans = append(sans, object{"san_type": "URI", "matcher": m})
	}
	conf := object{
		"common_tls_context": object{
			"tls_certificate_sds_secret_configs": objects{secret("workload", "current.json")},
			"combined_validation_context": object{
				"default_validation_context":           object{"match_typed_subject_alt_names": sans},
				"validation_context_sds_secret_config": secret("roots", "validation.json"),
			},
			"alpn_protocols": []string{"http/1.1"},
		},
	}
	typ := "Upstream"
	if server {
		typ = "Downstream"
		conf["require_client_certificate"] = true
		conf["disable_stateless_session_resumption"] = true
		conf["disable_stateful_session_resumption"] = true
		conf["common_tls_context"].(object)["alpn_protocols"] = []string{"h2", "http/1.1"}
	} else {
		conf["max_session_keys"] = 0
	}
	return object{"name": "envoy.transport_sockets.tls", "typed_config": typed("extensions.transport_sockets.tls.v3."+typ+"TlsContext", conf)}
}

func (c Config) upstream(component string) object {
	t := tlsContext(false, object{"exact": c.principal(component)})
	if component == opa {
		t["typed_config"].(object)["common_tls_context"].(object)["alpn_protocols"] = []string{"h2"}
	}
	return t
}

func matcher(pattern string) object { return object{"safe_regex": object{"regex": pattern}} }

func chain(filter object) object { return object{"filters": objects{filter}} }

func netFilter(name, typ string, conf object) object {
	return object{"name": "envoy.filters.network." + name, "typed_config": typed("extensions.filters.network."+name+".v3."+typ, conf)}
}

func listener(name, ip string, port int, chains objects, filters ...string) object {
	l := object{"name": name, "address": socket(ip, port), "filter_chains": chains}
	var f objects
	for _, name := range filters {
		parts := strings.Split(name, "_")
		var typ strings.Builder
		for _, part := range parts {
			typ.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
		f = append(f, object{"name": "envoy.filters.listener." + name, "typed_config": typed("extensions.filters.listener."+name+".v3."+typ.String(), object{})})
	}
	if len(f) > 0 {
		l["listener_filters"] = f
	}
	return l
}
