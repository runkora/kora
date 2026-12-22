package workloadidentity

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/bundle/x509bundle"
	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/runkora/kora/backend/internal/platform/workloadsvid"
)

func TestSPIREAssignment(t *testing.T) {
	ca, roots := testAuthority(t)
	domain := spiffeid.RequireTrustDomainFromString("example.test")
	h := helper{domain: domain, sds: t.TempDir(), leaf: filepath.Join(t.TempDir(), "leaf.pem")}
	bundle, err := x509bundle.Parse(domain, roots)
	if err != nil {
		t.Fatal(err)
	}
	issue := func(uri string) *x509svid.SVID {
		t.Helper()
		id := spiffeid.RequireFromString(uri)
		csr, key, err := keyPair()
		if err != nil {
			t.Fatal(err)
		}
		pub, err := parseCSR(csr)
		if err != nil {
			t.Fatal(err)
		}
		chain, err := issueLeaf(ca, id, pub, time.Now(), 15*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		svid, err := verify(id.TrustDomain(), roots, chain, key)
		if err != nil {
			t.Fatal(err)
		}
		return svid
	}
	update := func(ids ...*x509svid.SVID) error {
		return h.updateSPIRE(&workloadapi.X509Context{SVIDs: ids, Bundles: x509bundle.NewSet(bundle)})
	}
	t.Setenv("POD_NAMESPACE", "demo")
	t.Setenv("POD_NAME", "abc")
	t.Setenv("POD_POOL", "true")
	pool := issue("spiffe://example.test/tenant/demo/pool/abc")
	agent := issue("spiffe://example.test/tenant/demo/agent/a")
	if update(agent) == nil || update(issue("spiffe://example.test/tenant/demo/pool/xyz")) == nil {
		t.Fatal("published an unrelated first identity")
	}
	if update() == nil || update(pool, agent) == nil || update(issue("spiffe://other.test/tenant/demo/agent/a")) == nil {
		t.Fatal("accepted absent, ambiguous or foreign identity")
	}
	for _, next := range []*x509svid.SVID{pool, agent, issue(agent.ID.String())} {
		if err := update(next); err != nil {
			t.Fatal(err)
		}
		if update(issue("spiffe://example.test/tenant/other/agent/a")) == nil || (next != pool && update(pool) == nil) {
			t.Fatal("changed assignment")
		}
		got, err := workloadsvid.Read(h.leaf)
		if err != nil || !got.Certificates[0].Equal(next.Certificates[0]) || got.PrivateKey != nil {
			t.Fatalf("unexpected published certificate after rejected update: %v", err)
		}
	}

	ca, roots = testAuthority(t)
	bundle, err = x509bundle.Parse(domain, roots)
	if err != nil {
		t.Fatal(err)
	}
	if update(agent) == nil {
		t.Fatal("accepted the old leaf against the replacement bundle")
	}
	if err := update(issue(agent.ID.String())); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.sds, bundleFile)
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, roots) {
		t.Fatalf("replacement bundle was not published: %v", err)
	}
	if _, err := readyUntil(domain, h.leaf, path); err != nil {
		t.Fatal(err)
	}
}

func TestInitialSPIREPath(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "demo")
	t.Setenv("POD_NAME", "pod")
	t.Setenv("POD_SLUG", "a")
	for _, key := range []string{"COMPONENT", "SERVICE", "AGENT", "POOL", "RUN"} {
		t.Setenv("POD_"+key, "")
	}
	for _, tc := range []struct{ key, value, want string }{
		{"COMPONENT", "operator", "/system/operator"},
		{"SERVICE", "mcp", "/tenant/demo/service/mcp"},
		{"AGENT", "a", "/tenant/demo/agent/a"},
		{"POOL", "true", "/tenant/demo/pool/pod"},
		{"RUN", "r", "/tenant/demo/agent/a/sandbox/r"},
		{"POOL", "false", ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv("POD_"+tc.key, tc.value)
			if got := initialSPIREPath(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
