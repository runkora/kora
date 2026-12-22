package workloadidentity

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
	appsv1 "k8s.io/api/apps/v1"
	auth "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/workloadassignment"
)

func deployedPod(namespace, name, account string, labels map[string]string) (*v1.Pod, *appsv1.ReplicaSet, *appsv1.Deployment) {
	dep := &appsv1.Deployment{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: namespace, UID: "dep"}}
	dep.Spec.Template.Spec.ServiceAccountName = account
	rs := &appsv1.ReplicaSet{ObjectMeta: meta.ObjectMeta{Name: "rs", Namespace: namespace, UID: "rs", OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(dep, appsv1.SchemeGroupVersion.WithKind("Deployment"))}}}
	p := &v1.Pod{ObjectMeta: meta.ObjectMeta{Name: "workload", UID: "pod", Namespace: namespace, Labels: labels, OwnerReferences: []meta.OwnerReference{*meta.NewControllerRef(rs, appsv1.SchemeGroupVersion.WithKind("ReplicaSet"))}}}
	p.Spec.ServiceAccountName = account
	p.Spec.InitContainers = []v1.Container{{Name: "workload-identity", Command: []string{"/app/kora", "helper"}, SecurityContext: &v1.SecurityContext{RunAsUser: new(int64(1350))}}}
	return p, rs, dep
}

func TestSystemAssignment(t *testing.T) {
	p, rs, dep := deployedPod("system", "kora-identity", "kora-identity", map[string]string{componentLabel: "identity"})
	a := attestor{system: "system", domain: spiffeid.RequireTrustDomainFromString("demo.test"), api: fake.NewClientBuilder().WithObjects(rs, dep).Build()}
	if id, err := a.resolver().Resolve(t.Context(), p); err != nil || id.Path() != "/system/identity" {
		t.Fatalf("assignment %s %v", id, err)
	}
	p.OwnerReferences[0].UID = "other"
	if _, err := a.resolver().Resolve(t.Context(), p); err == nil {
		t.Fatal("accepted stale controller")
	}
}

func testAuthority(t *testing.T) (*tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: tpl}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

type bindingReviewer struct {
	reviewer
	bind chan *v1.Pod
}

func (r *bindingReviewer) Watch(ctx context.Context, list client.ObjectList, opts ...client.ListOption) (watch.Interface, error) {
	w, err := r.WithWatch.Watch(ctx, list, opts...)
	if err != nil {
		return nil, err
	}
	select {
	case p := <-r.bind:
		if err = r.Update(ctx, p); err != nil {
			w.Stop()
			return nil, err
		}
	default:
	}
	return w, nil
}

func TestPoolEnrollment(t *testing.T) {
	p, rs, dep := deployedPod("demo", poolName, poolName, map[string]string{workloadassignment.PoolLabel: "true"})
	ns := &v1.Namespace{ObjectMeta: meta.ObjectMeta{Name: "demo", Labels: map[string]string{"runkora.io/tenant": "acme", roleLabel: "tenant"}}}
	tenant := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "runkora.io/v1alpha1", "kind": "KoraTenant", "metadata": map[string]any{"name": "acme", "uid": "tenant-uid"}, "spec": map[string]any{"namespace": "demo", "active": true}}}
	store := fake.NewClientBuilder().WithObjects(ns, tenant, p, rs, dep).Build()
	review := reviewer{WithWatch: store, status: auth.TokenReviewStatus{Authenticated: true, Audiences: []string{audience}, User: auth.UserInfo{Username: "system:serviceaccount:demo:" + poolName, Extra: map[string]auth.ExtraValue{"authentication.kubernetes.io/pod-uid": {"pod"}, "authentication.kubernetes.io/pod-name": {"workload"}}}}}
	binding := &bindingReviewer{reviewer: review, bind: make(chan *v1.Pod, 1)}
	ca, roots := testAuthority(t)
	domain := spiffeid.RequireTrustDomainFromString("demo.test")
	i := issuer{attestor: attestor{domain: domain, api: binding}, log: logging.NewLogger(), authority: func() (*tls.Certificate, error) { return ca, nil }, lifetime: 15 * time.Minute}
	server := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{*ca}})))
	i.register(server)
	var lc net.ListenConfig
	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	dir := t.TempDir()
	h := helper{domain: domain, address: listener.Addr().String(), sds: dir, bundle: filepath.Join(dir, "roots"), leaf: filepath.Join(dir, "leaf"), proof: filepath.Join(dir, "token")}
	if err = os.WriteFile(h.bundle, roots, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(h.proof, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = h.refresh(t.Context()); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("invalid proof: %v", err)
	}
	if err = os.WriteFile(h.proof, []byte("valid"), 0600); err != nil {
		t.Fatal(err)
	}
	refresh := func(want string) {
		t.Helper()
		if e := h.refresh(t.Context()); e != nil || h.previous.Path() != want {
			t.Fatalf("refresh %s %v", h.previous, e)
		}
	}
	refresh("/tenant/demo/pool/workload")
	if d := time.Until(h.renew); d < 7*time.Minute || d > 8*time.Minute {
		t.Fatalf("renewal in %v", d)
	}
	h.renew = time.Now().Add(100 * time.Millisecond)
	deadline := h.renew
	refresh("/tenant/demo/pool/workload")
	if !h.renew.Equal(deadline) {
		t.Fatal("idle watch reissued certificate")
	}
	p.Labels = map[string]string{agentLabel: "example", "app": "example"}
	p.OwnerReferences = []meta.OwnerReference{*meta.NewControllerRef(tenant, tenant.GroupVersionKind())}
	binding.bind <- p
	h.renew = time.Now().Add(3 * time.Second)
	refresh("/tenant/demo/agent/example")
	if err = os.Remove(h.proof); err != nil {
		t.Fatal(err)
	}
	refresh("/tenant/demo/agent/example")
	h.renew = time.Time{}
	if err = h.refresh(t.Context()); err == nil {
		t.Fatal("missing proof at renewal")
	}
}

type failedReview struct{ client.WithWatch }

func (failedReview) Create(_ context.Context, obj client.Object, _ ...client.CreateOption) error {
	return fmt.Errorf("API offline for %s", obj.(*auth.TokenReview).Spec.Token[:3])
}

func (failedReview) Get(context.Context, client.ObjectKey, client.Object, ...client.GetOption) error {
	return context.Canceled
}

func TestAttestationRead(t *testing.T) {
	key := client.ObjectKey{Namespace: "ns", Name: "pod"}
	a := attestor{api: fake.NewClientBuilder().Build()}
	if _, err := a.resolver().LivePod(t.Context(), key, "pod"); !errors.Is(err, errDenied) {
		t.Fatalf("missing pod: %v", err)
	}
	a.api = failedReview{}
	if _, err := a.resolver().LivePod(t.Context(), key, "pod"); !errors.Is(err, context.Canceled) {
		t.Fatalf("API failure: %v", err)
	}
}

type errorLog struct {
	logging.Logger
	line string
}

func (l *errorLog) Error(_ context.Context, msg string, fields ...logging.Field) {
	l.line = fmt.Sprint(msg, fields)
}

func TestUnavailableIssuer(t *testing.T) {
	p, rs, dep := deployedPod("system", "kora-identity", "kora-identity", map[string]string{componentLabel: "identity"})
	review := reviewer{WithWatch: fake.NewClientBuilder().WithObjects(p, rs, dep).Build(), status: auth.TokenReviewStatus{Authenticated: true, Audiences: []string{audience}, User: auth.UserInfo{Username: "system:serviceaccount:system:kora-identity", Extra: map[string]auth.ExtraValue{"authentication.kubernetes.io/pod-uid": {"pod"}, "authentication.kubernetes.io/pod-name": {"workload"}}}}}
	csr, _, err := keyPair()
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := testAuthority(t)
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", "Bearer valid"))
	for _, wait := range []string{"invalid", "0s", "-1s", "46s"} {
		call := metadata.NewIncomingContext(t.Context(), metadata.Pairs("authorization", "Bearer valid", "wait-for-bind", wait))
		i := issuer{log: logging.NewLogger()}
		if _, e := i.issue(call, wrapperspb.Bytes(csr)); status.Code(e) != codes.PermissionDenied {
			t.Fatalf("wait %s: %v", wait, e)
		}
	}
	for _, tc := range []struct {
		stage string
		api   client.WithWatch
		cause string
	}{
		{"review", failedReview{}, "token review unavailable"},

		{"load", review, "missing CA"},
		{"sign", review, "due for rotation"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			log := &errorLog{Logger: logging.NewLogger()}
			i := issuer{attestor: attestor{system: "system", domain: spiffeid.RequireTrustDomainFromString("demo.test"), api: tc.api}, log: log, lifetime: 2 * time.Hour, authority: func() (*tls.Certificate, error) {
				if tc.stage == "load" {
					return nil, fmt.Errorf("missing CA")
				}
				return ca, nil
			}}
			_, err := i.issue(ctx, wrapperspb.Bytes(csr))
			if status.Code(err) != codes.Unavailable || strings.Contains(err.Error(), tc.cause) || !strings.Contains(log.line, tc.cause) || strings.Contains(log.line, "API offline") || strings.Contains(log.line, "valid") {
				t.Fatalf("status %v log %s", err, log.line)
			}
		})
	}
}

func TestIssuerReadyUntil(t *testing.T) {
	now := time.Now()
	ca := &x509.Certificate{NotAfter: now.Add(time.Hour)}
	server := &x509.Certificate{NotAfter: ca.NotAfter}
	check := func(want time.Time) {
		t.Helper()
		got, err := issuerReadyUntil(ca, server, 15*time.Minute)
		if (err != nil) != want.IsZero() || !got.Equal(want) {
			t.Fatalf("ready until %v, error %v, want %v", got, err, want)
		}
	}
	check(now.Add(45 * time.Minute))
	ca.NotAfter = now.Add(14 * time.Minute)
	check(time.Time{})
	ca.NotAfter = now.Add(2 * time.Hour)
	check(server.NotAfter)
	server.NotBefore = now.Add(time.Minute)
	check(time.Time{})
	server.NotBefore, server.NotAfter = time.Time{}, now
	check(time.Time{})
}
