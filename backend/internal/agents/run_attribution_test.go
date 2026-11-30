package agents

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/token"
)

// seedAutonomousAgentType stores an ordinary (non-delegated) agent type, which
// is the only kind a trigger can ever start.
func seedAutonomousAgentType(t *testing.T, repo *mockRepository, id, tenantID, slug string) AgentType {
	t.Helper()
	return seedAgentType(t, repo, AgentType{
		ID:                id,
		TenantID:          tenantID,
		Slug:              slug,
		MaxConcurrentRuns: 5,
	})
}

// A trigger-started run carries the backlink, so the run detail can say what
// caused it. Without this the run is attributable only to the trigger's SERVICE
// principal, which reads as an opaque id.
func TestStartRun_TriggerAttribution_StoredForServicePrincipal(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1")
	run, err := f.run.StartRun(ctx, StartRunRequest{
		AgentTypeID: at.ID,
		TriggerID:   "trig-1",
		TriggerName: "Nightly review",
		TriggerKind: "scheduled",
		DeliveryID:  "deliv-1",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.StartedBy == nil {
		t.Fatal("run has no trigger attribution")
	}
	want := StartedByTrigger{TriggerID: "trig-1", TriggerName: "Nightly review", TriggerKind: "scheduled", DeliveryID: "deliv-1"}
	if *run.StartedBy != want {
		t.Errorf("started_by = %+v, want %+v", run.StartedBy, want)
	}

	// And it is durable, not only on the create response: the runs UI reads it
	// back from a later GET.
	stored, err := repo.GetRun(context.Background(), run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if stored.StartedBy == nil || stored.StartedBy.TriggerID != "trig-1" {
		t.Errorf("stored started_by = %+v, want it persisted with the run", stored.StartedBy)
	}
}

// A run nobody attributed to a trigger says nothing about triggers, which is
// how the absence of the field reads on the wire.
func TestStartRun_NoAttributionForHumanStart(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeHuman, "user:1")
	run, err := f.run.StartRun(ctx, StartRunRequest{AgentTypeID: at.ID})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.StartedBy != nil {
		t.Errorf("started_by = %+v, want nil for a human-started run", run.StartedBy)
	}
}

// The attribution is an audit claim about why a run exists. A principal that is
// not a service could otherwise manufacture evidence that an automated,
// policy-governed path did what they did themselves.
func TestStartRun_TriggerAttribution_RefusedForNonServicePrincipals(t *testing.T) {
	for _, pt := range []token.PrincipalType{
		token.PrincipalTypeHuman,
		token.PrincipalTypePAT,
		token.PrincipalTypeAgent,
		token.PrincipalTypeSystem,
	} {
		t.Run(string(pt), func(t *testing.T) {
			f, repo, _, _ := newTestService(t)
			at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

			ctx := withPrincipalCtx(context.Background(), "t1", pt, "principal-1")
			_, err := f.run.StartRun(ctx, StartRunRequest{
				AgentTypeID: at.ID,
				TriggerID:   "trig-1",
				TriggerName: "Not really a trigger",
			})
			if !errors.Is(err, ErrTriggerAttributionRefused) {
				t.Fatalf("err = %v, want ErrTriggerAttributionRefused", err)
			}
			// Fail closed and leave nothing behind: a refused claim must not
			// start a run that is then missing its attribution.
			if len(repo.runs) != 0 {
				t.Errorf("refused attribution left %d run rows", len(repo.runs))
			}
		})
	}
}

// SERVICE is not a credential to speak for a trigger: every workload in the
// mesh is a SERVICE principal, so an unrelated one could otherwise stamp its own
// runs as trigger automation and make them indistinguishable from the real
// thing in the console.
func TestStartRun_TriggerAttribution_RefusedForUnrelatedServicePrincipals(t *testing.T) {
	for _, principal := range []string{
		"session-manager",        // an ordinary in-mesh workload
		"trigger:some-other-id",  // a real trigger naming a sibling
		"prefix-trigger:trig-1",  // suffix lookalike
		"kora-inference-gateway", // another platform service
	} {
		t.Run(principal, func(t *testing.T) {
			f, repo, _, _ := newTestService(t)
			at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

			ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, principal)
			_, err := f.run.StartRun(ctx, StartRunRequest{
				AgentTypeID: at.ID,
				TriggerID:   "trig-1",
				TriggerName: "Not really this trigger",
			})
			if !errors.Is(err, ErrTriggerAttributionRefused) {
				t.Fatalf("err = %v, want ErrTriggerAttributionRefused", err)
			}
			if len(repo.runs) != 0 {
				t.Errorf("refused attribution left %d run rows", len(repo.runs))
			}
		})
	}
}

// A webhook source fans one delivery out to several triggers, and which ones is
// only knowable in the triggers database. Its principal is accepted on the
// prefix; the tenant on its own claims is what bounds the trigger it may name.
func TestStartRun_TriggerAttribution_AcceptsWebhookSourcePrincipal(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger-source:src-1")
	run, err := f.run.StartRun(ctx, StartRunRequest{
		AgentTypeID: at.ID,
		TriggerID:   "trig-1",
		TriggerName: "On pull request",
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.StartedBy == nil || run.StartedBy.TriggerID != "trig-1" {
		t.Fatalf("started_by = %+v, want the trigger the source fired", run.StartedBy)
	}
}

// A delivery id with no trigger is a dangling reference: nothing can be rendered
// from it, and it would leave a run claiming automation without naming what
// automated it.
func TestStartRun_TriggerAttribution_RequiresTriggerID(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")
	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1")

	for _, req := range []StartRunRequest{
		{AgentTypeID: at.ID, DeliveryID: "deliv-1"},
		{AgentTypeID: at.ID, TriggerName: "Nightly review"},
		{AgentTypeID: at.ID, TriggerKind: "manual"},
	} {
		if _, err := f.run.StartRun(ctx, req); !errors.Is(err, ErrTriggerAttributionIncomplete) {
			t.Errorf("StartRun(%+v) = %v, want ErrTriggerAttributionIncomplete", req, err)
		}
	}
	if len(repo.runs) != 0 {
		t.Errorf("incomplete attribution left %d run rows", len(repo.runs))
	}
}

// The delivery id and name are optional detail; the trigger id alone is a
// complete, renderable attribution.
func TestStartRun_TriggerAttribution_TriggerIDAlone(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1")
	run, err := f.run.StartRun(ctx, StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1"})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.StartedBy == nil || run.StartedBy.TriggerID != "trig-1" {
		t.Fatalf("started_by = %+v, want the trigger id", run.StartedBy)
	}
	if run.StartedBy.TriggerName != "" || run.StartedBy.DeliveryID != "" {
		t.Errorf("started_by = %+v, want the optional detail left empty", run.StartedBy)
	}
}

// The kind is empty or one of the trigger kinds; any other value is refused
// before a run row is written.
func TestStartRun_TriggerAttribution_TriggerKind(t *testing.T) {
	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1")
	for _, kind := range []string{"", "webhook", "scheduled", "manual", "event"} {
		got, err := authorizeTriggerAttribution(ctx, StartRunRequest{TriggerID: "trig-1", TriggerKind: kind})
		if err != nil || got == nil || got.TriggerKind != kind {
			t.Errorf("kind %q: attribution = %+v, err = %v, want the kind stored", kind, got, err)
		}
	}

	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")
	for _, kind := range []string{"cron", "Webhook", "agent"} {
		_, err := f.run.StartRun(ctx, StartRunRequest{AgentTypeID: at.ID, TriggerID: "trig-1", TriggerKind: kind})
		if !errors.Is(err, ErrTriggerKindInvalid) {
			t.Errorf("StartRun(kind %q) = %v, want ErrTriggerKindInvalid", kind, err)
		}
	}
	if len(repo.runs) != 0 {
		t.Errorf("an invalid kind left %d run rows", len(repo.runs))
	}
}

// Whitespace-only attribution is not attribution: it would render as a link to
// nothing.
func TestAuthorizeTriggerAttribution_IgnoresBlankValues(t *testing.T) {
	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger:trig-1")

	got, err := authorizeTriggerAttribution(ctx, StartRunRequest{TriggerID: "   "})
	if err != nil {
		t.Fatalf("err = %v, want blank treated as absent", err)
	}
	if got != nil {
		t.Errorf("attribution = %+v, want nil", got)
	}
}

// A trigger principal records who caused the delivery. The person is a record:
// created_by stays the token subject, and the display name is never taken from
// the request.
func TestStartRun_Sender_StoredForTriggerPrincipal(t *testing.T) {
	f, repo, _, _ := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")

	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger-source:src-1")
	run, err := f.run.StartRun(ctx, StartRunRequest{
		AgentTypeID: at.ID, TriggerID: "trig-1", TriggerKind: "webhook", DeliveryID: "deliv-1",
		Sender: &RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", UserName: "Forged Name", Match: "link"},
	})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if run.CreatedBy != "trigger-source:src-1" {
		t.Errorf("created_by = %q, want the token subject", run.CreatedBy)
	}
	want := RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link"}
	if run.StartedBy == nil || run.StartedBy.Sender == nil || *run.StartedBy.Sender != want {
		t.Fatalf("sender = %+v, want %+v", run.StartedBy, want)
	}
	if e := newRunEntity(*run); e.StartedByUserID != "usr-1" || e.SenderExternalID != "583231" || e.SenderMatch != "link" || e.CreatedBy != "trigger-source:src-1" {
		t.Errorf("run event entity = %+v", e)
	}
}

// Only a trigger principal, naming its trigger, may state a sender. Everyone
// else is refused and no run is left behind.
func TestStartRun_Sender_RefusedForEveryoneElse(t *testing.T) {
	sender := &RunSender{ExternalID: "583231", UserID: "usr-victim", Match: "link"}
	cases := map[string]struct {
		pt      token.PrincipalType
		subject string
		req     StartRunRequest
	}{
		"a person":                       {token.PrincipalTypeHuman, "user:1", StartRunRequest{Sender: sender}},
		"a PAT":                          {token.PrincipalTypePAT, "user:1", StartRunRequest{Sender: sender}},
		"an agent":                       {token.PrincipalTypeAgent, "agent:1", StartRunRequest{Sender: sender}},
		"a platform service":             {token.PrincipalTypeSystem, "kora-triggers", StartRunRequest{Sender: sender}},
		"an in-mesh workload":            {token.PrincipalTypeService, "session-manager", StartRunRequest{Sender: sender}},
		"a person claiming a trigger":    {token.PrincipalTypeHuman, "user:1", StartRunRequest{TriggerID: "trig-1", Sender: sender}},
		"a trigger that names none":      {token.PrincipalTypeService, "trigger-source:src-1", StartRunRequest{Sender: sender}},
		"a trigger naming a sibling":     {token.PrincipalTypeService, "trigger:other", StartRunRequest{TriggerID: "trig-1", Sender: sender}},
		"a sender with nothing set":      {token.PrincipalTypeHuman, "user:1", StartRunRequest{Sender: &RunSender{}}},
		"a workload claiming a trigger":  {token.PrincipalTypeService, "session-manager", StartRunRequest{TriggerID: "trig-1", Sender: sender}},
		"a system service with trigger":  {token.PrincipalTypeSystem, "trigger-source:src-1", StartRunRequest{TriggerID: "trig-1", Sender: sender}},
		"an agent with a trigger prefix": {token.PrincipalTypeAgent, "trigger:trig-1", StartRunRequest{TriggerID: "trig-1", Sender: sender}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f, repo, _, _ := newTestService(t)
			at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")
			tc.req.AgentTypeID = at.ID

			_, err := f.run.StartRun(withPrincipalCtx(context.Background(), "t1", tc.pt, tc.subject), tc.req)
			if !errors.Is(err, ErrTriggerAttributionRefused) {
				t.Fatalf("err = %v, want ErrTriggerAttributionRefused", err)
			}
			if len(repo.runs) != 0 {
				t.Errorf("a refused sender left %d run rows", len(repo.runs))
			}
		})
	}
}

func TestCheckedSender(t *testing.T) {
	long := strings.Repeat("x", maxRunSenderFieldRunes+1)
	valid := []RunSender{
		{ExternalID: "1", Match: "none"},
		{ExternalID: "1", Name: "n", Match: "none"},
		{ExternalID: "U1", UserID: "usr-1", Match: "email"},
		{ExternalID: "1", UserID: "usr-1", Match: "link"},
	}
	for _, s := range valid {
		if _, err := checkedSender(s); err != nil {
			t.Errorf("checkedSender(%+v) = %v, want accepted", s, err)
		}
	}
	invalid := []RunSender{
		{Match: "none"},
		{ExternalID: "1"},
		{ExternalID: "1", Match: "sso"},
		{ExternalID: "1", UserID: "usr-1", Match: "none"},
		{ExternalID: "1", Match: "link"},
		{ExternalID: long, Match: "none"},
		{ExternalID: "1", Name: long, Match: "none"},
		{ExternalID: "1", UserID: long, Match: "link"},
		{ExternalID: "1\x00", Match: "none"},
		{ExternalID: "1", Name: "dana\x00lee", Match: "none"},
		{ExternalID: "1", UserID: "usr\x00", Match: "link"},
		{ExternalID: "1", Name: "\xff\xfe", Match: "none"},
	}
	for _, s := range invalid {
		if _, err := checkedSender(s); !errors.Is(err, ErrRunSenderInvalid) {
			t.Errorf("checkedSender(%+v) = %v, want ErrRunSenderInvalid", s, err)
		}
	}
}

// D4: the matched person gains nothing. Without a scope on the agent they
// cannot read the run their event started, and their own-runs view leaves it out.
func TestSender_MatchedPersonCannotReadTheRun(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, coversEvaluator{})
	seedRun(t, repo, Run{
		ID: "run-hook", TenantID: "t1", AgentTypeID: "at-auto", State: RunStateCompleted, CreatedBy: "trigger-source:src-1",
		StartedBy: &StartedByTrigger{TriggerID: "trig-1", Sender: &RunSender{ExternalID: "583231", UserID: "alice", Match: "link"}},
	})
	seedAutonomousRun(t, repo, "run-own", "alice", RunStateCompleted)
	ctx := withRunCallerCtx(context.Background(), "t1", "alice")

	if _, err := svc.run.GetRun(ctx, "run-hook"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetRun of the run alice's event started = %v, want ErrNotFound", err)
	}
	for _, q := range []RunListQuery{{Limit: 10}, {Limit: 10, StartedByUser: "me"}, {Limit: 10, StartedByUser: "alice"}} {
		page, err := svc.run.ListRuns(ctx, nil, q)
		if err != nil {
			t.Fatalf("ListRuns(%+v): %v", q, err)
		}
		for _, run := range page.Runs {
			if run.ID == "run-hook" {
				t.Errorf("ListRuns(started_by_user=%q) returned the run alice has no scope to read", q.StartedByUser)
			}
		}
	}
}
