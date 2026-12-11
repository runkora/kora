package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"testing"
	"time"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// gitlabSecret is a whsec_ signing token. gitlabKey is its key.
const gitlabSecret = "whsec_MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

var gitlabKey = []byte("0123456789abcdef0123456789abcdef")

// gitlabHeaders is one signed delivery attempt as GitLab sends it.
func gitlabHeaders(key []byte, id string, body []byte) http.Header {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	return http.Header{
		"Webhook-Id": {id}, "Webhook-Timestamp": {ts}, "Idempotency-Key": {id}, "X-Gitlab-Event": {"Note Hook"},
		"Webhook-Signature": {"v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))},
	}
}

// A GitLab comment starts a run that links its merge request, a retry is one
// delivery, a delivery from a project outside the group is refused with its
// own reason, and a secret token header is no signature.
func TestIngest_GitLabSource(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	sourceID, res := applySource(t, deps.sources, ProviderGitLab, "gitlab-example", `{"group":"example-org"}`, gitlabSecret)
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
	signed := gitlabHeaders(gitlabKey, "d-1", body)
	if ingest, err := svc.Ingest(ctx, sourceID, signed, body); err != nil || ingest.Outcome != IngestAccepted {
		t.Fatalf("delivery = (%+v, %v), want accepted", ingest, err)
	}
	if d := deps.repo.lastDelivery(); d.ProviderDeliveryID != "d-1" || d.EventType != "note" {
		t.Errorf("delivery id %q event %q", d.ProviderDeliveryID, d.EventType)
	}
	if ingest, err := svc.Ingest(ctx, sourceID, signed, body); err != nil || ingest.Outcome != IngestDuplicate {
		t.Errorf("retry = (%+v, %v), want a duplicate", ingest, err)
	}
	drainPending(t, svc, deps.repo)
	call, ok := deps.agents.lastCall()
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://gitlab.example.org/example-org/platform/-/merge_requests/12", Label: "example-org/platform!12", Provider: "gitlab",
		Object: &agentsclient.RunObject{Key: "gitlab:gitlab.example.org/example-org/platform!12", Kind: "pull_request", Linkable: true}}}
	if !ok || !reflect.DeepEqual(call.sources, want) {
		t.Errorf("start sources = %+v (started %v), want %+v", call.sources, ok, want)
	}

	outside := []byte(`{"object_kind":"note","user":{"id":7,"username":"dana"},"project":{"path_with_namespace":"other-org/outside"}}`)
	if _, err := svc.Ingest(ctx, sourceID, gitlabHeaders(gitlabKey, "d-2", outside), outside); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("outside delivery = %v, want ErrSignatureInvalid", err)
	}
	if src, _ := deps.repo.GetSourceByID(ctx, sourceID); src.LastRejectionReason != integrations.ErrOutsideAccount.Error() {
		t.Errorf("rejection reason = %q", src.LastRejectionReason)
	}
	tokenOnly := http.Header{"X-Gitlab-Token": {gitlabSecret}, "Idempotency-Key": {"d-3"}}
	if _, err := svc.Ingest(ctx, sourceID, tokenOnly, body); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("secret token only = %v, want ErrSignatureInvalid", err)
	}
	if src, _ := deps.repo.GetSourceByID(ctx, sourceID); src.LastRejectionReason != "invalid signature" {
		t.Errorf("rejection reason = %q", src.LastRejectionReason)
	}
}

// A source whose secret is not a Standard Webhooks key is refused at apply.
func TestApply_GitLabNeedsASigningKey(t *testing.T) {
	_, deps := newTestService(t)
	if _, res := applySource(t, deps.sources, ProviderGitLab, "gitlab-plain", `{"group":"example-org"}`, "plain-secret!!"); res.Outcome == declarative.OutcomeProjected {
		t.Errorf("plain secret: outcome %q, want refused", res.Outcome)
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
