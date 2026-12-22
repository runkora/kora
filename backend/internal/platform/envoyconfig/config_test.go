package envoyconfig

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func workload(role string) Config {
	return Config{
		Component: role, TrustDomain: "test.internal", SystemNamespace: "platform",
	}
}

func TestInvalidWorkloads(t *testing.T) {
	for _, c := range []Config{
		workload(""), workload("other-service"), workload("ingress-gateway"), workload(TenantService),
		{Component: agents, TrustDomain: "wrong.domain/tenant", SystemNamespace: "kora-system"},
		{Component: agents, TrustDomain: "test.internal", SystemNamespace: "bad namespace"},
	} {
		if b, err := Render(c); err == nil || len(b) != 0 {
			t.Errorf("accepted invalid config %#v", c)
		}
	}
}

func TestScopedRoutes(t *testing.T) {
	for _, role := range []string{SessionManager, Sandbox} {
		c := workload(role)
		b := &builder{Config: c}
		b.outbound()
		var names []string
		for _, cl := range b.clusters {
			name := cl["name"].(string)
			names = append(names, name)
			if cl["type"] == "ORIGINAL_DST" {
				t.Fatal("untrusted client can select an original destination")
			}
			if cl["type"] != "STRICT_DNS" {
				continue
			}
			tc := cl["transport_socket"].(object)["typed_config"].(object)
			ctx := tc["common_tls_context"].(object)
			san := ctx["combined_validation_context"].(object)["default_validation_context"].(object)["match_typed_subject_alt_names"].(objects)
			if tc["max_session_keys"] != 0 || len(san) != 1 || !strings.HasPrefix(san[0]["matcher"].(object)["exact"].(string), "spiffe://test.internal/system/") {
				t.Fatalf("unverified upstream %s: %+v", name, tc)
			}
		}
		if !slices.Contains(names, "kora-egress-gateway-8085") || slices.Contains(names, "kora-egress-gateway-8086") || slices.Contains(names, "kora-policy-service-8084") {
			t.Fatal(names)
		}
		if slices.Contains(names, "kora-agents-80") != (role == SessionManager) {
			t.Fatalf("unexpected callbacks for %s", role)
		}
		for _, name := range []string{"outbound", internalTunnel} {
			h := managerFor(t, b, name)
			filters := h["http_filters"].(objects)
			if len(filters) != 3 {
				t.Fatal(filters)
			}
			for i, want := range []string{"ext_proc", "ext_authz", "router"} {
				if filters[i]["name"] != "envoy.filters.http."+want {
					t.Fatal(filters)
				}
				if i < 2 && filters[i]["typed_config"].(object)["failure_mode_allow"] != false {
					t.Fatalf("%s permits failed filter", name)
				}
			}
		}
		h := managerFor(t, b, "outbound")
		for _, vh := range h["route_config"].(object)["virtual_hosts"].(objects) {
			for _, r := range vh["routes"].(objects) {
				if _, ok := r["typed_per_filter_config"]; !ok {
					continue
				}
				match := r["match"].(object)
				if match["path"] != jwks && match["prefix"] != bundle {
					t.Fatalf("unexpected exception %v", r)
				}
				if match["headers"].(objects)[0]["string_match"].(object)["exact"] != "GET" {
					t.Fatalf("unexpected bootstrap method %v", r)
				}
			}
		}
		if strings.Contains(string(mustRender(t, c)), "kora-frontend") {
			t.Fatal("unreachable service in agent bootstrap")
		}
	}
}

func managerFor(t *testing.T, b *builder, name string) object {
	t.Helper()
	for _, l := range b.listeners {
		if l["name"] == name {
			return l["filter_chains"].(objects)[0]["filters"].(objects)[0]["typed_config"].(object)
		}
	}
	t.Fatalf("missing %s", name)
	return nil
}

func mustRender(t *testing.T, c Config) []byte {
	t.Helper()
	data, err := Render(c)
	if err != nil || !json.Valid(data) {
		t.Fatalf("render %v: %v", c, err)
	}
	return data
}

func TestInboundAuthentication(t *testing.T) {
	for _, s := range workload(agents).services() {
		c := workload(s.component)
		data := mustRender(t, c)
		if !bytes.Equal(data, mustRender(t, c)) {
			t.Fatalf("unstable render: %s", s.component)
		}
		b := &builder{Config: c}
		chains := b.application(s.target)
		secure := chains[0]
		tc := secure["transport_socket"].(object)["typed_config"].(object)
		if tc["require_client_certificate"] != true || tc["disable_stateless_session_resumption"] != true || tc["disable_stateful_session_resumption"] != true {
			t.Errorf("missing client authentication for %s", s.component)
		}
		if secure["filters"].(objects)[0]["typed_config"].(object)["forward_client_cert_details"] != "SANITIZE_SET" {
			t.Fatal("client can supply XFCC")
		}
		raw := chains[1]["filters"].(objects)[0]["typed_config"].(object)
		for _, r := range raw["route_config"].(object)["virtual_hosts"].(objects)[0]["routes"].(objects) {
			match := r["match"].(object)
			if !slices.Contains([]string{"/health", "/healthz", "/api/health"}, match["path"].(string)) || match["headers"].(objects)[0]["string_match"].(object)["exact"] != "GET" {
				t.Errorf("unexpected plaintext route %v", r)
			}
		}
	}
}

func TestOriginalDestinationOnlyForScheduler(t *testing.T) {
	for _, role := range []string{agents, SessionManager, policy, identity, Sandbox} {
		data := mustRender(t, workload(role))
		if bytes.Contains(data, []byte("ORIGINAL_DST")) != (role == agents) {
			t.Fatalf("unexpected PodIP routing: %s", role)
		}
		if role == agents && !bytes.Contains(data, []byte(`"destination_port":8090`)) {
			t.Fatal("scheduler must restrict PodIP routing to the session port")
		}
	}
}

func TestPublicIngress(t *testing.T) {
	c := workload("ingress-gateway")
	c.Edge = &Edge{APIHost: "api.example.test", FrontendHost: "example.test", TLS: true, Routes: []EdgeRoute{
		{Prefix: exchange, Deny: true},
		{Prefix: "/api/v1/identity/", Host: "kora-identity.platform.svc.cluster.local", Port: 80},
	}}
	mustRender(t, c)
	b := &builder{Config: c}
	if err := b.edge(); err != nil {
		t.Fatal(err)
	}
	for _, listener := range []string{"http", "https"} {
		if managerFor(t, b, listener)["route_config"].(object)["ignore_port_in_host_matching"] != true {
			t.Fatalf("%s must accept an explicit public port", listener)
		}
	}
	edge := managerFor(t, b, "https")
	filters := edge["http_filters"].(objects)
	if filters[0]["name"] != "envoy.filters.http.ext_authz" || filters[0]["typed_config"].(object)["failure_mode_allow"] != false {
		t.Fatal("missing gateway policy")
	}
	hosts := edge["route_config"].(object)["virtual_hosts"].(objects)
	if hosts[0]["typed_per_filter_config"] != nil || hosts[1]["typed_per_filter_config"] == nil {
		t.Fatal("frontend-only policy exception")
	}
	routes := hosts[0]["routes"].(objects)
	if routes[1]["direct_response"].(object)["status"] != 404 || routes[2]["route"].(object)["cluster"] != "kora-identity-80" {
		t.Fatalf("unexpected order %v", routes)
	}
	c.Edge.Routes[1].Host = "unregistered.example.test"
	if _, err := Render(c); err == nil {
		t.Error("unregistered upstream accepted")
	}
}

func TestForwardedRequestsHaveDistinctSource(t *testing.T) {
	for _, role := range []string{SessionManager, policy} {
		b := builder{Config: workload(role)}
		b.inbound()
		if len(b.clusters) == 0 {
			t.Fatalf("%s has no application cluster", role)
		}
		for _, app := range b.clusters {
			source := app["upstream_bind_config"].(object)["source_address"].(object)
			if source["address"] != "127.0.0.6" {
				t.Errorf("%s forwarded source = %v", role, source)
			}
		}
	}
}
