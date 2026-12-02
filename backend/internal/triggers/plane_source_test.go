package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

// planeHeaders signs body the way Plane does, for one delivery attempt.
func planeHeaders(secret, delivery string, body []byte) http.Header {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return http.Header{
		"X-Plane-Signature": {hex.EncodeToString(mac.Sum(nil))},
		"X-Plane-Event":     {"workitem.updated"},
		"X-Plane-Delivery":  {delivery},
	}
}

// planeSource applies a plane source with the config a Plane Integration projects.
func planeSource(t *testing.T, sources *SourceService, config string, secret string) (string, declarative.Result) {
	t.Helper()
	spec, err := json.Marshal(v1alpha1.TriggerSourceSpec{
		Provider: ProviderPlane, Enabled: true, SigningSecretRef: v1alpha1.SecretKeyRef{Name: "plane-kora", Key: "secret"},
		Config: &runtime.RawExtension{Raw: []byte(config)},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := sources.Apply(context.Background(), declarative.Item{TenantID: testTenant, Name: "plane-kora", UID: "uid-plane", Generation: 1, Spec: spec, Secret: []byte(secret)})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return res.ID, res
}

// A plane source needs the workspace URL the Integration projects.
func TestPlaneSource_NeedsTheWorkspaceURL(t *testing.T) {
	_, deps := newTestService(t)
	for _, config := range []string{`{}`, `{"workspace_url":"plane.example.org/kora"}`} {
		if _, res := planeSource(t, deps.sources, config, "s"); res.Outcome != declarative.OutcomeInvalid {
			t.Errorf("config %s: outcome %q, want Invalid", config, res.Outcome)
		}
	}
}

// A Plane retry carries a new X-Plane-Delivery and the same event_id, and is
// one delivery. The run it starts links the work item.
func TestIngest_PlaneRetryIsOneDelivery(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	const secret = "plane_wh_secret"
	sourceID, res := planeSource(t, deps.sources, `{"workspace_url":"https://plane.example.org/kora"}`, secret)
	if res.Outcome != declarative.OutcomeProjected {
		t.Fatalf("Apply plane source: outcome %q (%s)", res.Outcome, res.Message)
	}
	if !deps.sources.registry.IntegrationOnly(ProviderPlane) {
		t.Error("a plane source exists only as an Integration's child")
	}
	tr, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: sourceID, Name: "done", AgentTypeID: "at-1", EventType: "workitem.updated",
		MatchCondition: map[string][]string{"data.state_id": {"s-done"}},
		PromptTemplate: "{{ data.name }} ({{ data.sequence_id }}) moved from {{ previous_attributes.state_id }}",
	})
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}

	body := []byte(`{"version":"v2","delivery_id":"d-1","event_id":"ev-1","event":"workitem.updated",` +
		`"data":{"id":"wi-1","project_id":"p-1","name":"Fix the login","sequence_id":42,"state_id":"s-done","updated_by_id":"u-1"},"previous_attributes":{"state_id":"s-open"}}`)
	ingest, err := svc.Ingest(ctx, sourceID, planeHeaders(secret, "d-1", body), body)
	if err != nil || ingest.Outcome != IngestAccepted {
		t.Fatalf("first attempt = (%+v, %v), want accepted", ingest, err)
	}
	if d := deps.repo.lastDelivery(); d.ProviderDeliveryID != "ev-1" || d.EventType != "workitem.updated" {
		t.Errorf("delivery id %q event %q, want the event_id and workitem.updated", d.ProviderDeliveryID, d.EventType)
	}
	waitFor(t, func() bool { return len(deps.repo.pendingFor(tr.ID)) == 1 })

	ingest, err = svc.Ingest(ctx, sourceID, planeHeaders(secret, "d-2", body), body)
	if err != nil || ingest.Outcome != IngestDuplicate {
		t.Errorf("retry = (%+v, %v), want a duplicate", ingest, err)
	}
	if ingest, err = svc.Ingest(ctx, sourceID, planeHeaders("other", "d-3", body), body); err == nil {
		t.Errorf("a body signed with another secret = %+v, want refused", ingest)
	}

	drainPending(t, svc, deps.repo)
	call, ok := deps.agents.lastCall()
	if !ok {
		t.Fatal("no run was started")
	}
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://plane.example.org/kora/projects/p-1/issues/wi-1/", Label: "Plane work item 42", Provider: "plane"}}
	if !reflect.DeepEqual(call.sources, want) {
		t.Errorf("start sources = %+v, want %+v", call.sources, want)
	}
}
