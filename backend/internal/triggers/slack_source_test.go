package triggers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"
)

// slackHeaders signs body the way Slack does, at the given Unix timestamp.
func slackHeaders(secret string, ts int64, body []byte) http.Header {
	stamp := strconv.FormatInt(ts, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + stamp + ":"))
	mac.Write(body)
	return http.Header{
		"X-Slack-Request-Timestamp": {stamp},
		"X-Slack-Signature":         {"v0=" + hex.EncodeToString(mac.Sum(nil))},
	}
}

func TestSlackAdapter_Registered(t *testing.T) {
	reg, err := NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	a, ok := reg.Get(ProviderSlack)
	if !ok {
		t.Fatal("slack is not registered")
	}
	if _, ok := a.(issuedSecret); !ok {
		t.Error("Slack issues its own signing secret")
	}
	if categoryOf(a) != CategoryChat {
		t.Error("Slack is a chat adapter")
	}
	if got := reg.Catalog(ProviderSlack).EventTypes(); !slices.Equal(got, []string{"direct_message", "mention"}) {
		t.Errorf("event types = %v, want the chat event types", got)
	}
}

// A Slack source reports that it identifies senders, with no roles.
func TestSlackSource_Senders(t *testing.T) {
	_, deps := newTestService(t)
	types, err := deps.sources.ProviderEventTypes(ProviderSlack)
	if err != nil || types.Senders == nil || len(types.Senders.Roles) != 0 {
		t.Errorf("event types = (%+v, %v), want senders with no roles", types, err)
	}
}

// A signed Slack request goes through Ingest: the URL check is answered and
// records nothing, and a mention is recorded and queued with its chat document.
func TestIngest_Slack(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	const secret = "slack-signing-secret"
	resp := integrationSource(t, deps.sources, "slack", ProviderSlack, secret)
	tr, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: resp.ID, Name: "mention", AgentTypeID: "at-1", EventType: "mention",
		PromptTemplate: "{{ text }} from {{ user.id }} in {{ conversation.id }}:{{ thread.id }}:{{ message.id }} by {{ thread.started_by.id }} in a {{ conversation.type }} on {{ platform }}",
	})
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}
	if _, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: resp.ID, Name: "raw", AgentTypeID: "at-1", EventType: "mention", PromptTemplate: "{{ event.text }}",
	}); !errors.Is(err, ErrValidation) {
		t.Errorf("a trigger on a raw Slack path: err = %v, want ErrValidation", err)
	}

	handshake := []byte(`{"token":"x","challenge":"abc123","type":"url_verification"}`)
	res, err := svc.Ingest(ctx, resp.ID, slackHeaders(secret, time.Now().Unix(), handshake), handshake)
	if err != nil || res.Outcome != IngestHandshake || res.Reply["challenge"] != "abc123" {
		t.Fatalf("handshake = (%+v, %v), want the challenge back", res, err)
	}
	if len(deps.repo.allDeliveries()) != 0 {
		t.Fatal("a handshake must record no delivery")
	}

	body := []byte(`{"type":"event_callback","team_id":"T1","event_id":"Ev1","event":{"type":"app_mention","user":"u1","text":"<@U0> hi","ts":"1700000000.000200","thread_ts":"1700000000.000100","parent_user_id":"u2","channel":"C1","channel_type":"channel"}}`)
	res, err = svc.Ingest(ctx, resp.ID, slackHeaders(secret, time.Now().Unix(), body), body)
	if err != nil || res.Outcome != IngestAccepted {
		t.Fatalf("mention = (%+v, %v), want accepted", res, err)
	}
	d := deps.repo.lastDelivery()
	if d.ProviderDeliveryID != "Ev1" || d.EventType != "mention" {
		t.Errorf("delivery id %q event %q, want Ev1 and mention", d.ProviderDeliveryID, d.EventType)
	}
	waitFor(t, func() bool { return len(deps.repo.pendingFor(tr.ID)) == 1 })
	want := map[string]string{"text": "<@U0> hi", "user.id": "U1", "conversation.id": "C1", "thread.id": "1700000000.000100", "message.id": "1700000000.000200", "thread.started_by.id": "U2", "conversation.type": "channel", "platform": "slack"}
	for k, v := range want {
		if got := deps.repo.pendingFor(tr.ID)[0].Fields[k]; got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

// A Slack sender restriction compares uppercased user ids and names no roles.
func TestIngest_SlackSenderRestriction(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	const secret = "slack-signing-secret"
	resp := integrationSource(t, deps.sources, "slack", ProviderSlack, secret)
	req := CreateTriggerRequest{SourceID: resp.ID, Name: "t", AgentTypeID: "at-1", EventType: "mention", PromptTemplate: "{{ text }}",
		SenderRestriction: &SenderRestriction{Roles: []string{"MEMBER"}}}
	if _, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, req); !errors.Is(err, ErrValidation) {
		t.Errorf("a Slack restriction with a role: err = %v, want ErrValidation", err)
	}
	req.SenderRestriction = &SenderRestriction{IDs: []string{"u1"}}
	tr, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, req)
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}

	for _, tc := range []struct{ id, user string }{{"Ev1", "U2"}, {"Ev2", "U1"}} {
		body := []byte(`{"type":"event_callback","team_id":"T1","event_id":"` + tc.id + `","event":{"type":"app_mention","user":"` + tc.user + `","text":"hi","ts":"1","channel":"C1"}}`)
		if res, err := svc.Ingest(ctx, resp.ID, slackHeaders(secret, time.Now().Unix(), body), body); err != nil || res.Outcome != IngestAccepted {
			t.Fatalf("%s = (%+v, %v), want accepted", tc.id, res, err)
		}
	}
	waitFor(t, func() bool { return len(deps.repo.pendingFor(tr.ID)) == 1 })
	for _, d := range deps.repo.allDeliveries() {
		if d.ProviderDeliveryID == "Ev1" {
			waitFor(t, func() bool { return slices.Equal(deps.repo.outcomeStatuses(d.ID), []string{RunStatusFiltered}) })
		}
	}
}
