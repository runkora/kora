package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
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

// A Plane retry carries a new X-Plane-Delivery and the same event_id, and is
// one delivery. A trigger matches the work item's new state.
func TestIngest_PlaneRetryIsOneDelivery(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	const secret = "plane_wh_secret"
	resp := integrationSource(t, deps.sources, "plane-kora", ProviderPlane, secret)
	if !deps.sources.registry.IntegrationOnly(ProviderPlane) {
		t.Error("a plane source exists only as an Integration's child")
	}
	tr, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: resp.ID, Name: "done", AgentTypeID: "at-1", EventType: "workitem.updated",
		MatchCondition: map[string][]string{"data.state_id": {"s-done"}},
		PromptTemplate: "{{ data.name }} ({{ data.sequence_id }}) moved from {{ previous_attributes.state_id }}",
	})
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}

	body := []byte(`{"version":"v2","delivery_id":"d-1","event_id":"ev-1","event":"workitem.updated",` +
		`"data":{"name":"Fix the login","sequence_id":42,"state_id":"s-done","updated_by_id":"u-1"},"previous_attributes":{"state_id":"s-open"}}`)
	res, err := svc.Ingest(ctx, resp.ID, planeHeaders(secret, "d-1", body), body)
	if err != nil || res.Outcome != IngestAccepted {
		t.Fatalf("first attempt = (%+v, %v), want accepted", res, err)
	}
	if d := deps.repo.lastDelivery(); d.ProviderDeliveryID != "ev-1" || d.EventType != "workitem.updated" {
		t.Errorf("delivery id %q event %q, want the event_id and workitem.updated", d.ProviderDeliveryID, d.EventType)
	}
	waitFor(t, func() bool { return len(deps.repo.pendingFor(tr.ID)) == 1 })

	res, err = svc.Ingest(ctx, resp.ID, planeHeaders(secret, "d-2", body), body)
	if err != nil || res.Outcome != IngestDuplicate {
		t.Errorf("retry = (%+v, %v), want a duplicate", res, err)
	}
	if res, err = svc.Ingest(ctx, resp.ID, planeHeaders("other", "d-3", body), body); err == nil {
		t.Errorf("a body signed with another secret = %+v, want refused", res)
	}
}
