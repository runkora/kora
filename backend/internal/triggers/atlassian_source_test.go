package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"reflect"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

const atlassianSecret = "jira-webhook-secret"

// atlassianHeaders is one signed delivery attempt as Jira sends it.
func atlassianHeaders(method, id string, body []byte) http.Header {
	mac := hmac.New(sha256.New, []byte(atlassianSecret))
	mac.Write(body)
	return http.Header{
		"X-Hub-Signature":                {method + "=" + hex.EncodeToString(mac.Sum(nil))},
		"X-Atlassian-Webhook-Identifier": {id},
	}
}

// A Jira comment starts a run that links its issue, a retry is one delivery,
// a delivery from another site is refused with its own reason, a comment an
// app posts matches no trigger, and only a sha256 signature is checked.
func TestIngest_AtlassianSource(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	sourceID, res := applySource(t, deps.sources, ProviderAtlassian, "atlassian-example", `{"site":"example-org.atlassian.net","cloudId":"0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11"}`, atlassianSecret)
	if res.Outcome != declarative.OutcomeProjected {
		t.Fatalf("Apply atlassian source: outcome %q (%s)", res.Outcome, res.Message)
	}
	if _, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: sourceID, Name: "triage", AgentTypeID: "at-1", EventType: "comment_created",
		PromptTemplate: "{{ comment.author.displayName }} said {{ comment.body }} on {{ issue.key }}",
	}); err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}

	body := []byte(`{"webhookEvent":"comment_created","comment":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001/comment/10100",` +
		`"body":"please look","author":{"accountId":"712020:aa","displayName":"Dana Lee","accountType":"atlassian"}},` +
		`"issue":{"id":"10001","self":"https://example-org.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`)
	signed := atlassianHeaders("sha256", "d-1", body)
	if ingest, err := svc.Ingest(ctx, sourceID, signed, body); err != nil || ingest.Outcome != IngestAccepted {
		t.Fatalf("delivery = (%+v, %v), want accepted", ingest, err)
	}
	if d := deps.repo.lastDelivery(); d.ProviderDeliveryID != "d-1" || d.EventType != "comment_created" {
		t.Errorf("delivery id %q event %q", d.ProviderDeliveryID, d.EventType)
	}
	if ingest, err := svc.Ingest(ctx, sourceID, signed, body); err != nil || ingest.Outcome != IngestDuplicate {
		t.Errorf("retry = (%+v, %v), want a duplicate", ingest, err)
	}
	drainPending(t, svc, deps.repo)
	call, ok := deps.agents.lastCall()
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://example-org.atlassian.net/browse/KORA-12", Label: "KORA-12", Provider: "atlassian",
		Object: &agentsclient.RunObject{Key: "atlassian:example-org.atlassian.net/KORA-12", Kind: "issue", Ref: "KORA-12", Linkable: true, ExternalID: "10001"}}}
	if !ok || !reflect.DeepEqual(call.sources, want) {
		t.Errorf("start sources = %+v (started %v), want %+v", call.sources, ok, want)
	}

	app := []byte(`{"webhookEvent":"comment_created","comment":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001/comment/10101",` +
		`"author":{"accountId":"712020:bot","accountType":"app"}},"issue":{"self":"https://example-org.atlassian.net/rest/api/2/issue/10001","key":"KORA-12"}}`)
	if ingest, err := svc.Ingest(ctx, sourceID, atlassianHeaders("sha256", "d-2", app), app); err != nil || ingest.Outcome != IngestAccepted {
		t.Fatalf("app delivery = (%+v, %v)", ingest, err)
	}
	if d := deps.repo.lastDelivery(); d.EventType != "" {
		t.Errorf("app delivery event %q, want none", d.EventType)
	}

	outside := []byte(`{"webhookEvent":"comment_created","issue":{"self":"https://other.atlassian.net/rest/api/2/issue/1","key":"X-1"}}`)
	if _, err := svc.Ingest(ctx, sourceID, atlassianHeaders("sha256", "d-3", outside), outside); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("outside delivery = %v, want ErrSignatureInvalid", err)
	}
	if src, _ := deps.repo.GetSourceByID(ctx, sourceID); src.LastRejectionReason != integrations.ErrOutsideAccount.Error() {
		t.Errorf("rejection reason = %q", src.LastRejectionReason)
	}
	if _, err := svc.Ingest(ctx, sourceID, atlassianHeaders("sha1", "d-4", body), body); !errors.Is(err, ErrSignatureInvalid) {
		t.Errorf("sha1 = %v, want ErrSignatureInvalid", err)
	}
}
