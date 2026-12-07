package triggers

import (
	"context"
	"reflect"
	"testing"
	"time"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestAlertmanagerObjects(t *testing.T) {
	a := &alertmanagerAdapter{}
	got := sourceLinks(a, "firing", decodeBody([]byte(`{"externalURL":"https://am.example","alerts":[{"generatorURL":"https://prom.example/graph"}]}`)))
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://prom.example/graph", Label: "Alert", Provider: "alertmanager"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("links = %+v, want %+v", got, want)
	}
	objs := a.Objects("firing", decodeBody([]byte(`{"groupKey":"{}:{alertname=\"x\"}","externalURL":"https://AM.example","alerts":[{}]}`)))
	if len(objs) != 1 || objs[0].URL != "https://AM.example" || objs[0].Provider != "alertmanager" {
		t.Fatalf("fallback links = %+v, want externalURL", objs)
	}
	if o := objs[0].Object; o == nil || o.Instance != "am.example" || len(o.Path) != 64 || !o.Linkable {
		t.Errorf("alert group object = %+v", o)
	}
	if objs := a.Objects("firing", decodeBody([]byte(`{"externalURL":"https://am.example","alerts":[{}]}`))); objs[0].Object != nil {
		t.Errorf("object without a group key = %+v, want none", objs[0].Object)
	}
	if got := a.Objects("firing", decodeBody([]byte(`{}`))); len(got) != 0 {
		t.Errorf("links = %+v, want none", got)
	}
}

func TestGenericSourceLinks_None(t *testing.T) {
	if got := sourceLinks(&genericAdapter{}, "x", decodeBody([]byte(`{"url":"https://x.example"}`))); got != nil {
		t.Errorf("links = %+v, want none", got)
	}
}

func TestSourcesFromFields_IgnoresMalformed(t *testing.T) {
	if got := sourcesFromFields(map[string]string{metaSourceLinks: "{not json"}); got != nil {
		t.Errorf("got %+v, want none", got)
	}
	links := []agentsclient.RunSource{{Kind: "trigger", URL: "https://x.example", Label: "L"}}
	if got := sourcesFromFields(map[string]string{metaSourceLinks: encodeSourceLinks(links)}); !reflect.DeepEqual(got, links) {
		t.Errorf("round trip = %+v, want %+v", got, links)
	}
}

// A Slack delivery fans out to a start call that carries the thread link.
func TestIngest_SlackStartCarriesSourceLink(t *testing.T) {
	svc, deps := newTestService(t)
	ctx := context.Background()
	const secret = "slack-signing-secret"
	resp := integrationSource(t, deps.sources, "slack", ProviderSlack, secret)
	tr, err := deps.triggers.CreateTrigger(ctx, testTenant, nil, CreateTriggerRequest{
		SourceID: resp.ID, Name: "mention", AgentTypeID: "at-1", EventType: "mention", PromptTemplate: "{{ text }}",
	})
	if err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}
	body := []byte(`{"type":"event_callback","team_id":"T1","event_id":"Ev1","event":{"type":"app_mention","user":"u1","text":"hi","ts":"1700000000.000200","thread_ts":"1700000000.000100","channel":"C1","channel_type":"channel"}}`)
	if res, err := svc.Ingest(ctx, resp.ID, slackHeaders(secret, time.Now().Unix(), body), body); err != nil || res.Outcome != IngestAccepted {
		t.Fatalf("Ingest = (%+v, %v)", res, err)
	}
	waitFor(t, func() bool { return len(deps.repo.pendingFor(tr.ID)) == 1 })
	drainPending(t, svc, deps.repo)

	call, ok := deps.agents.lastCall()
	if !ok {
		t.Fatal("no run was started")
	}
	want := []agentsclient.RunSource{{Kind: "trigger", URL: "https://app.slack.com/client/T1/C1/thread/C1-1700000000.000100", Label: "Slack thread", Provider: "slack",
		Object: &agentsclient.RunObject{Key: "slack:T1/C1/1700000000.000100", Kind: "thread", Linkable: true}}}
	if !reflect.DeepEqual(call.sources, want) {
		t.Errorf("start sources = %+v, want %+v", call.sources, want)
	}
}

// A join sends the links over the wire.
func TestJoinRun_SendsSources(t *testing.T) {
	svc, deps := newTestService(t)
	links := []agentsclient.RunSource{{Kind: "trigger", URL: "https://x.example/t", Label: "L"}}
	refs := []agentsclient.RunReference{{Provider: "atlassian", Ref: "KORA-12", Field: "branch"}}
	if err := svc.joinRun(context.Background(), Trigger{ID: "t-1", Name: "n"}, "tok", "run-1", "hello", "d-1", eventChain{linkRun: "r-0", linkAgent: "a"}, runLinks{sources: links, references: refs}, nil, nil); err != nil {
		t.Fatalf("joinRun: %v", err)
	}
	deps.agents.mu.Lock()
	defer deps.agents.mu.Unlock()
	if len(deps.agents.messages) != 1 || !reflect.DeepEqual(deps.agents.messages[0].sources, links) || deps.agents.messages[0].linkRunID != "r-0" ||
		deps.agents.messages[0].linkAgent != "a" || !reflect.DeepEqual(deps.agents.messages[0].references, refs) {
		t.Errorf("messages = %+v, want one carrying %+v", deps.agents.messages, links)
	}
}

// A GitHub pull request's branch and title cite a Jira key, which both key-shaped integrations offer.
func TestDeliveryReferences(t *testing.T) {
	def, ok := integrations.ByProvider("github")
	if !ok {
		t.Fatal("github is not registered")
	}
	doc := decodeBody([]byte(`{"pull_request":{"head":{"ref":"feat/KORA-12-retry"},"title":"KORA-12: retry, see KORA-12 and OPS-3"}}`))
	got := deliveryReferences(def.Events.Adapter(), "pull_request", doc)
	want := []agentsclient.RunReference{
		{Provider: "atlassian", Ref: "KORA-12", Field: "branch"},
		{Provider: "plane", Ref: "KORA-12", Field: "branch"},
		{Provider: "atlassian", Ref: "OPS-3", Field: "title"},
		{Provider: "plane", Ref: "OPS-3", Field: "title"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("references = %+v, want %+v", got, want)
	}
	if got := deliveryReferences(&genericAdapter{}, "x", doc); got != nil {
		t.Errorf("an adapter with no text fields has references %+v", got)
	}
	fields := map[string]string{metaSourceRefs: encodeJSON(want)}
	if got := linksFromFields(fields).references; !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %+v", got)
	}
}
