package preflight

import (
	"context"
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestProxyImage(t *testing.T) {
	cases := []struct {
		name   string
		values string
		want   string
	}{
		{"default image", `{"global":{"hub":"docker.io/istio","tag":"1.30.8"}}`, "docker.io/istio/proxyv2:1.30.8"},
		{"named image", `{"global":{"hub":"mirror.example.com/istio","tag":"1.30.8","proxy":{"image":"proxy"}}}`, "mirror.example.com/istio/proxy:1.30.8"},
		{"full reference", `{"global":{"hub":"docker.io/istio","tag":"1.30.8","proxy":{"image":"mirror.example.com/proxyv2:x"}}}`, "mirror.example.com/proxyv2:x"},
		{"variant", `{"global":{"hub":"docker.io/istio","tag":"1.30.8","variant":"distroless"}}`, "docker.io/istio/proxyv2:1.30.8-distroless"},
		{"variant replaces a suffix", `{"global":{"hub":"docker.io/istio","tag":"1.30.8-debug","variant":"distroless"}}`, "docker.io/istio/proxyv2:1.30.8-distroless"},
		{"default variant strips a suffix", `{"global":{"hub":"docker.io/istio","tag":"1.30.8-distroless","variant":"default"}}`, "docker.io/istio/proxyv2:1.30.8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := IstioProxyImage(context.Background(), injectorClient(tc.values), "istio-system", "")
			if err != nil || got.Ref != tc.want {
				t.Errorf("IstioProxyImage = %q, %v; want %q", got.Ref, err, tc.want)
			}
		})
	}
}

// The pull secrets Istio adds to an injected pod come with the image.
func TestProxyImage_PullSecrets(t *testing.T) {
	got, err := IstioProxyImage(context.Background(), injectorClient(`{"global":{"hub":"r.example.com/istio","tag":"1.30.8","imagePullSecrets":["istio-pull"]}}`), "istio-system", "")
	if err != nil || len(got.PullSecrets) != 1 || got.PullSecrets[0] != "istio-pull" {
		t.Errorf("IstioProxyImage = %+v, %v; want the istio-pull secret", got, err)
	}
}

func TestProxyImage_NoImage(t *testing.T) {
	_, err := IstioProxyImage(context.Background(), injectorClient(`{"global":{"tag":"1.30.8"}}`), "istio-system", "")
	if !errors.Is(err, ErrNoProxyImage) {
		t.Errorf("err = %v, want ErrNoProxyImage", err)
	}
}

func TestProxyImage_NoInjector(t *testing.T) {
	c := fake.NewClientBuilder().Build()
	if _, err := IstioProxyImage(context.Background(), c, "istio-system", ""); !errors.Is(err, ErrNoInjector) {
		t.Errorf("err = %v, want ErrNoInjector", err)
	}
}

// A revision selects its own injector ConfigMap.
func TestProxyImage_Revision(t *testing.T) {
	c := fake.NewClientBuilder().WithObjects(
		injectorConfigMap("istio-sidecar-injector", "default", `{"global":{"hub":"docker.io/istio","tag":"1.29.0"}}`),
		injectorConfigMap("istio-sidecar-injector-canary", "canary", `{"global":{"hub":"docker.io/istio","tag":"1.30.8"}}`),
	).Build()
	got, err := IstioProxyImage(context.Background(), c, "istio-system", "canary")
	if err != nil || got.Ref != "docker.io/istio/proxyv2:1.30.8" {
		t.Errorf("IstioProxyImage = %q, %v; want the canary injector's image", got.Ref, err)
	}
}

func injectorClient(values string) client.Client {
	return fake.NewClientBuilder().WithObjects(injectorConfigMap("istio-sidecar-injector", "default", values)).Build()
}

func injectorConfigMap(name, rev, values string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "istio-system", Labels: map[string]string{"istio.io/rev": rev}},
		Data:       map[string]string{"values": values},
	}
}
