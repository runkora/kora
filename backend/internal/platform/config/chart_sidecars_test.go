package config_test

import (
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// sidecar is the part of an Istio Sidecar the chart sets.
type sidecar struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		WorkloadSelector *struct {
			Labels map[string]string `json:"labels"`
		} `json:"workloadSelector"`
		OutboundTrafficPolicy *struct {
			Mode string `json:"mode"`
		} `json:"outboundTrafficPolicy"`
		Egress []struct {
			Hosts []string `json:"hosts"`
		} `json:"egress"`
	} `json:"spec"`
}

// baseSystemHosts are the namespace default's hosts without a collector.
var baseSystemHosts = []string{
	"./*", "istio-system/*",
	"default/kubernetes.default.svc.cluster.local", "kube-system/kube-dns.kube-system.svc.cluster.local",
}

// renderSidecars renders the chart and returns its Sidecars by name.
func renderSidecars(t *testing.T, values string) map[string]sidecar {
	t.Helper()
	out := renderChart(t, values)
	got := map[string]sidecar{}
	for doc := range strings.SplitSeq(out, "\n---\n") {
		if !strings.Contains(doc, "kind: Sidecar\n") {
			continue
		}
		var s sidecar
		if err := yaml.Unmarshal([]byte(doc), &s); err != nil {
			t.Fatal(err)
		}
		got[s.Metadata.Name] = s
	}
	return got
}

// The namespace default keeps tenant Services out of kora-system proxies. kora-agents and the tool-gateway call
// into tenant namespaces and keep every host.
func TestChartSystemSidecars(t *testing.T) {
	got := renderSidecars(t, "{}\n")
	if len(got) != 4 {
		t.Fatalf("Sidecars = %v, want default, kora-agents, kora-tool-gateway and kora-slack-mcp", got)
	}
	// The Slack MCP server reaches slack.com and no other external host, whatever the mesh policy.
	slack := got["kora-slack-mcp"]
	wantSlack := []string{"./slack.com", "istio-system/*", "kube-system/kube-dns.kube-system.svc.cluster.local"}
	if slack.Spec.OutboundTrafficPolicy == nil || slack.Spec.OutboundTrafficPolicy.Mode != "REGISTRY_ONLY" || !slices.Equal(slack.Spec.Egress[0].Hosts, wantSlack) {
		t.Errorf("kora-slack-mcp = %+v, want REGISTRY_ONLY with %v", slack.Spec, wantSlack)
	}
	def := got["default"]
	if def.Metadata.Namespace != "kora-system" || def.Spec.WorkloadSelector != nil {
		t.Errorf("default = %+v, want a namespace default in kora-system", def)
	}
	if hosts := def.Spec.Egress[0].Hosts; !slices.Equal(hosts, baseSystemHosts) {
		t.Errorf("default hosts = %v, want %v", hosts, baseSystemHosts)
	}
	for _, app := range []string{"kora-agents", "kora-tool-gateway"} {
		s := got[app]
		if s.Spec.WorkloadSelector == nil || s.Spec.WorkloadSelector.Labels["app"] != app {
			t.Errorf("%s selector = %+v, want app=%s", app, s.Spec.WorkloadSelector, app)
		}
		if hosts := s.Spec.Egress[0].Hosts; !slices.Equal(hosts, []string{"*/*"}) {
			t.Errorf("%s hosts = %v, want [*/*]", app, hosts)
		}
	}
}

// The namespace default adds the collector: its namespace when it runs in the cluster, or its host otherwise. An
// endpoint with no usable host adds nothing.
func TestChartSystemSidecarCollector(t *testing.T) {
	for _, tc := range []struct{ endpoint, namespace, want string }{
		{"http://lgtm.observability.svc:4317", "observability", "observability/*"},
		{"https://otel.example.com:4317", "", "*/otel.example.com"},
		{"http://otel-collector.observability.svc:4317", "", "*/otel-collector.observability.svc.cluster.local"},
		{"otel.example.com:4317", "", ""},
		{"http://[fd00::1]:4317", "", ""},
		{"", "", ""},
	} {
		values := "global:\n  observability:\n    otlpEndpoint: \"" + tc.endpoint + "\"\n    collectorNamespace: \"" + tc.namespace + "\"\n"
		want := slices.Clone(baseSystemHosts)
		if tc.want != "" {
			want = append(want, tc.want)
		}
		if hosts := renderSidecars(t, values)["default"].Spec.Egress[0].Hosts; !slices.Equal(hosts, want) {
			t.Errorf("%s: hosts = %v, want %v", tc.endpoint, hosts, want)
		}
	}
}

// The namespace default keeps the namespace of a .svc Postgres or Redis, which the chart registers no ServiceEntry for.
// Other hosts add nothing.
func TestChartSystemSidecarDatabaseAndRedis(t *testing.T) {
	for _, tc := range []struct {
		db, redis string
		want      []string
	}{
		{"pg.data.svc", "redis.cache.svc.cluster.local", []string{"data/*", "cache/*"}},
		{"pg.data.svc", "redis.data.svc", []string{"data/*"}},
		{"postgres.example.internal", "kora-redis", nil},
		{"pg.svc", "a.svcs.example.com", nil},
	} {
		values := "config:\n  db:\n    host: " + tc.db + "\n  redis:\n    host: " + tc.redis + "\n"
		want := append(slices.Clone(baseSystemHosts), tc.want...)
		if hosts := renderSidecars(t, values)["default"].Spec.Egress[0].Hosts; !slices.Equal(hosts, want) {
			t.Errorf("db %s, redis %s: hosts = %v, want %v", tc.db, tc.redis, hosts, want)
		}
	}
}
