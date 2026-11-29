package preflight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ErrNoInjector marks an Istio revision with no sidecar injector ConfigMap.
var ErrNoInjector = errors.New("no istio-sidecar-injector ConfigMap")

// ErrNoProxyImage marks injector values that name no istio-proxy image.
var ErrNoProxyImage = errors.New("injector values name no proxy image")

// injectorValues holds the fields kora reads from the injector's Helm values.
type injectorValues struct {
	Global struct {
		Hub      string `json:"hub"`
		Tag      any    `json:"tag"`
		Variant  string `json:"variant"`
		Revision string `json:"revision"`
		Proxy    struct {
			Image string `json:"image"`
		} `json:"proxy"`
		ImagePullSecrets []string `json:"imagePullSecrets"`
	} `json:"global"`
	Pilot struct {
		CNI struct {
			Enabled bool `json:"enabled"`
		} `json:"cni"`
	} `json:"pilot"`
}

// readInjectorValues parses the values of the injector ConfigMap for an Istio
// revision. It also returns the revision label it matched.
func readInjectorValues(ctx context.Context, c client.Reader, namespace, revision string) (injectorValues, string, error) {
	rev := firstNonEmpty(revision, "default")
	list := &corev1.ConfigMapList{}
	if err := c.List(ctx, list, client.InNamespace(namespace), client.MatchingLabels{"istio.io/rev": rev}); err != nil {
		return injectorValues{}, rev, fmt.Errorf("list injector ConfigMaps in %q: %w", namespace, err)
	}
	for i := range list.Items {
		cm := &list.Items[i]
		if !strings.HasPrefix(cm.Name, "istio-sidecar-injector") {
			continue
		}
		raw, ok := cm.Data["values"]
		if !ok {
			continue
		}
		var values injectorValues
		if err := json.Unmarshal([]byte(raw), &values); err != nil {
			return injectorValues{}, rev, fmt.Errorf("parse %s values: %w", cm.Name, err)
		}
		return values, rev, nil
	}
	return injectorValues{}, rev, fmt.Errorf("%w with istio.io/rev=%s in %q; is Istio installed for that revision", ErrNoInjector, rev, namespace)
}

// ProxyImage is the istio-proxy image an injector gives a pod, with the pull
// secrets the injector adds to pull it.
type ProxyImage struct {
	Ref         string
	PullSecrets []string
}

// IstioProxyImage returns the istio-proxy image the injector of an Istio revision
// gives a pod. It builds the reference from the values as Istio's ProxyImage does.
func IstioProxyImage(ctx context.Context, c client.Reader, namespace, revision string) (ProxyImage, error) {
	values, _, err := readInjectorValues(ctx, c, namespace, revision)
	if err != nil {
		return ProxyImage{}, err
	}
	ref, err := proxyImage(values)
	if err != nil {
		return ProxyImage{}, err
	}
	return ProxyImage{Ref: ref, PullSecrets: values.Global.ImagePullSecrets}, nil
}

// proxyImage mirrors Istio's ProxyImage. A proxy.image holding a "/" is a full
// reference. Otherwise the reference is hub/image:tag with the variant suffix.
func proxyImage(values injectorValues) (string, error) {
	g := values.Global
	if strings.Contains(g.Proxy.Image, "/") {
		return g.Proxy.Image, nil
	}
	tag := ""
	if g.Tag != nil {
		tag = fmt.Sprint(g.Tag)
	}
	if g.Hub == "" || tag == "" {
		return "", fmt.Errorf("%w: global.hub or global.tag is empty", ErrNoProxyImage)
	}
	return g.Hub + "/" + firstNonEmpty(g.Proxy.Image, "proxyv2") + ":" + variantTag(tag, g.Variant), nil
}

// variantTag swaps a known variant suffix on tag for variant, as Istio does.
func variantTag(tag, variant string) string {
	if variant == "" {
		return tag
	}
	for _, known := range []string{"distroless", "debug"} {
		if before, ok := strings.CutSuffix(tag, "-"+known); ok {
			tag = before
			break
		}
	}
	if variant == "default" {
		return tag
	}
	return tag + "-" + variant
}
