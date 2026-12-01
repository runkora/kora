package triggers

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
)

const testIntegration = "github-example-org"

// fakeSenderLinks answers ResolveIntegrationSender and records each call.
type fakeSenderLinks struct {
	answer identityclient.ResolvedSender
	err    error

	mu    sync.Mutex
	calls []string
}

func (f *fakeSenderLinks) ResolveIntegrationSender(_ context.Context, bearer, tenantID, integration, externalUserID string) (identityclient.ResolvedSender, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join([]string{bearer, tenantID, integration, externalUserID}, "|"))
	return f.answer, f.err
}

func (f *fakeSenderLinks) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// senderBody is a pull_request event from the GitHub account with the given id and login.
func senderBody(id int, login string) []byte {
	return fmt.Appendf(nil, `{"action":"opened","pull_request":{"number":42,"html_url":"https://x/pull/42","base":{"ref":"main"}},
		"sender":{"id":%d,"login":%q}}`, id, login)
}

// senderSetup is a GitHub source with one pull_request trigger. integration
// names the Integration that owns the source, "" for a standalone one.
func senderSetup(t *testing.T, integration string, links *fakeSenderLinks) (*Service, *testDeps, *SourceResponse) {
	t.Helper()
	svc, deps := newTestService(t)
	src := mustSource(t, deps.sources)
	mustTrigger(t, deps.triggers, src.ID, nil, "Review")
	deps.repo.mu.Lock()
	deps.repo.sources[src.ID].Integration = integration
	deps.repo.mu.Unlock()
	deps.minter.reset()
	svc.SetSenderLinks(links, func(context.Context) (string, error) { return "system-tok", nil })
	return svc, deps, src
}

func ingestFrom(t *testing.T, svc *Service, deps *testDeps, src *SourceResponse, body []byte) *Delivery {
	t.Helper()
	if _, err := svc.Ingest(context.Background(), src.ID, sign(src.Secret, body), body); err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	drainPending(t, svc, deps.repo)
	return deps.repo.lastDelivery()
}

// The registered GitHub and Slack adapters are the integrations' own, and each reads the id an account link is keyed on.
func TestSender_AdaptersReadTheStableID(t *testing.T) {
	sender := func(provider, eventType string, body []byte) (Sender, bool) {
		a, _ := mustRegistry().Get(provider)
		return a.(senderIdentifier).Sender(eventType, decodeBody(body))
	}
	got, _ := sender(ProviderGitHub, "pull_request", senderBody(583231, "Dana-Lee"))
	if got.ExternalID != "583231" || got.Name != "Dana-Lee" || got.ID != "dana-lee" {
		t.Errorf("github sender = %+v, want external id 583231, name Dana-Lee, id dana-lee", got)
	}
	ghost, ok := sender(ProviderGitHub, "pull_request", senderBody(10137, "ghost"))
	if !ok || ghost.ExternalID != "" || ghost.ID != "ghost" {
		t.Errorf("ghost sender = %+v, want no external id and the restriction id kept", ghost)
	}
	slack, _ := sender(ProviderSlack, "mention", []byte(`{"event":{"user":"u123abc"}}`))
	if slack.ExternalID != "U123ABC" || slack.Name != "" {
		t.Errorf("slack sender = %+v, want external id U123ABC and no name", slack)
	}
}

// A matched sender is recorded on the delivery and sent with the run start.
// The run's token is still minted for the source's principal: the person is a
// record and never the principal.
func TestSender_LinkedSenderIsRecordedAndChangesNoPrincipal(t *testing.T) {
	links := &fakeSenderLinks{answer: identityclient.ResolvedSender{UserID: "usr-1", DisplayName: "Dana Lee", Method: identityclient.SenderMatchLink}}
	svc, deps, src := senderSetup(t, testIntegration, links)
	stored, _ := deps.repo.GetSourceByID(context.Background(), src.ID)

	d := ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))

	want := DeliverySender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link"}
	if d.Sender == nil || *d.Sender != want {
		t.Fatalf("delivery sender = %+v, want %+v", d.Sender, want)
	}
	if got := links.calls; len(got) != 1 || got[0] != "system-tok|"+testTenant+"|"+testIntegration+"|583231" {
		t.Errorf("resolve calls = %v, want one for the integration and the outside id under the system token", got)
	}
	call, ok := deps.agents.lastCall()
	if !ok || call.sender == nil {
		t.Fatalf("run start carried no sender: %+v", call)
	}
	if s := *call.sender; s.ExternalID != "583231" || s.Name != "dana-lee" || s.UserID != "usr-1" || s.Match != "link" {
		t.Errorf("run sender = %+v", s)
	}
	if call.bearer != "Bearer minted-token" {
		t.Errorf("run started under %q, want the minted source token", call.bearer)
	}
	for _, m := range deps.minter.calls {
		if m.principalID != stored.PrincipalID {
			t.Errorf("token minted for %q, want the source principal %q", m.principalID, stored.PrincipalID)
		}
	}
}

// An event that names its sender by id only takes identity's name for the
// account. A name the event carries is kept.
func TestSender_IdentityNamesASenderTheEventDoesNot(t *testing.T) {
	links := &fakeSenderLinks{answer: identityclient.ResolvedSender{Method: identityclient.SenderMatchNone, ExternalName: "Sam Ortiz"}}
	svc, _, _ := senderSetup(t, testIntegration, links)
	src := WebhookSource{TenantID: testTenant, Integration: "slack-engineering", Provider: "slack"}

	if got := svc.resolveSender(context.Background(), src, "d1", DeliverySender{ExternalID: "U7"}); got.Name != "Sam Ortiz" || got.Match != "none" {
		t.Errorf("sender with no name = %+v, want the name identity reports and no match", got)
	}
	if got := svc.resolveSender(context.Background(), src, "d2", DeliverySender{ExternalID: "U7", Name: "sam-o"}); got.Name != "sam-o" {
		t.Errorf("sender with a name = %+v, want the event's own name", got)
	}
	links.err = identityclient.ErrUnexpectedStatus
	if got := svc.resolveSender(context.Background(), src, "d3", DeliverySender{ExternalID: "U7"}); got.Name != "" {
		t.Errorf("failed lookup named the sender %q", got.Name)
	}
}

// D19: an unmatched sender and a failed lookup both start the run, with the
// outside id and match none. Only the failure is counted as failed, and it
// leaves the delivery's match unset.
func TestSender_UnmatchedOrUnresolvedStillStartsTheRun(t *testing.T) {
	cases := map[string]struct {
		links      *fakeSenderLinks
		wantResult string
		wantMatch  string
	}{
		"identity unavailable":                {&fakeSenderLinks{err: identityclient.ErrUnexpectedStatus}, senderResolutionFailed, ""},
		"a user without a method is no match": {&fakeSenderLinks{answer: identityclient.ResolvedSender{UserID: "usr-1", Method: "bogus"}}, "none", "none"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			svc, deps, src := senderSetup(t, testIntegration, tc.links)
			m, reader := newTestMetrics(t, deps.repo)
			svc.metrics = m

			d := ingestFrom(t, svc, deps, src, senderBody(999, "stranger"))

			want := DeliverySender{ExternalID: "999", Name: "stranger", Match: tc.wantMatch}
			if d.Sender == nil || *d.Sender != want {
				t.Fatalf("delivery sender = %+v, want %+v", d.Sender, want)
			}
			call, ok := deps.agents.lastCall()
			if !ok {
				t.Fatal("the run did not start")
			}
			if call.sender == nil || call.sender.UserID != "" || call.sender.Match != "none" || call.sender.ExternalID != "999" {
				t.Errorf("run sender = %+v, want the outside id with match none", call.sender)
			}
			if got := senderResolutions(t, collect(t, reader)); got[tc.wantResult] != 1 || len(got) != 1 {
				t.Errorf("sender resolutions = %v, want one %s", got, tc.wantResult)
			}
		})
	}
}

// senderResolutions reads the sender resolution counter by result.
func senderResolutions(t *testing.T, metrics map[string]metricdata.Metrics) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	sum, _ := metrics["kora.triggers.sender_resolutions"].Data.(metricdata.Sum[int64])
	for _, dp := range sum.DataPoints {
		result, _ := dp.Attributes.Value("result")
		out[result.AsString()] += dp.Value
	}
	return out
}

// A source no Integration owns is never resolved, and a delivery every
// listening trigger filters out starts nothing and asks identity nothing.
func TestSender_NotResolved(t *testing.T) {
	t.Run("standalone source", func(t *testing.T) {
		links := &fakeSenderLinks{answer: identityclient.ResolvedSender{UserID: "usr-1", Method: identityclient.SenderMatchLink}}
		svc, deps, src := senderSetup(t, "", links)

		d := ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))

		if links.callCount() != 0 || d.Sender != nil {
			t.Errorf("standalone source: %d lookups, sender %+v, want none", links.callCount(), d.Sender)
		}
		if call, ok := deps.agents.lastCall(); !ok || call.sender != nil {
			t.Errorf("run start = %+v (started %v), want a run with no sender", call, ok)
		}
	})
	t.Run("ghost", func(t *testing.T) {
		links := &fakeSenderLinks{}
		svc, deps, src := senderSetup(t, testIntegration, links)

		d := ingestFrom(t, svc, deps, src, senderBody(10137, "ghost"))

		if links.callCount() != 0 || d.Sender != nil {
			t.Errorf("ghost: %d lookups, sender %+v, want none", links.callCount(), d.Sender)
		}
	})
	t.Run("no trigger matches", func(t *testing.T) {
		links := &fakeSenderLinks{}
		svc, deps := newTestService(t)
		src := mustSource(t, deps.sources)
		mustTrigger(t, deps.triggers, src.ID, map[string][]string{"action": {"closed"}}, "Review")
		deps.repo.mu.Lock()
		deps.repo.sources[src.ID].Integration = testIntegration
		deps.repo.mu.Unlock()
		svc.SetSenderLinks(links, func(context.Context) (string, error) { return "system-tok", nil })

		d := ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))

		want := DeliverySender{ExternalID: "583231", Name: "dana-lee"}
		if links.callCount() != 0 || d.Sender == nil || *d.Sender != want || deps.agents.callCount() != 0 {
			t.Errorf("filtered delivery: %d lookups, sender %+v, %d runs; want no lookup, %+v and no run", links.callCount(), d.Sender, deps.agents.callCount(), want)
		}
	})
	t.Run("an id over the limit", func(t *testing.T) {
		links := &fakeSenderLinks{}
		svc, deps, src := senderSetup(t, testIntegration, links)
		body := fmt.Appendf(nil, `{"action":"opened","sender":{"id":%q,"login":"long"}}`, strings.Repeat("9", 300))

		d := ingestFrom(t, svc, deps, src, body)

		if links.callCount() != 0 || d.Sender != nil {
			t.Errorf("long id: %d lookups, sender %+v, want none", links.callCount(), d.Sender)
		}
		if deps.agents.callCount() != 1 {
			t.Errorf("runs started = %d, want 1", deps.agents.callCount())
		}
	})
}

// A repeat and a replay name who the original named and ask identity nothing.
func TestSender_RepeatAndReplayKeepTheOriginalMatch(t *testing.T) {
	links := &fakeSenderLinks{answer: identityclient.ResolvedSender{UserID: "usr-1", Method: identityclient.SenderMatchLink}}
	svc, deps, src := senderSetup(t, testIntegration, links)
	body := senderBody(583231, "dana-lee")
	original := ingestFrom(t, svc, deps, src, body)

	// The link is gone by the time the provider retries and an admin replays.
	links.answer = identityclient.ResolvedSender{Method: identityclient.SenderMatchNone}
	dup := ingestFrom(t, svc, deps, src, body)
	if dup.Status != StatusDuplicate || dup.Sender == nil || dup.Sender.UserID != "usr-1" || dup.Sender.Match != "link" {
		t.Errorf("repeat = status %q sender %+v, want a duplicate naming usr-1 by link", dup.Status, dup.Sender)
	}

	if _, err := svc.Redeliver(context.Background(), testTenant, original.ID, "user:1", true); err != nil {
		t.Fatalf("Redeliver: %v", err)
	}
	drainPending(t, svc, deps.repo)
	replay := deps.repo.lastDelivery()
	if replay.RedeliveryOf == nil || replay.Sender == nil || replay.Sender.UserID != "usr-1" {
		t.Errorf("replay = %+v sender %+v, want a redelivery naming usr-1", replay.RedeliveryOf, replay.Sender)
	}
	if links.callCount() != 1 {
		t.Errorf("lookups = %d, want 1: only the original asks identity", links.callCount())
	}
}

// A failed lookup records no match, and a replay asks identity again.
func TestSender_ReplayAfterAFailedLookupAsksAgain(t *testing.T) {
	links := &fakeSenderLinks{err: identityclient.ErrUnexpectedStatus}
	svc, deps, src := senderSetup(t, testIntegration, links)
	original := ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))
	if original.Sender == nil || original.Sender.Match != "" {
		t.Fatalf("original sender = %+v, want no match recorded", original.Sender)
	}

	links.err, links.answer = nil, identityclient.ResolvedSender{UserID: "usr-1", Method: identityclient.SenderMatchLink}
	if _, err := svc.Redeliver(context.Background(), testTenant, original.ID, "user:1", true); err != nil {
		t.Fatalf("Redeliver: %v", err)
	}
	drainPending(t, svc, deps.repo)
	replay := deps.repo.lastDelivery()
	if replay.Sender == nil || replay.Sender.UserID != "usr-1" || replay.Sender.Match != "link" || links.callCount() != 2 {
		t.Errorf("replay sender %+v after %d lookups, want usr-1 by link after 2", replay.Sender, links.callCount())
	}
}

func TestSender_FieldsRoundTrip(t *testing.T) {
	meta := map[string]string{metaSender: encodeSender(DeliverySender{ExternalID: "U1", Name: "n", UserID: "usr-1", UserName: "never sent", Match: "email"}, "slack")}
	got := senderFromFields(meta)
	if got == nil || got.ExternalID != "U1" || got.Name != "n" || got.UserID != "usr-1" || got.Match != "email" || got.Provider != "slack" {
		t.Errorf("round trip = %+v", got)
	}
	for _, raw := range []string{"", "{", `{"match":"link"}`} {
		if s := senderFromFields(map[string]string{metaSender: raw}); s != nil {
			t.Errorf("senderFromFields(%q) = %+v, want nil", raw, s)
		}
	}
}

// The bound holds when the token source itself hangs: the delivery is
// acknowledged after senderResolveTimeout and the run starts unmatched.
func TestSender_ASlowTokenSourceDoesNotHoldTheDelivery(t *testing.T) {
	links := &fakeSenderLinks{}
	svc, deps, src := senderSetup(t, testIntegration, links)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	svc.SetSenderLinks(links, func(context.Context) (string, error) { <-release; return "late", nil })

	start := time.Now()
	d := ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))

	if took := time.Since(start); took > senderResolveTimeout+time.Second {
		t.Errorf("ingest took %s with a hung token source, want about %s", took, senderResolveTimeout)
	}
	if d.Sender == nil || d.Sender.Match != "" || deps.agents.callCount() != 1 {
		t.Errorf("sender = %+v, runs = %d, want no match recorded and one run", d.Sender, deps.agents.callCount())
	}
}

// A trigger's template reads the sender's account name, matched person and
// match, and the run and its first message carry the source's provider.
func TestSender_TemplateFieldsAndProvider(t *testing.T) {
	links := &fakeSenderLinks{answer: identityclient.ResolvedSender{UserID: "usr-1", DisplayName: "Dana Lee", Method: identityclient.SenderMatchLink}}
	svc, deps := newTestService(t)
	src := mustSource(t, deps.sources)
	mustTrigger(t, deps.triggers, src.ID, nil, "Review for {{ meta.sender.user_name }} {{ meta.sender.name }} {{ meta.sender.match }}")
	deps.repo.mu.Lock()
	deps.repo.sources[src.ID].Integration = testIntegration
	deps.repo.mu.Unlock()
	svc.SetSenderLinks(links, func(context.Context) (string, error) { return "system-tok", nil })

	ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))

	call, ok := deps.agents.lastCall()
	if !ok || call.sender == nil || call.sender.Provider != ProviderGitHub {
		t.Fatalf("run sender = %+v, want the github provider", call.sender)
	}
	for _, want := range []string{`"meta.sender.user_name": "Dana Lee"`, `"meta.sender.name": "dana-lee"`, `"meta.sender.match": "link"`} {
		if !strings.Contains(call.initialMessage, want) {
			t.Errorf("prompt %q lacks %s", call.initialMessage, want)
		}
	}
	if strings.Contains(call.initialMessage, "583231") || strings.Contains(call.initialMessage, "usr-1") {
		t.Errorf("prompt %q carries an id", call.initialMessage)
	}
}

// An unmatched sender fills no person name, whatever identity answered.
func TestAddSenderFields_UnmatchedHasNoPerson(t *testing.T) {
	fields := map[string]string{}
	addSenderFields(fields, ProviderSlack, DeliverySender{ExternalID: "U1", Name: "dana", UserName: "stale", Match: identityclient.SenderMatchNone})
	if fields[metaSenderName] != "dana" || fields[metaSenderMatch] != "none" || fields[metaSenderUserName] != "" || fields[metaSender] == "" {
		t.Errorf("fields = %v, want the account name and match, no person", fields)
	}
}

// Identity matches a person whose profile holds only the email or subject
// fallback with no name, and the template reads the account name alone.
func TestSender_MatchedPersonWithNoNameInTheTemplate(t *testing.T) {
	links := &fakeSenderLinks{answer: identityclient.ResolvedSender{UserID: "usr-1", Method: identityclient.SenderMatchLink}}
	svc, deps := newTestService(t)
	src := mustSource(t, deps.sources)
	mustTrigger(t, deps.triggers, src.ID, nil, "Review for {{ meta.sender.user_name }} {{ meta.sender.name }}")
	deps.repo.mu.Lock()
	deps.repo.sources[src.ID].Integration = testIntegration
	deps.repo.mu.Unlock()
	svc.SetSenderLinks(links, func(context.Context) (string, error) { return "system-tok", nil })

	d := ingestFrom(t, svc, deps, src, senderBody(583231, "dana-lee"))

	call, ok := deps.agents.lastCall()
	if !ok || !strings.Contains(call.initialMessage, `"meta.sender.user_name": ""`) || !strings.Contains(call.initialMessage, `"meta.sender.name": "dana-lee"`) {
		t.Errorf("prompt %q, want the account name and no person name", call.initialMessage)
	}
	if d.Sender == nil || d.Sender.UserName != "" || d.Sender.Match != identityclient.SenderMatchLink {
		t.Errorf("delivery sender = %+v, want the match with no person name", d.Sender)
	}
}

// A join sends the delivery's sender with the message.
func TestJoinRun_SendsSender(t *testing.T) {
	svc, deps := newTestService(t)
	sender := &agentsclient.RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link", Provider: "github"}
	if err := svc.joinRun(context.Background(), Trigger{ID: "t-1", Name: "n"}, "tok", "run-1", "hello", "d-1", eventChain{}, nil, nil, sender); err != nil {
		t.Fatalf("joinRun: %v", err)
	}
	deps.agents.mu.Lock()
	defer deps.agents.mu.Unlock()
	if len(deps.agents.messages) != 1 || deps.agents.messages[0].sender == nil || *deps.agents.messages[0].sender != *sender {
		t.Errorf("messages = %+v, want one carrying %+v", deps.agents.messages, sender)
	}
}
