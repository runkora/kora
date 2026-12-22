package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"

	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/metadata/fake"
)

func TestRewrite(t *testing.T) {
	for _, primary := range []string{"flannel", "aws-cni"} {
		t.Run(primary, func(t *testing.T) {
			data := []byte(`{"name":"test","cniVersion":"1.0.0","custom":9999999999999999999,"plugins":[{"type":"` + primary + `","provider":true},{"type":"portmap"},{"type":"portmap"}]}`)
			path := filepath.Join(t.TempDir(), "provider.conflist")
			if err := os.WriteFile(path, data, 0640); err != nil {
				t.Fatal(err)
			}
			reg := registration{path: path}
			for _, add := range []bool{true, true, false, false} {
				if err := reg.update(t.Context(), add); err != nil {
					t.Fatal(err)
				}
				current, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !add && !bytes.Equal(data, current) {
					t.Fatalf("uninstall changed bytes: %s", current)
				}
				if !bytes.Contains(current, []byte("9999999999999999999")) {
					t.Fatal("provider number truncated")
				}
				want := data
				if add {
					want = bytes.Replace(data, []byte("]}"), []byte(`,{"type":"kora-cni"}]}`), 1)
				}
				var got, expected any
				if json.Unmarshal(current, &got) != nil || json.Unmarshal(want, &expected) != nil || !reflect.DeepEqual(got, expected) {
					t.Fatalf("unexpected list %s", current)
				}
				st, err := os.Stat(path)
				if err != nil || st.Mode().Perm() != 0640 {
					t.Fatal("mode mismatch")
				}
			}
		})
	}
}

func TestRejectUnsupportedChain(t *testing.T) {
	for _, raw := range []string{`{}`, `{"plugins":[]}`, `{"plugins":[{"type":"kora-cni"}]}`, `{"plugins":[{"type":"flannel"},{"type":"istio-cni"}]}`, `{"plugins":[{}]}`} {
		if _, err := rewrite([]byte(raw), true); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestPodArgs(t *testing.T) {
	ns, name, id := podArgs("IgnoreUnknown=1;K8S_POD_NAMESPACE=custom;K8S_POD_NAME=a;K8S_POD_UID=b;OTHER=K8S_POD_NAME=foo")
	if ns != "custom" || name != "a" || id != "b" {
		t.Fatal(ns, name, id)
	}
}

func TestMissingSelector(t *testing.T) {
	t.Setenv("CNI_ARGS", "K8S_POD_NAME=neighbor;K8S_POD_NAMESPACE=general")
	var out bytes.Buffer
	want := `{"cniVersion":"1.0.0","ips":[{"address":"10.42.0.1/24"}]}`
	if err := configure(t.Context(), strings.NewReader(`{"prevResult":`+want+`}`), &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != want {
		t.Fatal(out.String())
	}
	if err := configure(t.Context(), strings.NewReader("{}"), &out); err == nil {
		t.Fatal("accepted missing previous result")
	}
}

func TestRuleBoundaries(t *testing.T) {
	for _, tc := range []struct {
		mode                     string
		sandbox                  bool
		directExec, blockUnknown bool
	}{{agentMode, true, false, true}, {agentMode, false, true, true}, {serviceMode, false, false, false}} {
		rs, err := rules(selection{Mode: tc.mode, Sandbox: tc.sandbox, DNS: "10.43.0.10"})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, r := range rs {
			b.WriteString(r.match + "\n")
		}
		got := b.String()
		if strings.Contains(got, "--dport 50051") != tc.directExec || strings.Contains(got, "\n-j REJECT\n") != tc.blockUnknown {
			t.Errorf("invalid rules %s", got)
		}
		for _, m := range []string{"--dport 16002 -m owner ! --uid-owner 1351 -j REJECT", "! -o lo -j REJECT", "-m owner --uid-owner 1200 -j RETURN", "-j REDIRECT --to-ports 16006"} {
			if !strings.Contains(got, m) {
				t.Errorf("missing %q", m)
			}
		}
	}
}

func TestRejectUnsafeSettings(t *testing.T) {
	for _, s := range []selection{{Mode: "other", DNS: "10.43.0.10"}, {Mode: agentMode, DNS: "bad"}, {Mode: serviceMode, DNS: "10.43.0.10", MCP: "1;true"}, {Mode: agentMode, DNS: "::1"}} {
		if _, err := rules(s); err == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
}

func TestCiliumPreflight(t *testing.T) {
	data := []byte(`{"name":"cilium","cniVersion":"0.3.1","plugins":[{"type":"cilium-cni","enable-debug":false}]}`)
	got, err := provider(data)
	if err != nil || !got {
		t.Fatalf("cilium %v %v", got, err)
	}
	next, err := rewrite(data, true)
	if err != nil || !bytes.Contains(next, []byte(`"enable-debug": false`)) {
		t.Fatalf("provider lost settings: %s %v", next, err)
	}
	for _, tc := range []struct {
		config map[string]string
		ok     bool
	}{
		{nil, false},
		{map[string]string{"cni-exclusive": "true"}, false},
		{map[string]string{"cni-exclusive": "false", "kube-proxy-replacement": "true"}, false},
		{map[string]string{"cni-exclusive": "false", "enable-socket-lb": "true"}, false},
		{map[string]string{"cni-exclusive": "false", "kube-proxy-replacement": "false"}, true},
		{map[string]string{"cni-exclusive": "false", "kube-proxy-replacement": "true", "bpf-lb-sock-hostns-only": "true"}, true},
	} {
		if (validateCilium(tc.config) == nil) != tc.ok {
			t.Errorf("unexpected settings result: %v", tc.config)
		}
	}
}

func installedProvider(t *testing.T) (registration, []byte, func([]byte)) {
	t.Helper()
	r := registration{path: filepath.Join(t.TempDir(), "primary.conflist")}
	data := []byte(`{"name":"primary","cniVersion":"0.4.0","plugins":[{"type":"flannel"}]}`)
	put := func(content []byte) {
		if err := os.WriteFile(r.path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(data)
	if err := r.update(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	return r, data, put
}

func TestAdoptedRegistrationRecovery(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) { checkAdoption(t, false) })
	t.Run("reordered", func(t *testing.T) { checkAdoption(t, true) })
}

func checkAdoption(t *testing.T, reordered bool) {
	t.Helper()
	r, data, put := installedProvider(t)
	if reordered {
		// A provider appended another plugin after the previous installer ran.
		put([]byte(`{"name":"primary","cniVersion":"0.4.0","plugins":[{"type":"flannel"},{"type":"kora-cni"},{"type":"portmap"}]}`))
		data = []byte(`{"name":"primary","cniVersion":"0.4.0","plugins":[{"type":"flannel"},{"type":"portmap"}]}`)
	}
	r = registration{path: r.path}
	if err := r.update(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if r.restoreProvider(t.Context()) {
		t.Fatal("unchanged list consumed the repair")
	}
	put(bytes.Replace(data, []byte("primary"), []byte("changed"), 1))
	if r.restoreProvider(t.Context()) {
		t.Fatal("overwrote changed provider after installer restart")
	}
	put(data)
	if !r.restoreProvider(t.Context()) {
		t.Fatal("failed to recover after installer and provider restarted")
	}
	done := make(chan error, 1)
	stopped := errors.New("socket closed")
	done <- stopped
	if err := r.watch(t.Context(), done, nil, ""); !errors.Is(err, stopped) {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(r.path); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("rollback got %s, %v", got, err)
	}
}

func TestBinaryRestoreFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, data, _ := installedProvider(t)
		if err := r.watch(t.Context(), nil, nil, filepath.Join(t.TempDir(), "missing", plugin)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("restore: %v", err)
		}
		if got, err := os.ReadFile(r.path); err != nil || !bytes.Equal(got, data) {
			t.Fatalf("provider: %s, %v", got, err)
		}
	})
}

func TestProviderCheck(t *testing.T) {
	r, before, _ := installedProvider(t)
	var p providerCheck
	if err := p.check(t.Context(), r.installed); err != nil {
		t.Fatal(err)
	}
	until := p.until
	if err := p.check(t.Context(), r.installed); err != nil || !p.until.Equal(until) {
		t.Fatal("unchanged list refreshed")
	}
	if err := p.check(t.Context(), before); err == nil || !p.until.IsZero() {
		t.Fatal("missing plugin retained readiness")
	}
	if err := p.check(t.Context(), r.installed); err != nil || p.until.IsZero() {
		t.Fatal("restored list did not revalidate")
	}
}

func TestProviderRestart(t *testing.T) {
	reg, data, put := installedProvider(t)
	put(data)
	if !reg.restoreProvider(t.Context()) {
		t.Fatal("missed restore after provider restart")
	}
	external := bytes.Replace(reg.installed, []byte("primary"), []byte("changed"), 1)
	put(external)
	if reg.restoreProvider(t.Context()) {
		t.Fatal("overwrote changed config")
	}
	if err := reg.update(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	detached, err := os.ReadFile(reg.path)
	if err != nil || !bytes.Contains(detached, []byte("changed")) || bytes.Contains(detached, []byte(plugin)) {
		t.Fatalf("provider config=%s, err=%v", detached, err)
	}
}

func TestAgentOutputRedirects(t *testing.T) {
	for _, sandbox := range []bool{false, true} {
		rs, err := rules(selection{Mode: agentMode, Sandbox: sandbox, DNS: "10.43.0.10"})
		if err != nil {
			t.Fatal(err)
		}
		// apply inserts each rule at position one. Read the effective order.
		var got []string
		for _, r := range slices.Backward(rs) {
			if r.tool == "iptables" && r.table == "nat" && r.chain == "OUTPUT" {
				got = append(got, r.match)
			}
		}
		want := []string{"-o lo ! -d 127.0.0.2 -j RETURN", "-m owner --uid-owner 1200 -j RETURN"}
		if !sandbox {
			want = append(want, "-p tcp --dport 50051 -m owner --uid-owner 100 -j RETURN")
		}
		// The catch-all must include direct addresses on arbitrary TCP ports.
		want = append(want,
			"-p tcp --dport 8443 -m owner --uid-owner 1350 -j RETURN",
			"-p tcp -d 10.43.0.10 --dport 53 -j RETURN",
			"-p tcp --dport 443 -j REDIRECT --to-ports 16003",
			"-p tcp -j REDIRECT --to-ports 16001")
		if !slices.Equal(got, want) {
			t.Errorf("sandbox=%t: OUTPUT got %q, want %q", sandbox, got, want)
		}
	}
}

func TestSelector(t *testing.T) {
	for _, tc := range []struct{ role, mode, uid, want string }{
		{"sandbox", agentMode, "id", agentMode},
		{"sandbox", serviceMode, "id", "invalid"},
		{"mcp", serviceMode, "id", serviceMode},
		{"", "", "id", ""},
		{"", agentMode, "stale", "reject"},
	} {
		pod := &metav1.PartialObjectMetadata{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{
			Name: "pod", Namespace: "ns", UID: "id", Labels: map[string]string{"runkora.io/role": tc.role},
			Annotations: map[string]string{"runkora.io/capture": tc.mode},
		}}
		scheme := runtime.NewScheme()
		scheme.AddKnownTypeWithName(pod.GroupVersionKind(), pod)
		client := fake.NewSimpleMetadataClient(scheme, pod)
		a, b := net.Pipe()
		go handle(t.Context(), a, client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}), "10.43.0.10")
		if err := json.NewEncoder(b).Encode("K8S_POD_NAMESPACE=ns;K8S_POD_NAME=pod;K8S_POD_UID=" + tc.uid); err != nil {
			t.Fatal(err)
		}
		var got selection
		err := json.NewDecoder(b).Decode(&got)
		b.Close()
		if tc.want == "reject" && err != nil {
			continue
		}
		if err != nil || got.Mode != tc.want || got.Sandbox != (tc.role == "sandbox") || got.DNS != "10.43.0.10" {
			t.Errorf("%v: %+v, %v", tc, got, err)
		}
	}
}
