package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// applySource applies a source with the config its Integration projects.
func applySource(t *testing.T, sources *SourceService, provider, name, config, secret string) (string, declarative.Result) {
	t.Helper()
	spec, err := json.Marshal(v1alpha1.TriggerSourceSpec{
		Provider: provider, Enabled: true, SigningSecretRef: v1alpha1.SecretKeyRef{Name: name, Key: "secret"},
		Config: &runtime.RawExtension{Raw: []byte(config)},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := sources.Apply(context.Background(), declarative.Item{
		TenantID: testTenant, Name: name, UID: "uid-" + name, Generation: 1, Spec: spec, Secret: []byte(secret), Integration: name,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return res.ID, res
}

// gitlabHeaders is one token-mode delivery attempt as GitLab sends it.
func gitlabHeaders(token, idempotencyKey string) http.Header {
	return http.Header{"X-Gitlab-Token": {token}, "Idempotency-Key": {idempotencyKey}, "X-Gitlab-Event": {"Note Hook"}}
}

// A GitLab comment starts a run that links its merge request, a retry is one
// delivery, and a delivery from a project outside the group is refused with
// its own reason.
func TestIngest_GitLabTokenSource(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	const secret = "shared-hook-token"
	sourceID, res := applySource(t, deps.sources, ProviderGitLab, "gitlab-example", `{"group":"example-org","verification":"token"}`, secret)
	if res.Outcome != declarative.OutcomeProjected {
		t.Fatalf("Apply gitlab source: outcome %q (%s)", res.Outcome, res.Message)
	}
	if _, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: sourceID, Name: "review", AgentTypeID: "at-1", EventType: "note",
		PromptTemplate: "{{ user.username }} said {{ object_attributes.note }}",
	}); err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}

	body := []byte(`{"object_kind":"note","event_type":"note","user":{"id":7,"username":"dana"},` +
		`"project":{"path_with_namespace":"example-org/platform"},"object_attributes":{"note":"please review"},` +
		`"merge_request":{"iid":12,"url":"https://gitlab.example.org/example-org/platform/-/merge_requests/12"}}`)
	if ingest, err := svc.Ingest(ctx, sourceID, gitlabHeaders(secret, "idem-1"), body); err != nil || ingest.Outcome != IngestAccepted {
		t.Fatalf("delivery = (%+v, %v), want accepted", ingest, err)
	}
	if d := deps.repo.lastDelivery(); d.ProviderDeliveryID != "idem-1" || d.EventType != "note" {
		t.Errorf("delivery id %q event %q", d.ProviderDeliveryID, d.EventType)
	}
	if ingest, err := svc.Ingest(ctx, sourceID, gitlabHeaders(secret, "idem-1"), body); err != nil || ingest.Outcome != IngestDuplicate {
		t.Errorf("retry = (%+v, %v), want a duplicate", ingest, err)
	}
	drainPending(t, svc, deps.repo)
	call, ok := deps.agents.lastCall()
	if !ok {
		t.Fatal("no run was started")
	}
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/merge_requests/12", Label: "example-org/platform!12", Provider: "gitlab"}}
	if !reflect.DeepEqual(call.sources, want) {
		t.Errorf("start sources = %+v, want %+v", call.sources, want)
	}

	outside := []byte(`{"object_kind":"note","user":{"id":7,"username":"dana"},"project":{"path_with_namespace":"other-org/outside"}}`)
	if _, err := svc.Ingest(ctx, sourceID, gitlabHeaders(secret, "idem-2"), outside); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("outside delivery = %v, want ErrSignatureInvalid", err)
	}
	if src, _ := deps.repo.GetSourceByID(ctx, sourceID); src.LastRejectionReason != integrations.ErrOutsideAccount.Error() {
		t.Errorf("rejection reason = %q", src.LastRejectionReason)
	}
	if _, err := svc.Ingest(ctx, sourceID, gitlabHeaders("wrong", "idem-3"), body); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("wrong token = %v, want ErrSignatureInvalid", err)
	}
	if src, _ := deps.repo.GetSourceByID(ctx, sourceID); src.LastRejectionReason != "invalid signature" {
		t.Errorf("rejection reason = %q", src.LastRejectionReason)
	}
}

// A signing source whose secret is not a Standard Webhooks key is refused at
// apply, and the same secret is accepted in token mode.
func TestApply_GitLabSigningNeedsAKey(t *testing.T) {
	_, deps := newTestService(t)
	if _, res := applySource(t, deps.sources, ProviderGitLab, "gitlab-signing", `{"group":"example-org","verification":"signing"}`, "plain-secret!!"); res.Outcome == declarative.OutcomeProjected {
		t.Errorf("signing source with a plain secret: outcome %q, want refused", res.Outcome)
	}
	if _, res := applySource(t, deps.sources, ProviderGitLab, "gitlab-token", `{"group":"example-org","verification":"token"}`, "plain-secret!!"); res.Outcome != declarative.OutcomeProjected {
		t.Errorf("token source: outcome %q (%s), want projected", res.Outcome, res.Message)
	}
}

// A declared generic Standard Webhooks source with a key that does not decode
// reports one validation prefix.
func TestApply_StandardWebhooksSecretMessage(t *testing.T) {
	_, deps := newTestService(t)
	_, res := applySource(t, deps.sources, ProviderGeneric, "generic-std", `{"verification":{"method":"standard_webhooks"}}`, "plain-secret!!")
	if want := "validation failed: signing_secret must be base64, with an optional whsec_ prefix"; res.Message != want {
		t.Errorf("message = %q, want %q", res.Message, want)
	}
}
