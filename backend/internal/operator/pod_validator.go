package operator

import (
	"context"
	"net/http"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

// PodValidator checks Envoy and workload identity.
// Agent pods also require identity-proxy and OPA.
type PodValidator struct {
	Config  InjectionConfig
	Client  client.Client
	Decoder admission.Decoder
}

// Handle is called for every pod CREATE in a tenant namespace.
func (v *PodValidator) Handle(ctx context.Context, req admission.Request) admission.Response {
	pod := &corev1.Pod{}
	if err := v.Decoder.Decode(req, pod); err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}

	ns := &corev1.Namespace{}
	if err := v.Client.Get(ctx, types.NamespacedName{Name: req.Namespace}, ns); err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	if ns.Labels[nsLabelRole] != "tenant" {
		return admission.Allowed("not a tenant namespace")
	}

	// The validator checks the creator itself rather than trusting anything the mutator set.
	warmer, err := isSandboxWarmer(ctx, v.Client, req, pod)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, err)
	}
	if warmer {
		return admission.Allowed("sandbox image warmer")
	}

	if reason := v.rejectionReason(pod, ns); reason != "" {
		return admission.Denied(reason)
	}
	return admission.Allowed("kora enforcement attached")
}
