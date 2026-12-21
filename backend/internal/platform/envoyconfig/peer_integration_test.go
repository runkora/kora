package envoyconfig

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Run with KORA_ENVOY_BIN pointing to the packaged Envoy binary. This tests
// URI matching in Envoy's TLS validator, which a bootstrap parse cannot check.
func TestEnvoyDynamicPeerTLS(t *testing.T) {
	binary := os.Getenv("KORA_ENVOY_BIN")
	if binary == "" {
		t.Skip("set KORA_ENVOY_BIN to run the Envoy integration test")
	}
	const server = "spiffe://test.internal/tenant/alpha/service/search"
	b := builder{Config: workload("tool-gateway")}
	b.tenantMCP()
	dir := t.TempDir()
	path := filepath.Join(dir, "peer.sock")
	b.listeners[0]["address"] = pipe(path)
	client := issueTestLeaf(t, b.principal(b.Component))
	upstream := issueTestLeaf(t, server)
	clientRoots := x509.NewCertPool()
	clientRoots.AppendCertsFromPEM(client.cert)
	var requests atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) { requests.Add(1) }))
	s.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{upstream.pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientRoots}
	s.StartTLS()
	defer s.Close()

	inline := func(s []byte) object { return object{"inline_string": string(s)} }
	writePeerSecret(t, dir, "current.json", "workload", "tls_certificate", object{
		"certificate_chain": inline(client.cert), "private_key": inline(client.key),
	})
	writePeerSecret(t, dir, "validation.json", "roots", "validation_context", object{"trusted_ca": inline(upstream.cert)})
	startTestEnvoy(t, binary, dir, path, b)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	defer transport.CloseIdleConnections()
	// The address never changes. A pooled connection authenticated for alpha
	// must not carry beta's request, even when the two workloads share a name.
	for _, tc := range []struct {
		peer   string
		status int
	}{
		{server, 200},
		{"spiffe://test.internal/tenant/beta/service/search", 503},
		{"spiffe://test.internal/tenant/alpha/service/other", 503},
		{"spiffe://test.internal/tenant/alpha/agent/search", 404},
		{"", 404},
		{server, 200},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://search.alpha.svc/mcp", nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.Header.Set(peerHeader, tc.peer)
		req.Header.Set("X-Kora-Mcp-Address", s.Listener.Addr().String())
		resp, err := transport.RoundTrip(req)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Errorf("peer %q status %d want %d", tc.peer, resp.StatusCode, tc.status)
		}
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("server received %d requests, want only two verified calls", n)
	}
}

func writePeerSecret(t *testing.T, dir, file, name, kind string, data object) {
	t.Helper()
	secret := typed("extensions.transport_sockets.tls.v3.Secret", object{"name": name, kind: data})
	raw, err := json.Marshal(object{"resources": objects{secret}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func startTestEnvoy(t *testing.T, binary, dir, path string, b builder) {
	t.Helper()
	raw, err := json.Marshal(object{"node": object{"id": "fixture", "cluster": "fixture"}, "static_resources": object{"clusters": b.clusters, "listeners": b.listeners}})
	if err != nil {
		t.Fatal(err)
	}
	conf := bytes.ReplaceAll(raw, []byte(sds), []byte(dir+"/"))
	cmd := exec.CommandContext(t.Context(), binary, "--config-yaml", string(conf), "--disable-hot-restart", "--concurrency", "1", "--log-level", "warning")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Log(output.String())
		}
	})
	for range 100 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("Envoy listener did not start")
}

type testLeaf struct {
	cert, key []byte
	pair      tls.Certificate
}

func issueTestLeaf(t *testing.T, id string) testLeaf {
	t.Helper()
	uri, err := url.Parse(id)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: fmt.Sprintf("fixture %s", uri.Path)},
		URIs: []*url.URL{uri}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return testLeaf{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		pair: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
	}
}
