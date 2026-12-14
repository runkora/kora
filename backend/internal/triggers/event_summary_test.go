package triggers

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Trimmed GitHub webhook payloads. Field names and shapes follow the real deliveries.
const (
	ghRepo   = `"repository":{"full_name":"example-org/stats-lib","html_url":"https://github.com/example-org/stats-lib"}`
	ghSender = `"sender":{"login":"octo-reviewer","id":583231,"type":"User","html_url":"https://github.com/octo-reviewer"}`
	ghPR     = `"pull_request":{"number":6,"title":"Mean: handle empty input","html_url":"https://github.com/example-org/stats-lib/pull/6","state":"open","draft":false,"merged":false,"additions":17,"deletions":3,"head":{"ref":"fix/mean-empty"},"base":{"ref":"main"}}`
)

func prPreview(status *agentsclient.RunEventStatus) *agentsclient.RunEventPreview {
	return &agentsclient.RunEventPreview{
		Title:   "Mean: handle empty input",
		Facts:   []string{"example-org/stats-lib #6", "fix/mean-empty → main"},
		Added:   new(17),
		Removed: new(3),
		Status:  status,
	}
}

var (
	reviewer = agentsclient.RunEventActor{Name: "octo-reviewer", Kind: "person", URL: "https://github.com/octo-reviewer", ExternalID: "583231"}
	open     = &agentsclient.RunEventStatus{Label: "Open", Tone: "ok"}
	pr6      = agentsclient.RunEventObject{Label: "PR #6", URL: "https://github.com/example-org/stats-lib/pull/6"}
)

func TestAlertmanagerEventSummary(t *testing.T) {
	a := &alertmanagerAdapter{}
	const alerts = `"alerts":[{"labels":{"alertname":"QueueDepthHigh"},"generatorURL":"https://prometheus.example.com/graph?g0.expr=x"},{"labels":{"alertname":"QueueDepthHigh"}}]`
	body := `{"status":"STATUS","commonLabels":{"alertname":"QueueDepthHigh","severity":"critical"},"commonAnnotations":{"summary":"Queue depth above 100"},` + alerts + `}`
	object := agentsclient.RunEventObject{Label: "QueueDepthHigh", URL: "https://prometheus.example.com/graph?g0.expr=x"}
	actor := agentsclient.RunEventActor{Name: "Alertmanager", Kind: "system"}
	tests := []struct {
		name, eventType, status string
		want                    *agentsclient.RunEventSummary
	}{
		{"firing", "alert.firing", "firing", &agentsclient.RunEventSummary{Actor: actor, Verb: "fired", Object: object,
			Preview: &agentsclient.RunEventPreview{Title: "Queue depth above 100", Facts: []string{"critical", "2 alerts"}, Status: &agentsclient.RunEventStatus{Label: "Firing", Tone: "bad"}}}},
		{"resolved", "alert.resolved", "resolved", &agentsclient.RunEventSummary{Actor: actor, Verb: "resolved", Object: object,
			Preview: &agentsclient.RunEventPreview{Title: "Queue depth above 100", Facts: []string{"critical", "2 alerts"}, Status: &agentsclient.RunEventStatus{Label: "Resolved", Tone: "ok"}}}},
		{"unknown", "", "pending", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := decodeBody([]byte(strings.Replace(body, "STATUS", tt.status, 1)))
			got := a.EventSummary(tt.eventType, doc)
			if !reflect.DeepEqual(got, tt.want) {
				g, _ := json.Marshal(got)
				w, _ := json.Marshal(tt.want)
				t.Errorf("summary =\n %s\nwant\n %s", g, w)
			}
		})
	}
}

func TestGenericWebhookHasNoSummaryWithoutAttribution(t *testing.T) {
	meta := map[string]string{}
	addEventSummary(meta, &genericAdapter{}, "webhook", decodeBody([]byte(`{"data":{"title":"t"}}`)))
	if meta[metaEventSummary] != "" {
		t.Errorf("summary = %s; the page reads the trigger template for a source without attribution", meta[metaEventSummary])
	}
}

func TestManualSummary(t *testing.T) {
	ctx := token.WithClaims(context.Background(), &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: "user-1"},
		Kora:             token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, DisplayName: "Dev User"},
	})
	got := manualSummary(ctx, Trigger{Name: "nightly-check"}, map[string]string{"repo": "example-org/platform", "env": "prod", "empty": ""})
	want := &agentsclient.RunEventSummary{
		Actor: agentsclient.RunEventActor{Name: "Dev User", Kind: "person"}, Verb: "fired", Object: agentsclient.RunEventObject{Label: "nightly-check"},
		Preview: &agentsclient.RunEventPreview{Title: "Inputs", Facts: []string{"env prod", "repo example-org/platform"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
	if got := manualSummary(ctx, Trigger{Name: "nightly-check"}, map[string]string{"empty": ""}); got == nil || got.Preview != nil {
		t.Errorf("summary without inputs = %+v, want no preview", got)
	}
	if manualSummary(context.Background(), Trigger{Name: "x"}, nil) != nil {
		t.Error("a fire without claims names no actor")
	}
}

func TestScheduledSummary(t *testing.T) {
	got := scheduledSummary(Trigger{Name: "weekly-report", ScheduleConfig: &ScheduleConfig{CronExpression: "30 6 * * 2", Timezone: "Europe/Berlin"}})
	want := &agentsclient.RunEventSummary{
		Actor: agentsclient.RunEventActor{Name: "Schedule", Kind: "system"}, Verb: "fired", Object: agentsclient.RunEventObject{Label: "weekly-report"},
		Preview: &agentsclient.RunEventPreview{Title: "30 6 * * 2", Facts: []string{"Europe/Berlin"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
}

func TestPlatformEventSummary(t *testing.T) {
	const envelope = `{"id":"e1","type":"agents.run.failed.v1","subject":"runs/9a8b7c6d-0000","koraprincipaltype":"AGENT","koraprincipalname":"verify-agent",
		"data":{"entity":{"id":"9a8b7c6d-0000-0000-0000-000000000000","agent":"verify-agent","state":"failed"}}}`
	var head eventHead
	if err := json.Unmarshal([]byte(envelope), &head); err != nil {
		t.Fatal(err)
	}
	got := platformEventSummary(head, decodeBody([]byte(envelope)))
	want := &agentsclient.RunEventSummary{
		Actor: agentsclient.RunEventActor{Name: "verify-agent", Kind: "bot"}, Verb: "failed run", Object: agentsclient.RunEventObject{Label: "9a8b7c6d"},
		Preview: &agentsclient.RunEventPreview{Title: "verify-agent · run 9a8b7c6d", Status: &agentsclient.RunEventStatus{Label: "Failed", Tone: "bad"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("summary = %+v, want %+v", got, want)
	}

	const agentEnvelope = `{"id":"e2","type":"agents.agent.updated.v1","subject":"agents/coder","koraprincipaltype":"USER","koraprincipalname":"Dev User","data":{"entity":{"id":"a1","name":"Coder","slug":"coder"}}}`
	if err := json.Unmarshal([]byte(agentEnvelope), &head); err != nil {
		t.Fatal(err)
	}
	got = platformEventSummary(head, decodeBody([]byte(agentEnvelope)))
	want = &agentsclient.RunEventSummary{Actor: agentsclient.RunEventActor{Name: "Dev User", Kind: "person"}, Verb: "updated agent", Object: agentsclient.RunEventObject{Label: "Coder"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("agent summary = %+v, want %+v", got, want)
	}

	const triggerEnvelope = `{"id":"e3","type":"triggers.trigger.created.v1","subject":"triggers/t1","koraprincipaltype":"USER","koraprincipalname":"Dev User","data":{"entity":{"id":"t1","name":"nightly-build"}}}`
	if err := json.Unmarshal([]byte(triggerEnvelope), &head); err != nil {
		t.Fatal(err)
	}
	got = platformEventSummary(head, decodeBody([]byte(triggerEnvelope)))
	if got == nil || got.Object.Label != "nightly-build" {
		t.Errorf("trigger summary = %+v, want the trigger's name as its label", got)
	}
}

// A summary over kora-agents' limits is clamped, never sent to be refused.
func TestSetEventSummary_ClampsToLimits(t *testing.T) {
	e := &agentsclient.RunEventSummary{
		Actor:   agentsclient.RunEventActor{Name: "a", Kind: "person", URL: "https://example.com/" + strings.Repeat("x", 400)},
		Verb:    strings.Repeat("v", 400),
		Object:  agentsclient.RunEventObject{Label: "o", URL: "javascript:alert(1)"},
		Quote:   strings.Repeat("q", 3000),
		Preview: &agentsclient.RunEventPreview{Title: "t", Facts: []string{"1", "2", "3", "4", "5", "6", "7", strings.Repeat("f", 400)}},
	}
	fields := map[string]string{}
	setEventSummary(fields, e)
	got := eventFromFields(fields)
	switch {
	case got == nil:
		t.Fatal("summary did not round-trip")
	case utf8.RuneCountInString(got.Verb) != 300, utf8.RuneCountInString(got.Quote) != 2000, len(got.Preview.Facts) != 6:
		t.Errorf("summary not clamped: verb %d, quote %d, facts %d", utf8.RuneCountInString(got.Verb), utf8.RuneCountInString(got.Quote), len(got.Preview.Facts))
	case got.Actor.URL != "" || got.Object.URL != "":
		t.Errorf("links = %q %q, want an overlong and a javascript link dropped", got.Actor.URL, got.Object.URL)
	}
	incomplete := map[string]string{}
	setEventSummary(incomplete, &agentsclient.RunEventSummary{Actor: agentsclient.RunEventActor{Name: "GitHub Actions", Kind: "bot"}, Verb: "started ci on"})
	if len(incomplete) != 0 {
		t.Errorf("a summary without an object label was stored: %v", incomplete)
	}
	if eventFromFields(map[string]string{metaEventSummary: "{not json"}) != nil {
		t.Error("a malformed summary decodes")
	}
}

// A GitHub delivery's summary reaches kora-agents on the run start.
func TestFanOut_GitHubStartCarriesEventSummary(t *testing.T) {
	f := newPayloadFixture(t)
	tr := f.trigger(t, CreateTriggerRequest{EventType: "pull_request", PromptTemplate: "Review {{ pull_request.html_url }}"})
	f.dispatch(t, "pull_request", []byte("{"+strings.Join([]string{`"action":"opened"`, ghPR, ghRepo, ghSender}, ",")+"}"))
	if len(f.deps.repo.pendingFor(tr.ID)) != 1 {
		t.Fatal("the delivery did not queue a fire")
	}
	drainPending(t, f.svc, f.deps.repo)

	call, ok := f.deps.agents.lastCall()
	if !ok {
		t.Fatal("no run was started")
	}
	want := &agentsclient.RunEventSummary{Actor: reviewer, Verb: "opened", Object: pr6, Preview: prPreview(open)}
	if !reflect.DeepEqual(call.event, want) {
		t.Errorf("start event = %+v, want %+v", call.event, want)
	}
}

// A manual fire's summary names the person who fired it.
func TestFireTrigger_StartCarriesFirer(t *testing.T) {
	svc, deps := newTestService(t)
	trig := mustManualTrigger(t, deps.triggers)
	ctx := token.WithClaims(context.Background(), &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: "user:1"},
		Kora:             token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, DisplayName: "Dev User"},
	})
	if _, err := svc.FireTrigger(ctx, testTenant, trig.ID, "user:1", FireTriggerRequest{Variables: map[string]string{"env": "prod"}}); err != nil {
		t.Fatalf("FireTrigger: %v", err)
	}
	drainPending(t, svc, deps.repo)
	call, ok := deps.agents.lastCall()
	if !ok || call.event == nil || call.event.Actor != (agentsclient.RunEventActor{Name: "Dev User", Kind: "person"}) {
		t.Errorf("start event = %+v, want Dev User as the actor", call.event)
	}
}

// A join sends the summary over the wire.
func TestJoinRun_SendsEventSummary(t *testing.T) {
	svc, deps := newTestService(t)
	event := &agentsclient.RunEventSummary{Actor: reviewer, Verb: "commented on", Object: pr6}
	if err := svc.joinRun(context.Background(), Trigger{ID: "t-1", Name: "n"}, "tok", "run-1", "hello", "d-1", eventChain{}, runLinks{}, event, nil); err != nil {
		t.Fatalf("joinRun: %v", err)
	}
	deps.agents.mu.Lock()
	defer deps.agents.mu.Unlock()
	if len(deps.agents.messages) != 1 || !reflect.DeepEqual(deps.agents.messages[0].event, event) {
		t.Errorf("messages = %+v, want one carrying %+v", deps.agents.messages, event)
	}
}

// A link event's subject ends in the outside account's id, which never reaches the run page.
func TestPlatformEventSummary_LinkNamesTheIntegration(t *testing.T) {
	const envelope = `{"id":"e1","type":"identity.integration_link.created.v1","subject":"integration-links/github-example/12345",
		"koraprincipaltype":"USER","koraprincipalname":"Dana Lee",
		"data":{"entity":{"integration":"github-example","provider":"github","external_user_id":"12345","external_display_name":"dana","user_id":"u9","method":"link"}}}`
	var head eventHead
	if err := json.Unmarshal([]byte(envelope), &head); err != nil {
		t.Fatal(err)
	}
	got := platformEventSummary(head, decodeBody([]byte(envelope)))
	want := &agentsclient.RunEventSummary{
		Actor: agentsclient.RunEventActor{Name: "Dana Lee", Kind: "person"}, Verb: "linked a GitHub account in",
		Object: agentsclient.RunEventObject{Label: "github-example"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("summary = %+v, want %+v", got, want)
	}
}

// A terminated run is neither good nor bad news.
func TestPlatformEventSummary_TerminatedRunHasNoTone(t *testing.T) {
	var head eventHead
	envelope := `{"id":"e1","type":"agents.run.terminated.v1","koraprincipaltype":"USER","koraprincipalname":"Dev User","data":{"entity":{"id":"9a8b7c6d-1","agent":"verify-agent","state":"terminated"}}}`
	_ = json.Unmarshal([]byte(envelope), &head)
	if got := platformEventSummary(head, decodeBody([]byte(envelope))); got.Preview.Status.Tone != "" {
		t.Errorf("terminated run tone = %q, want none", got.Preview.Status.Tone)
	}
}

// A tenant limit event names the limit in words, not the limits/<name> subject.
func TestPlatformEventSummary_NamesTheLimit(t *testing.T) {
	for eventType, wantVerb := range map[string]string{
		"tenant.limit.exceeded.v1":          "hit a tenant limit on",
		"tenant.limit.threshold_crossed.v1": "crossed a threshold of tenant limit",
	} {
		envelope := `{"id":"e1","type":"` + eventType + `","subject":"limits/concurrent_runs","koraprincipaltype":"SYSTEM",
			"data":{"entity":{"limit":"concurrent_runs","level":80,"used":8,"max":10}}}`
		var head eventHead
		if err := json.Unmarshal([]byte(envelope), &head); err != nil {
			t.Fatal(err)
		}
		got := platformEventSummary(head, decodeBody([]byte(envelope)))
		if got == nil || got.Verb != wantVerb || got.Object.Label != "concurrent runs" {
			t.Errorf("%s summary = %+v, want verb %q on %q", eventType, got, wantVerb, "concurrent runs")
		}
	}
}

// Each platform event type reads as a sentence; an unknown one falls back.
func TestPlatformEventVerbs(t *testing.T) {
	for eventType, want := range map[string]string{
		"agents.run.message_received.v1": "sent a message to run",
		"agents.run.budget_exhausted.v1": "ran out of budget on run",
		"agents.agent.deleted.v1":        "deleted agent",
		"example.widget.spun.v1":         "sent an event about",
	} {
		envelope := `{"id":"e1","type":"` + eventType + `","subject":"widgets/w1","koraprincipaltype":"SYSTEM","data":{"entity":{"id":"w1-0000"}}}`
		var head eventHead
		if err := json.Unmarshal([]byte(envelope), &head); err != nil {
			t.Fatal(err)
		}
		if got := platformEventSummary(head, decodeBody([]byte(envelope))); got == nil || got.Verb != want {
			t.Errorf("%s verb = %+v, want %q", eventType, got, want)
		}
	}
}

// Every catalog event type has its own verb, so a new type cannot fall back without a test failing.
func TestPlatformEventVerbs_CoverTheCatalog(t *testing.T) {
	for _, typ := range events.Types() {
		parts := strings.Split(strings.TrimSuffix(string(typ), ".v1"), ".")
		key := parts[len(parts)-2] + "." + parts[len(parts)-1]
		if _, ok := platformEventVerbs[key]; !ok {
			t.Errorf("%s has no verb in platformEventVerbs", typ)
		}
	}
}
