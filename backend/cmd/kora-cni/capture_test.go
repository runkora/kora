package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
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

func TestProviderRestart(t *testing.T) {
	reg := registration{path: filepath.Join(t.TempDir(), "primary.conflist")}
	data := []byte(`{"name":"primary","cniVersion":"0.4.0","plugins":[{"type":"flannel"}]}`)
	put := func(content []byte) {
		if err := os.WriteFile(reg.path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	put(data)
	if err := reg.update(t.Context(), true); err != nil {
		t.Fatal(err)
	}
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
