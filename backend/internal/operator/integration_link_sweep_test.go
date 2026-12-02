package operator

import (
	"context"
	"errors"
	"testing"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
)

// Every sync tells identity which integrations each served tenant has, and a
// deleted integration drops out of the list.
func TestIntegrationRegistrySweepsAccountLinks(t *testing.T) {
	gh := githubIntegration()
	stray := githubIntegration()
	stray.Namespace, stray.UID = "elsewhere", "elsewhere/github-example-org"
	f := newIntegrationFixture(t, gh, stray, githubSecret())

	swept := map[string][]identityclient.IntegrationRef{}
	var fail error
	f.r.Registry.SweepLinks = func(_ context.Context, tenantID string, keep []identityclient.IntegrationRef) error {
		swept[tenantID] = keep
		return fail
	}

	f.reconcile(t, gh)
	want := identityclient.IntegrationRef{Name: gh.Name, UID: string(gh.UID)}
	if len(swept) != 1 || len(swept["example"]) != 1 || swept["example"][0] != want {
		t.Fatalf("swept = %+v, want tenant example keeping %+v", swept, want)
	}

	// An Integration the registry leaves out for its provider keeps its links.
	gh.Spec.Provider = "bitbucket"
	if err := f.c.Update(context.Background(), gh); err != nil {
		t.Fatal(err)
	}
	if err := f.r.Registry.Sync(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(f.registry(t)) != 0 || len(swept["example"]) != 1 || swept["example"][0] != want {
		t.Errorf("swept for an unknown provider = %+v, want %+v kept", swept, want)
	}

	// A failed sweep does not fail the reconcile: the next sync sends the list again.
	fail = errors.New("identity is down")
	f.reconcile(t, gh)
	fail = nil

	if err := f.c.Delete(context.Background(), gh); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(gh)}); err != nil {
		t.Fatal(err)
	}
	// The tenant's last integration is gone, and the tenant is still swept with an empty list.
	if keep, sent := swept["example"]; !sent || keep == nil || len(keep) != 0 {
		t.Errorf("swept after the delete = %+v, want an empty list for tenant example", swept)
	}
}
