package triggers

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

const runScope = "agents:runs:code-reviewer:write"

var (
	linkedDana = identityclient.ResolvedSender{UserID: "usr-dana", DisplayName: "Dana Lee", Method: identityclient.SenderMatchLink, Roles: []string{"reviewers"}, Member: true}
	// departedDana is linked but has no profile or live session in the tenant.
	departedDana = identityclient.ResolvedSender{UserID: "usr-dana", DisplayName: "Dana Lee", Method: identityclient.SenderMatchLink, Roles: []string{"reviewers"}}
	emailDana    = identityclient.ResolvedSender{UserID: "usr-dana", DisplayName: "Dana Lee", Method: identityclient.SenderMatchEmail}
	unlinked     = identityclient.ResolvedSender{Method: identityclient.SenderMatchNone}
)

// pressSetup ingests a pull request delivery that starts run-1 of
// code-reviewer, and gives its origin that run, a check run and a check suite.
func pressSetup(t *testing.T, presser identityclient.ResolvedSender, eval *mockEvaluator) (*Service, *testDeps, *SourceResponse, *feedbackOrigin) {
	t.Helper()
	svc, deps := newTestService(t)
	src := mustSource(t, deps.sources)
	mustTrigger(t, deps.triggers, src.ID, nil, "Review")
	deps.repo.mu.Lock()
	deps.repo.sources[src.ID].Integration = testIntegration
	deps.repo.mu.Unlock()
	svc.SetFeedback(writeRegistry(t, true, "https://api.github.com"), nil, eval)
	svc.SetSenderLinks(&fakeSenderLinks{answer: presser}, func(context.Context) (string, error) { return "system-tok", nil })

	ingestEvent(t, svc, src, "pull_request", "pr-1", originBody)
	drainPending(t, svc, deps.repo)
	deps.repo.mu.Lock()
	defer deps.repo.mu.Unlock()
	if len(deps.repo.origins) != 1 {
		t.Fatalf("origins = %d, want 1", len(deps.repo.origins))
	}
	o := deps.repo.origins[0]
	o.Desired = &integrations.OriginState{Runs: []integrations.RunState{{RunID: "run-1", Agent: "code-reviewer", Phase: integrations.PhaseWorking}}}
	o.Origin.Created = map[string]string{"check/code-reviewer": "555", integrations.CreatedCheckSuite: "900"}
	return svc, deps, src, o
}

func ingestEvent(t *testing.T, svc *Service, src *SourceResponse, eventType, deliveryID string, body []byte) {
	t.Helper()
	h := sign(src.Secret, body)
	h.Set("X-GitHub-Event", eventType)
	h.Set("X-GitHub-Delivery", deliveryID)
	if _, err := svc.Ingest(context.Background(), src.ID, h, body); err != nil {
		t.Fatalf("Ingest %s: %v", eventType, err)
	}
}

// checkRunBody is a check_run event on a check run with externalID, sent by GitHub account 7.
func checkRunBody(action, identifier, externalID string) []byte {
	return fmt.Appendf(nil, `{"action":%q,"requested_action":{"identifier":%q},"check_run":{"id":555,"external_id":%q},
		"repository":{"id":42,"full_name":"example-org/api"},"sender":{"id":7,"login":"dana"}}`, action, identifier, externalID)
}

func TestPress(t *testing.T) {
	deployer := func(tr *Trigger, eval *mockEvaluator) {
		tr.AgentSlug, eval.deny = "deployer", map[string]bool{"agents:runs:deployer:write": true}
	}
	octocatOnly := func(tr *Trigger, _ *mockEvaluator) {
		tr.SenderRestriction = &SenderRestriction{IDs: []string{"octocat"}}
	}
	tests := []struct {
		name       string
		presser    identityclient.ResolvedSender
		deny       bool
		action     string
		target     func(o *feedbackOrigin) string
		change     func(*Trigger, *mockEvaluator)
		outcome    string // "" records no press
		actor      string
		terminated int
		runs       int
	}{
		{"stop by a linked person with the run scope", linkedDana, false, "stop", nil, nil, pressStopped, "usr-dana", 1, 1},
		{"stop without the run scope", linkedDana, true, "stop", nil, nil, pressRefusedForbidden, "usr-dana", 0, 1},
		{"stop by an unlinked person", unlinked, false, "stop", nil, nil, pressRefusedUnlinked, "", 0, 1},
		{"stop by an email match", emailDana, false, "stop", nil, nil, pressRefusedUnlinked, "", 0, 1},
		{"stop by a linked person who is no longer a member", departedDana, false, "stop", nil, nil, pressRefusedForbidden, "", 0, 1},
		{"re-run by a linked person who is no longer a member", departedDana, false, "rerun", nil, nil, pressRefusedForbidden, "", 0, 1},
		{"re-run by a linked person with the run scope", linkedDana, false, "rerun", nil, nil, pressRerun, "usr-dana", 0, 2},
		{"re-run without the run scope", linkedDana, true, "rerun", nil, nil, pressRefusedForbidden, "usr-dana", 0, 1},
		{"re-run by an unlinked person", unlinked, false, "rerun", nil, nil, pressRefusedUnlinked, "", 0, 1},
		{"re-run of a trigger now on an agent the presser cannot run", linkedDana, false, "rerun", nil, deployer, pressRefusedForbidden, "usr-dana", 0, 1},
		{"re-run by a presser the trigger's sender restriction excludes", linkedDana, false, "rerun", nil, octocatOnly, pressRefusedForbidden, "usr-dana", 0, 1},
		{"re-run of a trigger whose match condition now excludes the event", linkedDana, false, "rerun", nil,
			func(tr *Trigger, _ *mockEvaluator) { tr.MatchCondition = map[string][]string{"action": {"closed"}} }, pressRerunNoRun, "usr-dana", 0, 1},
		{"stop of a run the trigger's restriction does not cover", linkedDana, false, "stop", nil, octocatOnly, pressStopped, "usr-dana", 1, 1},
		{"a run the origin does not have", linkedDana, false, "stop",
			func(o *feedbackOrigin) string { return o.Origin.ID + "/run-9" }, nil, "", "", 0, 1},
		{"an origin of no tenant", linkedDana, false, "stop",
			func(*feedbackOrigin) string { return uuid.NewString() + "/run-1" }, nil, "", "", 0, 1},
		{"a check run kora did not create", linkedDana, false, "rerun",
			func(*feedbackOrigin) string { return "ci-build-12" }, nil, "", "", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eval := &mockEvaluator{allow: true}
			if tt.deny {
				eval.deny = map[string]bool{runScope: true}
			}
			svc, deps, src, o := pressSetup(t, tt.presser, eval)
			if tt.change != nil {
				deps.repo.mu.Lock()
				for _, tr := range deps.repo.triggers {
					tt.change(tr, eval)
				}
				deps.repo.mu.Unlock()
			}
			target := o.Origin.ID + "/run-1"
			if tt.target != nil {
				target = tt.target(o)
			}
			body := checkRunBody("requested_action", "stop", target)
			if tt.action == "rerun" {
				body = checkRunBody("rerequested", "", target)
			}
			ingestEvent(t, svc, src, "check_run", "press-1", body)
			drainPending(t, svc, deps.repo)

			deps.repo.mu.Lock()
			defer deps.repo.mu.Unlock()
			if tt.outcome == "" {
				if len(deps.repo.actions) != 0 {
					t.Fatalf("actions = %+v, want none", deps.repo.actions)
				}
			} else if len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != tt.outcome || deps.repo.actionActors[0] != tt.actor {
				t.Fatalf("actions = %+v, actors %q, want outcome %s by %q", deps.repo.actions, deps.repo.actionActors, tt.outcome, tt.actor)
			} else if a := deps.repo.actions[0]; a.ExternalUserID != "" && a.ExternalUserID != "7" {
				t.Errorf("presser = %q, want 7", a.ExternalUserID)
			}
			deps.agents.mu.Lock()
			defer deps.agents.mu.Unlock()
			if len(deps.agents.terminated) != tt.terminated || (tt.terminated == 1 && deps.agents.terminated[0] != "run-1 Bearer minted-token") {
				t.Errorf("terminated = %q, want %d under the trigger's token", deps.agents.terminated, tt.terminated)
			}
			if len(deps.agents.calls) != tt.runs {
				t.Fatalf("runs started = %d, want %d", len(deps.agents.calls), tt.runs)
			}
			if tt.runs == 2 {
				rerun := deps.agents.calls[1]
				if rerun.sender == nil || rerun.sender.UserID != "usr-dana" || rerun.sender.ExternalID != "7" {
					t.Errorf("re-run sender = %+v, want the presser", rerun.sender)
				}
				d := deps.repo.deliveries[len(deps.repo.deliveries)-1]
				if d.RedeliveryOf == nil || *d.RedeliveryOf != deps.repo.deliveries[0].ID || d.EventType != "pull_request" {
					t.Errorf("re-run delivery = %+v, want a replay of the pull request", d)
				}
				if len(deps.repo.origins) != 2 {
					t.Errorf("origins = %d, want a new one for the re-run", len(deps.repo.origins))
				}
			}
		})
	}
}

// A repeat of a press does nothing, and a press on another tenant's origin or
// on another integration's origin in the tenant is no press.
func TestPress_RepeatAndForeignOrigins(t *testing.T) {
	svc, deps, src, o := pressSetup(t, linkedDana, &mockEvaluator{allow: true})
	otherTenant, otherIntegration := *o, *o
	otherTenant.TenantID, otherTenant.Origin.ID = "other-tenant", uuid.NewString()
	otherIntegration.Integration, otherIntegration.Origin.ID = "github-other", uuid.NewString()
	deps.repo.mu.Lock()
	deps.repo.origins = append(deps.repo.origins, &otherTenant, &otherIntegration)
	deps.repo.mu.Unlock()

	ingestEvent(t, svc, src, "check_run", "press-1", checkRunBody("requested_action", "stop", otherTenant.Origin.ID+"/run-1"))
	ingestEvent(t, svc, src, "check_run", "press-3", checkRunBody("requested_action", "stop", otherIntegration.Origin.ID+"/run-1"))
	deps.agents.mu.Lock()
	if len(deps.agents.terminated) != 0 {
		t.Errorf("terminated = %q, want nothing from a foreign origin", deps.agents.terminated)
	}
	deps.agents.mu.Unlock()
	body := checkRunBody("requested_action", "stop", o.Origin.ID+"/run-1")
	ingestEvent(t, svc, src, "check_run", "press-2", body)
	ingestEvent(t, svc, src, "check_run", "press-2", body)

	deps.repo.mu.Lock()
	defer deps.repo.mu.Unlock()
	if len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != pressStopped {
		t.Errorf("actions = %+v, want one stop", deps.repo.actions)
	}
}

// A Re-run is refused or fails where a replay of the run's delivery would be,
// and a copied external id on another check run is no press.
func TestPress_RerunRefusals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, deps *testDeps, src *SourceResponse, o *feedbackOrigin, eval *mockEvaluator)
		outcome string // "" records no press
	}{
		{"a purged payload", func(_ *testing.T, deps *testDeps, _ *SourceResponse, _ *feedbackOrigin, _ *mockEvaluator) {
			deps.repo.deliveries[0].PayloadPurged, deps.repo.deliveries[0].Payload = true, nil
		}, pressFailed},
		{"a delivery from another source", func(_ *testing.T, deps *testDeps, _ *SourceResponse, _ *feedbackOrigin, _ *mockEvaluator) {
			deps.repo.deliveries[0].SourceID = "another-source"
		}, pressFailed},
		{"a payload from before the current signing secret", func(_ *testing.T, deps *testDeps, src *SourceResponse, _ *feedbackOrigin, _ *mockEvaluator) {
			rotated := time.Now().Add(time.Minute)
			deps.repo.sources[src.ID].SecretRotatedAt = &rotated
		}, pressFailed},
		{"a spent redelivery budget", func(_ *testing.T, deps *testDeps, _ *SourceResponse, _ *feedbackOrigin, _ *mockEvaluator) {
			root := deps.repo.deliveries[0].ID
			for range maxRedeliveriesPerOriginal {
				deps.repo.deliveries = append(deps.repo.deliveries, &Delivery{ID: uuid.NewString(), TenantID: testTenant, RedeliveryOf: &root})
			}
		}, pressFailed},
		{"a routed trigger with a candidate the presser cannot run", func(_ *testing.T, deps *testDeps, _ *SourceResponse, _ *feedbackOrigin, eval *mockEvaluator) {
			for _, tr := range deps.repo.triggers {
				tr.TargetKind, tr.AgentTypeID, tr.AgentSlug = TargetKindRouted, "", ""
				tr.Routing = &RoutingConfig{Candidates: []string{"at-1", "at-2"},
					candidateSlugs: map[string]string{"at-1": "code-reviewer", "at-2": "deployer"}}
			}
			eval.deny = map[string]bool{"agents:runs:deployer:write": true}
		}, pressRefusedForbidden},
		{"a copied external id on another check run", func(_ *testing.T, _ *testDeps, _ *SourceResponse, o *feedbackOrigin, _ *mockEvaluator) {
			o.Origin.Created[integrations.CreatedCheckRun("code-reviewer")] = "999"
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eval := &mockEvaluator{allow: true}
			svc, deps, src, o := pressSetup(t, linkedDana, eval)
			deps.repo.mu.Lock()
			tt.setup(t, deps, src, o, eval)
			deps.repo.mu.Unlock()
			ingestEvent(t, svc, src, "check_run", "press-1", checkRunBody("rerequested", "", o.Origin.ID+"/run-1"))
			drainPending(t, svc, deps.repo)

			deps.repo.mu.Lock()
			defer deps.repo.mu.Unlock()
			if tt.outcome == "" && len(deps.repo.actions) != 0 {
				t.Fatalf("actions = %+v, want none", deps.repo.actions)
			}
			if tt.outcome != "" && (len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != tt.outcome) {
				t.Fatalf("actions = %+v, want %s", deps.repo.actions, tt.outcome)
			}
			deps.agents.mu.Lock()
			defer deps.agents.mu.Unlock()
			if len(deps.agents.calls) != 1 {
				t.Errorf("runs started = %d, want only the original", len(deps.agents.calls))
			}
		})
	}
}

// A check event about a check run or check suite kora created matches no
// trigger. One about another check run does.
func TestCheckEvent_OwnChecksMatchNoTrigger(t *testing.T) {
	svc, deps, src, o := pressSetup(t, linkedDana, &mockEvaluator{allow: true})
	for _, eventType := range []string{"check_run", "check_suite"} {
		if _, err := deps.triggers.CreateTrigger(context.Background(), testTenant, nil, CreateTriggerRequest{
			SourceID: src.ID, Name: eventType, AgentTypeID: "at-1", AgentSlug: "code-reviewer", EventType: eventType, PromptTemplate: "Look",
		}); err != nil {
			t.Fatalf("CreateTrigger %s: %v", eventType, err)
		}
	}
	tests := []struct {
		name, eventType string
		body            []byte
		starts          bool
	}{
		{"kora's check run", "check_run", checkRunBody("completed", "", o.Origin.ID+"/run-1"), false},
		{"kora's check suite", "check_suite", []byte(`{"action":"completed","check_suite":{"id":900},"repository":{"id":42,"full_name":"example-org/api"},"sender":{"id":7}}`), false},
		{"another check run", "check_run", checkRunBody("completed", "", "ci-build-12"), true},
		{"another check suite", "check_suite", []byte(`{"action":"completed","check_suite":{"id":901},"repository":{"id":42,"full_name":"example-org/api"},"sender":{"id":7}}`), true},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(deps.agents.calls)
			ingestEvent(t, svc, src, tt.eventType, fmt.Sprintf("check-%d", i), tt.body)
			drainPending(t, svc, deps.repo)
			deps.agents.mu.Lock()
			started := len(deps.agents.calls) > before
			deps.agents.mu.Unlock()
			if started != tt.starts {
				t.Errorf("started a run = %v, want %v", started, tt.starts)
			}
		})
	}
	if len(deps.repo.actions) != 0 {
		t.Errorf("actions = %+v, want none", deps.repo.actions)
	}
}

// A check event whose ownership lookup fails fails the delivery and fires no trigger.
func TestCheckEvent_LookupFailureMatchesNothing(t *testing.T) {
	svc, deps, src, o := pressSetup(t, linkedDana, &mockEvaluator{allow: true})
	if _, err := deps.triggers.CreateTrigger(context.Background(), testTenant, nil, CreateTriggerRequest{
		SourceID: src.ID, Name: "check_run", AgentTypeID: "at-1", AgentSlug: "code-reviewer", EventType: "check_run", PromptTemplate: "Look",
	}); err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}
	deps.repo.mu.Lock()
	deps.repo.feedbackLookupErr = errors.New("database unavailable")
	deps.repo.mu.Unlock()
	ingestEvent(t, svc, src, "check_run", "check-1", checkRunBody("requested_action", "stop", o.Origin.ID+"/run-1"))
	drainPending(t, svc, deps.repo)

	deps.agents.mu.Lock()
	runs, terminated := len(deps.agents.calls), len(deps.agents.terminated)
	deps.agents.mu.Unlock()
	if runs != 1 || terminated != 0 || len(deps.repo.actions) != 0 {
		t.Errorf("runs = %d, terminated = %d, actions = %d, want nothing done", runs, terminated, len(deps.repo.actions))
	}
	if d := deps.repo.lastDelivery(); d.Status != StatusFailed {
		t.Errorf("delivery status = %s, want failed", d.Status)
	}
}

func TestOriginRun(t *testing.T) {
	reported := &integrations.OriginState{Runs: []integrations.RunState{{RunID: "run-1", Agent: "rev"}}}
	if _, ok := originRun(nil, "run-1"); ok {
		t.Error("a nil origin has a run")
	}
	if r, ok := originRun(&feedbackOrigin{Reported: reported}, "run-1"); !ok || r.Agent != "rev" {
		t.Errorf("originRun = %+v, %v, want the reported run", r, ok)
	}
	if _, ok := originRun(&feedbackOrigin{Reported: reported}, "run-2"); ok {
		t.Error("an origin has a run it does not list")
	}
}
