package triggers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// fakePressStore records presses, each with the subject of the claims it was recorded under.
type fakePressStore struct {
	actions  []events.FeedbackActionPayload
	actors   []string
	pressErr error
}

func (m *mockRepository) PressTarget(_ context.Context, tenantID, integration, deliveryID, runID string) (pressTarget, bool, error) {
	if m.pressErr != nil {
		return pressTarget{}, false, m.pressErr
	}
	m.fmu.Lock()
	i := slices.IndexFunc(m.origins, func(o feedbackOrigin) bool {
		return o.TenantID == tenantID && o.DeliveryID == deliveryID && o.Feedback.Integration == integration
	})
	var t pressTarget
	if i >= 0 {
		t.Agent, t.State = m.origins[i].Feedback.Runs[runID].Agent, m.origins[i].Feedback.Runs[runID].State
	}
	m.fmu.Unlock()
	if i < 0 {
		return t, false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, dr := range m.deliveryRuns {
		if dr.TenantID == tenantID && dr.Status == RunStatusDispatched && dr.RunID != nil && *dr.RunID == runID {
			t.DeliveryID, t.TriggerID = dr.DeliveryID, dr.TriggerID
			break
		}
	}
	return t, true, nil
}

func (m *mockRepository) RecordFeedbackAction(ctx context.Context, _, _ string, press events.FeedbackActionPayload) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	actor := ""
	if claims, ok := token.ClaimsFromContext(ctx); ok {
		actor = claims.Subject
	}
	m.actions, m.actors = append(m.actions, press), append(m.actors, actor)
	return nil
}

const runScope = "agents:runs:code-reviewer:write"

var (
	linkedDana = identityclient.ResolvedSender{UserID: "usr-dana", DisplayName: "Dana Lee", Method: identityclient.SenderMatchLink, Roles: []string{"reviewers"}, Member: true}
	// departedDana is linked but has no profile or live session in the tenant.
	departedDana = identityclient.ResolvedSender{UserID: "usr-dana", DisplayName: "Dana Lee", Method: identityclient.SenderMatchLink, Roles: []string{"reviewers"}}
	emailDana    = identityclient.ResolvedSender{UserID: "usr-dana", DisplayName: "Dana Lee", Method: identityclient.SenderMatchEmail}
	unlinked     = identityclient.ResolvedSender{Method: identityclient.SenderMatchNone}
)

var pressPRBody = []byte(`{"action":"opened","pull_request":{"number":42,"head":{"sha":"abc123"},"updated_at":"2026-12-07T09:00:00Z"},
	"repository":{"id":9,"full_name":"example-org/api"},"sender":{"id":7,"login":"dana-lee"}}`)

// checkRunBody is a check_run event of the App appID on a check run with
// externalID, sent by GitHub account 7.
func checkRunBody(appID int, action, identifier, externalID string) []byte {
	return fmt.Appendf(nil, `{"action":%q,"requested_action":{"identifier":%q},"check_run":{"id":555,"external_id":%q,"app":{"id":%d}},
		"repository":{"id":9,"full_name":"example-org/api"},"sender":{"id":7,"login":"dana-lee"}}`, action, identifier, externalID, appID)
}

// pressSetup ingests a pull request delivery on a GitHub integration with App
// id 42 that starts run-1 of code-reviewer, and returns the delivery.
func pressSetup(t *testing.T, presser identityclient.ResolvedSender, eval *mockEvaluator) (*Service, *testDeps, *SourceResponse, *Delivery) {
	t.Helper()
	svc, deps, src := senderSetup(t, testIntegration, &fakeSenderLinks{answer: presser})
	fx := newFeedbackFixture(&deps.repo.fakeFeedbackStore)
	fx.host.registry = fakeRegistry{registeredIntegration{TenantID: testTenant, Name: testIntegration, Provider: "github", Connection: testIntegration, Feedback: true, Author: "42"}}
	fx.host.byProvider = integrations.ByProvider
	svc.SetFeedback(fx.host, eval)
	d := ingestEvent(t, svc, deps, src, "pull_request", "pr-1", pressPRBody)
	deps.repo.fmu.Lock()
	defer deps.repo.fmu.Unlock()
	if len(deps.repo.origins) != 1 {
		t.Fatalf("origins = %d, want 1", len(deps.repo.origins))
	}
	deps.repo.origins[0].Feedback.Runs = map[string]runEntry{"run-1": {Agent: "code-reviewer", State: "active", Started: true}}
	return svc, deps, src, d
}

func ingestEvent(t *testing.T, svc *Service, deps *testDeps, src *SourceResponse, eventType, deliveryID string, body []byte) *Delivery {
	t.Helper()
	h := sign(src.Secret, body)
	h.Set("X-GitHub-Event", eventType)
	h.Set("X-GitHub-Delivery", deliveryID)
	if _, err := svc.Ingest(context.Background(), src.ID, h, body); err != nil {
		t.Fatalf("Ingest %s: %v", eventType, err)
	}
	drainPending(t, svc, deps.repo)
	return deps.repo.lastDelivery()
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
		target     func(d *Delivery) string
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
		{"stop of a run the trigger's restriction does not cover", linkedDana, false, "stop", nil, octocatOnly, pressStopped, "usr-dana", 1, 1},
		{"re-run by a linked person with the run scope", linkedDana, false, "rerun", nil, nil, pressRerun, "usr-dana", 0, 2},
		{"re-run by a linked person who is no longer a member", departedDana, false, "rerun", nil, nil, pressRefusedForbidden, "", 0, 1},
		{"re-run without the run scope", linkedDana, true, "rerun", nil, nil, pressRefusedForbidden, "usr-dana", 0, 1},
		{"re-run by an unlinked person", unlinked, false, "rerun", nil, nil, pressRefusedUnlinked, "", 0, 1},
		{"re-run of a trigger now on an agent the presser cannot run", linkedDana, false, "rerun", nil, deployer, pressRefusedForbidden, "usr-dana", 0, 1},
		{"re-run by a presser the trigger's sender restriction excludes", linkedDana, false, "rerun", nil, octocatOnly, pressRefusedForbidden, "usr-dana", 0, 1},
		// The replay applies a role restriction to the event's sender, here one with no role.
		{"re-run of a trigger restricted by role", linkedDana, false, "rerun", nil,
			func(tr *Trigger, _ *mockEvaluator) {
				tr.SenderRestriction = &SenderRestriction{Roles: []string{"MEMBER"}}
			}, pressRerunNoRun, "usr-dana", 0, 1},
		{"re-run of a trigger restricted by role and the presser's id", linkedDana, false, "rerun", nil,
			func(tr *Trigger, _ *mockEvaluator) {
				tr.SenderRestriction = &SenderRestriction{IDs: []string{"dana-lee"}, Roles: []string{"MEMBER"}}
			}, pressRerun, "usr-dana", 0, 2},
		{"re-run of a trigger a person paused", linkedDana, false, "rerun", nil,
			func(tr *Trigger, _ *mockEvaluator) { tr.Enabled = false }, pressRerunNoRun, "usr-dana", 0, 1},
		{"re-run of an auto-paused trigger", linkedDana, false, "rerun", nil,
			func(tr *Trigger, _ *mockEvaluator) { tr.Enabled, tr.AutoPausedAt = false, new(time.Now()) }, pressRerunNoRun, "usr-dana", 0, 1},
		{"re-run of a trigger whose match condition now excludes the event", linkedDana, false, "rerun", nil,
			func(tr *Trigger, _ *mockEvaluator) { tr.MatchCondition = map[string][]string{"action": {"closed"}} }, pressRerunNoRun, "usr-dana", 0, 1},
		{"a run the delivery does not have", linkedDana, false, "stop", func(d *Delivery) string { return d.ID + "/run-9" }, nil, pressRefusedNotFound, "", 0, 1},
		{"a delivery of no feedback", linkedDana, false, "stop", func(*Delivery) string { return uuid.NewString() + "/run-1" }, nil, "", "", 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eval := &mockEvaluator{allow: true}
			if tt.deny {
				eval.deny = map[string]bool{runScope: true}
			}
			svc, deps, src, d := pressSetup(t, tt.presser, eval)
			if tt.change != nil {
				deps.repo.mu.Lock()
				for _, tr := range deps.repo.triggers {
					tt.change(tr, eval)
				}
				deps.repo.mu.Unlock()
			}
			target := d.ID + "/run-1"
			if tt.target != nil {
				target = tt.target(d)
			}
			body := checkRunBody(42, "requested_action", "stop", target)
			if tt.action == "rerun" {
				body = checkRunBody(42, "rerequested", "", target)
			}
			ingestEvent(t, svc, deps, src, "check_run", "press-1", body)

			deps.repo.mu.Lock()
			defer deps.repo.mu.Unlock()
			if tt.outcome == "" {
				if len(deps.repo.actions) != 0 {
					t.Fatalf("actions = %+v, want none", deps.repo.actions)
				}
			} else if len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != tt.outcome || deps.repo.actors[0] != tt.actor {
				t.Fatalf("actions = %+v, actors %q, want outcome %s by %q", deps.repo.actions, deps.repo.actors, tt.outcome, tt.actor)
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
				if s := deps.agents.calls[1].sender; s == nil || s.UserID != "usr-dana" || s.ExternalID != "7" {
					t.Errorf("re-run sender = %+v, want the presser", s)
				}
				dup := deps.repo.deliveries[len(deps.repo.deliveries)-1]
				if dup.RedeliveryOf == nil || *dup.RedeliveryOf != d.ID || dup.EventType != "pull_request" || dup.FiredBy != "usr-dana" {
					t.Errorf("re-run delivery = %+v, want a replay of the pull request", dup)
				}
				if len(deps.repo.origins) != 2 {
					t.Errorf("origins = %d, want a new one for the re-run", len(deps.repo.origins))
				}
			}
		})
	}
}

// Stop refuses a run that has ended in the view or in kora-agents and terminates
// nothing. An idle run is live.
func TestPress_StopRefusesAnEndedRun(t *testing.T) {
	for _, tc := range []struct{ view, live string }{
		{"completed", ""}, {"failed", ""}, {"budget_exhausted", ""}, {"terminated", ""},
		{"active", "completed"}, {"idle", "terminated"}, {"idle", "idle"},
	} {
		svc, deps, src, d := pressSetup(t, linkedDana, &mockEvaluator{allow: true})
		deps.repo.fmu.Lock()
		deps.repo.origins[0].Feedback.Runs["run-1"] = runEntry{Agent: "code-reviewer", State: tc.view, Started: true}
		deps.repo.fmu.Unlock()
		deps.agents.mu.Lock()
		deps.agents.runStates = map[string]string{"run-1": tc.live}
		deps.agents.mu.Unlock()
		ingestEvent(t, svc, deps, src, "check_run", "press-1", checkRunBody(42, "requested_action", "stop", d.ID+"/run-1"))

		want, terminated := pressRefusedNotLive, 0
		if tc.live == "idle" {
			want, terminated = pressStopped, 1
		}
		if len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != want || len(deps.agents.terminated) != terminated {
			t.Errorf("view %s, live %s: actions = %+v, terminated = %q, want %s", tc.view, tc.live, deps.repo.actions, deps.agents.terminated, want)
		}
	}
}

// A repeat of a press does nothing. A press on a delivery of another tenant
// or of another integration in the tenant is no press.
func TestPress_RepeatAndForeignDeliveries(t *testing.T) {
	svc, deps, src, d := pressSetup(t, linkedDana, &mockEvaluator{allow: true})
	deps.repo.fmu.Lock()
	otherTenant, otherIntegration := deps.repo.origins[0], deps.repo.origins[0]
	otherTenant.TenantID, otherTenant.DeliveryID = "other-tenant", uuid.NewString()
	otherIntegration.Feedback.Integration, otherIntegration.DeliveryID = "github-other", uuid.NewString()
	deps.repo.origins = append(deps.repo.origins, otherTenant, otherIntegration)
	deps.repo.fmu.Unlock()

	ingestEvent(t, svc, deps, src, "check_run", "press-1", checkRunBody(42, "requested_action", "stop", otherTenant.DeliveryID+"/run-1"))
	ingestEvent(t, svc, deps, src, "check_run", "press-2", checkRunBody(42, "requested_action", "stop", otherIntegration.DeliveryID+"/run-1"))
	body := checkRunBody(42, "requested_action", "stop", d.ID+"/run-1")
	ingestEvent(t, svc, deps, src, "check_run", "press-3", body)
	ingestEvent(t, svc, deps, src, "check_run", "press-3", body)

	if len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != pressStopped {
		t.Errorf("actions = %+v, want one stop", deps.repo.actions)
	}
	if len(deps.agents.terminated) != 1 {
		t.Errorf("terminated = %q, want one", deps.agents.terminated)
	}
}

// Another App's check_run event is no press, even with a copied external id,
// and matches triggers; one of the integration's App matches none.
func TestPress_AnotherAppsCheckRun(t *testing.T) {
	svc, deps, src, d := pressSetup(t, linkedDana, &mockEvaluator{allow: true})
	if _, err := deps.triggers.CreateTrigger(context.Background(), testTenant, nil, CreateTriggerRequest{
		SourceID: src.ID, Name: "checks", AgentTypeID: "at-1", AgentSlug: "code-reviewer", EventType: "check_run", PromptTemplate: "Look",
	}); err != nil {
		t.Fatalf("CreateTrigger: %v", err)
	}
	ingestEvent(t, svc, deps, src, "check_run", "own", checkRunBody(42, "completed", "", d.ID+"/run-1"))
	if got := deps.agents.callCount(); got != 1 {
		t.Errorf("runs started = %d after the App's own check run, want 1", got)
	}
	ingestEvent(t, svc, deps, src, "check_run", "copied", checkRunBody(7, "rerequested", "", d.ID+"/run-1"))
	if got := deps.agents.callCount(); got != 2 {
		t.Errorf("runs started = %d after another App's check run, want 2", got)
	}
	if len(deps.repo.actions) != 0 || len(deps.agents.terminated) != 0 {
		t.Errorf("actions = %+v, terminated = %q, want no press", deps.repo.actions, deps.agents.terminated)
	}
}

// A Re-run fails where a replay would or on a failed lookup, and is refused for
// a routed candidate the presser cannot run.
func TestPress_RerunFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(deps *testDeps, src *SourceResponse, eval *mockEvaluator)
		outcome string
	}{
		{"a purged payload", func(deps *testDeps, _ *SourceResponse, _ *mockEvaluator) {
			deps.repo.deliveries[0].PayloadPurged, deps.repo.deliveries[0].Payload = true, nil
		}, pressFailed},
		{"a delivery from another source", func(deps *testDeps, _ *SourceResponse, _ *mockEvaluator) {
			deps.repo.deliveries[0].SourceID = "another-source"
		}, pressFailed},
		{"a payload from before the current signing secret", func(deps *testDeps, src *SourceResponse, _ *mockEvaluator) {
			deps.repo.sources[src.ID].SecretRotatedAt = new(time.Now().Add(time.Minute))
		}, pressFailed},
		{"a spent redelivery budget", func(deps *testDeps, _ *SourceResponse, _ *mockEvaluator) {
			root := deps.repo.deliveries[0].ID
			for range maxRedeliveriesPerOriginal {
				deps.repo.deliveries = append(deps.repo.deliveries, &Delivery{ID: uuid.NewString(), TenantID: testTenant, RedeliveryOf: &root})
			}
		}, pressFailed},
		{"a routed trigger with a candidate the presser cannot run", func(deps *testDeps, _ *SourceResponse, eval *mockEvaluator) {
			for _, tr := range deps.repo.triggers {
				tr.TargetKind, tr.AgentTypeID, tr.AgentSlug = TargetKindRouted, "", ""
				tr.Routing = &RoutingConfig{Candidates: []string{"at-1", "at-2"}, candidateSlugs: map[string]string{"at-1": "code-reviewer", "at-2": "deployer"}}
			}
			eval.deny = map[string]bool{"agents:runs:deployer:write": true}
		}, pressRefusedForbidden},
		{"a failed lookup", func(deps *testDeps, _ *SourceResponse, _ *mockEvaluator) {
			deps.repo.pressErr = errors.New("database unavailable")
		}, pressFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eval := &mockEvaluator{allow: true}
			svc, deps, src, d := pressSetup(t, linkedDana, eval)
			deps.repo.mu.Lock()
			tt.setup(deps, src, eval)
			deps.repo.mu.Unlock()
			ingestEvent(t, svc, deps, src, "check_run", "press-1", checkRunBody(42, "rerequested", "", d.ID+"/run-1"))

			if len(deps.repo.actions) != 1 || deps.repo.actions[0].Outcome != tt.outcome {
				t.Fatalf("actions = %+v, want %s", deps.repo.actions, tt.outcome)
			}
			if got := deps.agents.callCount(); got != 1 {
				t.Errorf("runs started = %d, want only the original", got)
			}
		})
	}
}
