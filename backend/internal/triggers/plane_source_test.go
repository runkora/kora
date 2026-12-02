package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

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
	res, err := sources.Apply(context.Background(), declarative.Item{
		TenantID: testTenant, Name: "plane-kora", UID: "uid-plane", Generation: 1, Spec: spec, Secret: []byte(secret), Integration: "plane-kora",
	})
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
	keys := &fakeObjectKeys{keys: map[string]string{"p-1": "FAC"}}
	svc.SetSenderLinks(nil, func(context.Context) (string, error) { return "system-token", nil })
	svc.SetObjectKeys(keys)

	// A delivery no trigger matches asks identity for no key.
	unmatched := []byte(`{"version":"v2","event_id":"ev-0","event":"workitem.updated","data":{"id":"wi-0","project_id":"p-1","sequence_id":41,"state_id":"s-open"}}`)
	if ingest, err := svc.Ingest(ctx, sourceID, planeHeaders(secret, "d-0", unmatched), unmatched); err != nil || ingest.Outcome != IngestAccepted {
		t.Fatalf("unmatched delivery = (%+v, %v)", ingest, err)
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
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://plane.example.org/kora/projects/p-1/issues/wi-1/", Label: "FAC-42", Provider: "plane"}}
	if !reflect.DeepEqual(call.sources, want) {
		t.Errorf("start sources = %+v, want %+v", call.sources, want)
	}
	if len(keys.asked) != 1 {
		t.Errorf("identity asked %d times, want once for the matched delivery", len(keys.asked))
	}
}

// fakeObjectKeys answers project identifiers and records each ask.
type fakeObjectKeys struct {
	keys  map[string]string
	err   error
	asked []string
}

func (f *fakeObjectKeys) ResolveObjectKey(_ context.Context, bearer, tenantID, integration, object string) (string, error) {
	f.asked = append(f.asked, bearer+" "+tenantID+" "+integration+" "+object)
	return f.keys[object], f.err
}

// A Plane link shows the work item key identity reads, and keeps the adapter's
// label when identity answers no key or fails.
func TestDeliveryLinks_PlaneKey(t *testing.T) {
	svc, deps := newTestService(t)
	adapter, err := deps.sources.registry.ForSource(WebhookSource{Provider: ProviderPlane, Config: map[string]any{"workspace_url": "https://plane.example.org/kora"}})
	if err != nil {
		t.Fatal(err)
	}
	src := WebhookSource{ID: "src-1", TenantID: testTenant, Provider: ProviderPlane, Integration: "plane-kora"}
	doc := decodeBody([]byte(`{"data":{"id":"wi-1","project_id":"p-1","sequence_id":161}}`))
	label := func() string {
		links := svc.deliveryLinks(context.Background(), src, adapter, "workitem.updated", doc)
		if len(links) != 1 {
			t.Fatalf("links = %+v", links)
		}
		return links[0].Label
	}
	token := func(context.Context) (string, error) { return "system-token", nil }

	keys := &fakeObjectKeys{keys: map[string]string{"p-1": "FAC"}}
	svc.SetSenderLinks(nil, token)
	svc.SetObjectKeys(keys)
	if got := label(); got != "FAC-161" {
		t.Errorf("label = %q, want FAC-161", got)
	}
	if len(keys.asked) != 1 || keys.asked[0] != "system-token "+testTenant+" plane-kora p-1" {
		t.Errorf("asked = %q, want one ask for the project", keys.asked)
	}

	keys.err = errors.New("identity is down")
	if got := label(); got != "Plane work item 161" {
		t.Errorf("label on a failed lookup = %q, want the fallback", got)
	}
	keys.err, keys.keys = nil, nil
	if got := label(); got != "Plane work item 161" {
		t.Errorf("label with no key = %q, want the fallback", got)
	}
	// A token source that does not watch the context still ends at the timeout.
	release := make(chan struct{})
	defer close(release)
	svc.SetSenderLinks(nil, func(context.Context) (string, error) { <-release; return "late", nil })
	keys.keys = map[string]string{"p-1": "FAC"}
	start := time.Now()
	if got := label(); got != "Plane work item 161" || time.Since(start) > senderResolveTimeout+time.Second {
		t.Errorf("blocked token: label %q after %v, want the fallback within the timeout", got, time.Since(start))
	}

	// A source no Integration owns is never looked up.
	svc.SetSenderLinks(nil, token)
	keys.asked = nil
	src.Integration = ""
	if got := label(); got != "Plane work item 161" || len(keys.asked) != 0 {
		t.Errorf("standalone source: label %q after %d asks", got, len(keys.asked))
	}
}
