package operator

import (
	"context"
	"errors"
	"net/http"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/runkora/kora/backend/internal/platform/workloadassignment"
)

// PodValidator checks Envoy and workload identity.
// Agent pods also require identity-proxy and OPA.
type PodValidator struct {
	Config  InjectionConfig
	Client  client.Client
	Decoder admission.Decoder

	// SPIRE registers pods by label. Validate their live owners before registration.
	Assignments *workloadassignment.Resolver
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
	if v.Assignments != nil {
		if _, err := v.Assignments.Resolve(ctx, pod); err != nil {
			if errors.Is(err, workloadassignment.ErrDenied) {
				return admission.Denied("workload identity does not match the live tenant and pod owners")
			}
			return admission.Errored(http.StatusInternalServerError, err)
		}
	}
	return admission.Allowed("kora enforcement attached")
}
