// Package workloadidentity issues SPIFFE certificates for live Kubernetes workloads.
package workloadidentity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"
	auth "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/workloadassignment"
)

const audience = "runkora.io/workload-identity"

var errDenied = workloadassignment.ErrDenied

type attestor struct {
	api     client.WithWatch
	domain  spiffeid.TrustDomain
	system  string
	gateway string
}

func (a attestor) resolver() workloadassignment.Resolver {
	return workloadassignment.Resolver{Reader: a.api, Domain: a.domain, SystemNamespace: a.system, Gateway: a.gateway}
}

func (a attestor) authenticate(ctx context.Context, proof string) (*v1.Pod, error) {
	review := &auth.TokenReview{Spec: auth.TokenReviewSpec{Token: proof, Audiences: []string{audience}}}
	if err := a.api.Create(ctx, review); err != nil {
		// An API error can echo even a truncated bearer proof.
		return nil, errors.New("token review unavailable")
	}
	status := review.Status
	// Rejected tokens can carry an authenticator error. Never log that field.
	if status.Error != "" || !status.Authenticated || !slices.Equal(status.Audiences, []string{audience}) {
		return nil, errDenied
	}
	user := status.User
	parts := strings.Split(user.Username, ":")
	uid, names := user.Extra["authentication.kubernetes.io/pod-uid"], user.Extra["authentication.kubernetes.io/pod-name"]
	if len(parts) != 4 || parts[0] != "system" || parts[1] != "serviceaccount" || len(uid) != 1 || len(names) != 1 || uid[0] == "" {
		return nil, errDenied
	}
	p, err := a.resolver().LivePod(ctx, client.ObjectKey{Namespace: parts[2], Name: names[0]}, types.UID(uid[0]))
	if err != nil {
		return nil, fmt.Errorf("read workload: %w", err)
	}
	if p.Spec.ServiceAccountName != parts[3] || !isolated(p) {
		return nil, errDenied
	}
	return p, nil
}

// Wait only for an already issued pool identity. A watch event wakes the
// request but never authorizes issuance: the proof and assignment are read again.
func (a attestor) attest(ctx context.Context, proof string, wait time.Duration) (spiffeid.ID, error) {
	p, err := a.authenticate(ctx, proof)
	if err != nil {
		return spiffeid.ID{}, err
	}
	id, err := a.resolver().Resolve(ctx, p)
	if err != nil || wait <= 0 || p.Labels[workloadassignment.PoolLabel] != "true" {
		return id, err
	}
	err = a.awaitChange(ctx, p, wait)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return spiffeid.ID{}, nil
	}
	if err != nil {
		return spiffeid.ID{}, err
	}
	return a.attest(ctx, proof, 0)
}

func (a attestor) awaitChange(ctx context.Context, p *v1.Pod, wait time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	w, err := a.api.Watch(ctx, &v1.PodList{}, client.InNamespace(p.Namespace), client.MatchingFields{"metadata.name": p.Name},
		&client.ListOptions{Raw: &meta.ListOptions{ResourceVersion: p.ResourceVersion}})
	if err != nil {
		return fmt.Errorf("watch pool bind: %w", err)
	}
	defer w.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e, ok := <-w.ResultChan():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !ok || e.Type == watch.Error {
				return errors.New("pool watch interrupted")
			}
			if e.Type == watch.Deleted {
				return errDenied
			}
			if obj, ok := e.Object.(*v1.Pod); ok && (obj.UID != p.UID || obj.Labels[workloadassignment.PoolLabel] != "true") {
				return nil
			}
		}
	}
}

// Check the admitted pod, including any volumes added by other mutating webhooks.
func isolated(p *v1.Pod) bool {
	if p.Spec.HostNetwork || p.Spec.HostPID || (p.Spec.ShareProcessNamespace != nil && *p.Spec.ShareProcessNamespace) || len(p.Spec.EphemeralContainers) > 0 {
		return false
	}
	helper := false
	for _, c := range slices.Concat(p.Spec.InitContainers, p.Spec.Containers) {
		if isHelper(c) {
			helper = true
			continue
		}
		for _, m := range c.VolumeMounts {
			if m.Name == "kora-proof" || m.Name == "kora-sds" && c.Name != "kora-envoy" || m.Name == "kora-svid" && c.Name != "identity-proxy" {
				return false
			}
		}
	}
	return helper && privateProof(p.Spec.Volumes)
}

func privateProof(volumes []v1.Volume) bool {
	for _, v := range volumes {
		if v.Projected == nil || v.Name == "kora-proof" {
			continue
		}
		for _, source := range v.Projected.Sources {
			if t := source.ServiceAccountToken; t != nil && t.Audience == audience {
				return false
			}
		}
	}
	return true
}

func isHelper(c v1.Container) bool {
	return c.Name == "workload-identity" && slices.Equal(c.Command, []string{"/app/kora", "helper"}) && c.SecurityContext != nil && c.SecurityContext.RunAsUser != nil && *c.SecurityContext.RunAsUser == 1350
}
