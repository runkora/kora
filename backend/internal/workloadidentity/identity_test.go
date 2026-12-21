package workloadidentity

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	appsv1 "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/runkora/kora/backend/internal/platform/workloadsvid"
)

func TestIssueLeaf(t *testing.T) {
	now := time.Now()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), Subject: pkix.Name{CommonName: "test CA"}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: tpl}
	roots := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	csr, private, err := keyPair()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := parseCSR(csr)
	if err != nil {
		t.Fatal(err)
	}
	id := spiffeid.RequireFromString("spiffe://example.test/tenant/demo/agent/example")
	chain, err := issueLeaf(ca, id, pub, now, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	got, err := verify(id.TrustDomain(), roots, chain, private)
	if err != nil || got.ID != id {
		t.Fatalf("verify = %v, %v", got, err)
	}
	if _, err = verify(spiffeid.RequireTrustDomainFromString("different.test"), roots, chain, private); err == nil {
		t.Fatal("accepted foreign trust domain")
	}
	_, other, err := keyPair()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = verify(id.TrustDomain(), roots, chain, other); err == nil {
		t.Fatal("accepted mismatched key")
	}
	if _, err = issueLeaf(ca, id, pub, now, 2*time.Hour); err == nil {
		t.Fatal("leaf outlives issuer")
	}
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "public.pem")
	if err = publishRoots(dir, roots); err != nil {
		t.Fatal(err)
	}
	if err = publishLeaf(dir, path, chain, private); err != nil {
		t.Fatal(err)
	}
	public, err := workloadsvid.Read(path)
	if err != nil || public.ID != id || public.PrivateKey != nil {
		t.Fatalf("public leaf: %v", err)
	}
	bundle := filepath.Join(dir, "projected.pem")
	if err = os.WriteFile(bundle, roots, 0600); err != nil {
		t.Fatal(err)
	}
	if expiry, e := readyUntil(id.TrustDomain(), path, bundle); e != nil || !expiry.Equal(public.Certificates[0].NotAfter) {
		t.Fatalf("expected leaf expiry, got %v, %v", expiry, e)
	}
	// A replacement root can expire before an already issued certificate.
	tpl.NotAfter = now.Truncate(time.Second).Add(time.Minute)
	shortRoot, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: shortRoot}), 0600); err != nil {
		t.Fatal(err)
	}
	if expiry, e := readyUntil(id.TrustDomain(), path, bundle); e != nil || !expiry.Equal(tpl.NotAfter) {
		t.Fatalf("expected root expiry, got %v, %v", expiry, e)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, chain) {
		t.Fatal("unexpected data in public projection")
	}
	csr[len(csr)-1] ^= 1
	if _, err = parseCSR(csr); err == nil {
		t.Fatal("accepted bad proof")
	}
	forged, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{"request.test"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parseCSR(forged); err == nil {
		t.Fatal("accepted caller SAN")
	}
}

func TestOneBind(t *testing.T) {
	parse := spiffeid.RequireFromString
	pool := parse("spiffe://example.test/tenant/demo/pool/abc")
	agent := parse("spiffe://example.test/tenant/demo/agent/a")
	if !validChange(pool, agent) || !validChange(agent, agent) {
		t.Fatal("expected bind and rotation")
	}
	for _, id := range []string{"spiffe://example.test/tenant/other/agent/a", "spiffe://example.test/tenant/demo/agent/a/sandbox/run", "spiffe://other.test/tenant/demo/agent/a"} {
		if validChange(pool, parse(id)) {
			t.Errorf("accepted %s", id)
		}
	}
	if validChange(agent, pool) || validChange(agent, parse("spiffe://example.test/tenant/demo/agent/b")) {
		t.Fatal("accepted second bind")
	}
}

type reviewer struct {
	client.WithWatch
	status auth.TokenReviewStatus
}

func (r reviewer) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	req := obj.(*auth.TokenReview)
	if len(req.Spec.Audiences) == 1 && req.Spec.Audiences[0] == audience && req.Spec.Token == "valid" {
		req.Status = r.status
	}
	return nil
}

func TestLiveIdentity(t *testing.T) {
	ns := &v1.Namespace{ObjectMeta: meta.ObjectMeta{Name: "demo", Labels: map[string]string{"runkora.io/tenant": "acme", roleLabel: "tenant"}}}
	tenant := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "runkora.io/v1alpha1", "kind": "KoraTenant", "metadata": map[string]any{"name": "acme", "uid": "tenant-uid"}, "spec": map[string]any{"namespace": "demo", "active": true}}}
	agent := &v1.Pod{ObjectMeta: meta.ObjectMeta{Namespace: "demo", Name: "bound", UID: "parent", Labels: map[string]string{agentLabel: "example", "app": "example"},
		OwnerReferences: []meta.OwnerReference{{Kind: "KoraTenant", APIVersion: "runkora.io/v1alpha1", Name: "acme", UID: "tenant-uid", Controller: new(true)}}}, Spec: v1.PodSpec{ServiceAccountName: poolName}}
	p := &v1.Pod{ObjectMeta: meta.ObjectMeta{Namespace: "demo", Name: "sandbox-run", UID: "child", Labels: map[string]string{roleLabel: sandbox, "runkora.io/run-id": "run", "runkora.io/agent-slug": "example"},
		OwnerReferences: []meta.OwnerReference{{Kind: "Pod", APIVersion: "v1", Name: "bound", UID: "parent"}}},
		Spec: v1.PodSpec{ServiceAccountName: sandbox, InitContainers: []v1.Container{{Name: "workload-identity", Command: []string{"/app/kora", "helper"}, SecurityContext: &v1.SecurityContext{RunAsUser: new(int64(1350))}}}}}
	status := auth.TokenReviewStatus{Authenticated: true, Audiences: []string{audience}, User: auth.UserInfo{Username: "system:serviceaccount:demo:sandbox", Extra: map[string]auth.ExtraValue{"authentication.kubernetes.io/pod-uid": {"child"}, "authentication.kubernetes.io/pod-name": {"sandbox-run"}}}}
	for _, tc := range []struct {
		name   string
		change func(*v1.Pod, *auth.TokenReviewStatus)
	}{
		{"valid", nil},
		{"wrong audience", func(_ *v1.Pod, r *auth.TokenReviewStatus) { r.Audiences = []string{"api"} }},
		{"wrong account", func(p *v1.Pod, _ *auth.TokenReviewStatus) { p.Spec.ServiceAccountName = poolName }},
		{"replaced pod", func(p *v1.Pod, _ *auth.TokenReviewStatus) { p.UID = "replacement" }},
		{"stale parent", func(p *v1.Pod, _ *auth.TokenReviewStatus) { p.OwnerReferences[0].UID = "old" }},
		{"different agent", func(p *v1.Pod, _ *auth.TokenReviewStatus) { p.Labels["runkora.io/agent-slug"] = "another" }},
		{"ambiguous", func(p *v1.Pod, _ *auth.TokenReviewStatus) { p.Labels[agentLabel] = "example" }},
		{"deleted", func(p *v1.Pod, _ *auth.TokenReviewStatus) {
			p.DeletionTimestamp = new(meta.Now())
			p.Finalizers = []string{"test"}
		}},
		{"secret exposed", func(p *v1.Pod, _ *auth.TokenReviewStatus) {
			p.Spec.Containers = []v1.Container{{Name: "agent", VolumeMounts: []v1.VolumeMount{{Name: "kora-proof"}}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod, r := p.DeepCopy(), status.DeepCopy()
			if tc.change != nil {
				tc.change(pod, r)
			}
			store := fake.NewClientBuilder().WithObjects(ns, tenant, agent, pod).Build()
			a := attestor{api: reviewer{WithWatch: store, status: *r}, domain: spiffeid.RequireTrustDomainFromString("example.test"), system: "system"}
			got, err := a.attest(t.Context(), "valid", false)
			if tc.change == nil {
				if err != nil || got.String() != "spiffe://example.test/tenant/demo/agent/example/sandbox/run" {
					t.Fatalf("attest: %s %v", got, err)
				}
			} else if err == nil {
				t.Fatalf("unexpected identity %s", got)
			}
		})
	}
}

func TestRegisteredMCPDeployment(t *testing.T) {
	srv := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "runkora.io/v1alpha1", "kind": "MCPServer", "metadata": map[string]any{"name": "tracker", "namespace": "demo"}, "spec": map[string]any{"workload": map[string]any{"selector": map[string]any{"app": "tracker-mcp"}}}}}
	tmpl := v1.PodTemplateSpec{ObjectMeta: meta.ObjectMeta{Labels: map[string]string{"app": "tracker-mcp"}}}
	dep := &appsv1.Deployment{ObjectMeta: meta.ObjectMeta{Name: "tracker-mcp", Namespace: "demo", UID: "dep"}, Spec: appsv1.DeploymentSpec{Template: tmpl}}
	rs := &appsv1.ReplicaSet{ObjectMeta: meta.ObjectMeta{Name: "tracker-rs", Namespace: "demo", UID: "rs", OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(dep, appsv1.SchemeGroupVersion.WithKind("Deployment"))}}, Spec: appsv1.ReplicaSetSpec{Template: tmpl}}
	p := &v1.Pod{ObjectMeta: meta.ObjectMeta{Namespace: "demo", Labels: map[string]string{"app": "tracker-mcp", "runkora.io/mcp-server": "tracker", serviceLabel: "tracker"}, OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))}}, Spec: v1.PodSpec{ServiceAccountName: "default"}}
	a := attestor{api: fake.NewClientBuilder().WithObjects(srv, dep, rs).Build(), domain: spiffeid.RequireTrustDomainFromString("example.test")}
	if id, err := a.tenantID(t.Context(), p, nil); err != nil || id.String() != "spiffe://example.test/tenant/demo/service/tracker" {
		t.Fatalf("attest: %s %v", id, err)
	}
	for name, change := range map[string]func(*v1.Pod){
		"controller":   func(p *v1.Pod) { p.OwnerReferences[0].UID = "stale" },
		"selector":     func(p *v1.Pod) { delete(p.Labels, "app") },
		"account":      func(p *v1.Pod) { p.Spec.ServiceAccountName = "other" },
		"registration": func(p *v1.Pod) { p.Labels[serviceLabel] = "other"; p.Labels["runkora.io/mcp-server"] = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := p.DeepCopy()
			change(bad)
			if _, err := a.tenantID(t.Context(), bad, nil); err == nil {
				t.Fatal("accepted unauthorized pod")
			}
		})
	}
}
