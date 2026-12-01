package agents

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// fakePersonNames answers PersonName from a map.
type fakePersonNames map[string]string

func (f fakePersonNames) PersonName(_ context.Context, tenantID, userID string) (string, error) {
	return f[tenantID+"/"+userID], nil
}

func joinedRunSetup(t *testing.T) (*testServiceFacade, *mockRepository, *mockSMClient) {
	t.Helper()
	svc, repo, _, sm := newTestService(t)
	svc.run.SetPersonNames(fakePersonNames{"t-1/usr-1": "Dana Lee"})
	at := seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: "t-1", Slug: "bot", MaxConcurrentRuns: 5})
	seedRun(t, repo, Run{ID: "run-1", TenantID: "t-1", AgentTypeID: at.ID, State: RunStateActive, CreatedBy: "trigger-source:src-1",
		StartedBy: &StartedByTrigger{TriggerID: "trig-0", Sender: &RunSender{ExternalID: "1", Name: "starter", UserID: "usr-0", Match: "link"}}})
	return svc, repo, sm
}

func TestSendMessage_JoinedSenderReachesAgent(t *testing.T) {
	tests := []struct {
		name   string
		sender RunSender
		want   *sessionmanager.FromSender
	}{
		{"matched", RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link", Provider: "github"},
			&sessionmanager.FromSender{Name: "Dana Lee", Account: "dana-lee", Provider: "github", Match: "link"}},
		{"unmatched", RunSender{ExternalID: "U1", Name: "dana", Match: "none", Provider: "slack"},
			&sessionmanager.FromSender{Account: "dana", Provider: "slack", Match: "none"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, sm := joinedRunSetup(t)
			ctx := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger-source:src-1")
			sender := tt.sender
			if err := svc.run.SendMessage(ctx, "run-1", SendMessageRequest{Content: "x", TriggerID: "trig-1", DeliveryID: "d-1", Sender: &sender}); err != nil {
				t.Fatalf("SendMessage: %v", err)
			}
			want := &sessionmanager.From{Kind: "trigger", ID: "trig-1", DeliveryID: "d-1", Sender: tt.want}
			sm.mu.Lock()
			defer sm.mu.Unlock()
			if len(sm.sentFrom) != 1 || !reflect.DeepEqual(sm.sentFrom[0], want) {
				t.Errorf("senders = %+v, want %+v", sm.sentFrom, want)
			}

			repo.mu.Lock()
			defer repo.mu.Unlock()
			if len(repo.messages) != 1 || repo.messages[0].From == nil || repo.messages[0].From.Sender == nil ||
				repo.messages[0].From.Sender.ExternalID != tt.sender.ExternalID {
				t.Errorf("stored message = %+v, want it to carry the sender", repo.messages)
			}
			var payload triggerMessagePayload
			for _, e := range repo.events["run-1"] {
				if e.EventType == eventTriggerMessage {
					_ = json.Unmarshal(e.Payload, &payload)
				}
			}
			if payload.Sender == nil || payload.Sender.ExternalID != tt.sender.ExternalID || payload.Sender.Provider != tt.sender.Provider {
				t.Errorf("trigger_message sender = %+v, want %+v", payload.Sender, tt.sender)
			}
		})
	}
}

// The sender of a joined message is a record. The run keeps its principal and
// the sender it started with, and the message is not a person's turn.
func TestSendMessage_JoinedSenderChangesNoPrincipal(t *testing.T) {
	svc, repo, sm := joinedRunSetup(t)
	ctx := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger-source:src-1")
	sender := RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link", Provider: "github"}
	if err := svc.run.SendMessage(ctx, "run-1", SendMessageRequest{Content: "x", TriggerID: "trig-1", Sender: &sender}); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	run, err := repo.GetRun(context.Background(), "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.CreatedBy != "trigger-source:src-1" || run.StartedBy.Sender.UserID != "usr-0" {
		t.Errorf("run created_by %q started by %+v, want the source principal and the starting sender", run.CreatedBy, run.StartedBy.Sender)
	}
	repo.mu.Lock()
	if m := repo.messages[0]; m.Sender != nil {
		t.Errorf("message sender = %+v, want none: a trigger is not a person or an agent", m.Sender)
	}
	repo.mu.Unlock()
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if sm.sentFromPerson[0] || sm.sentIdleTimeouts[0] != 0 {
		t.Errorf("from person %v, idle timeout %d, want a trigger's message", sm.sentFromPerson[0], sm.sentIdleTimeouts[0])
	}
}

func TestSendMessage_RefusesSender(t *testing.T) {
	matched := &RunSender{ExternalID: "583231", UserID: "usr-1", Match: "link"}
	tests := []struct {
		name string
		ctx  context.Context
		req  SendMessageRequest
		want error
	}{
		{"from a person", personCtx("t-1", "user-ada", "Ada", "ada@example.com"),
			SendMessageRequest{Content: "x", Sender: matched}, ErrTriggerAttributionRefused},
		{"from a source that names no trigger", withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger-source:src-1"),
			SendMessageRequest{Content: "x", Sender: matched}, ErrTriggerAttributionRefused},
		{"a malformed sender", withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger-source:src-1"),
			SendMessageRequest{Content: "x", TriggerID: "trig-1", Sender: &RunSender{ExternalID: "583231", Match: "link"}}, ErrRunSenderInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, sm := joinedRunSetup(t)
			if err := svc.run.SendMessage(tt.ctx, "run-1", tt.req); !errors.Is(err, tt.want) {
				t.Fatalf("SendMessage err = %v, want %v", err, tt.want)
			}
			repo.mu.Lock()
			defer repo.mu.Unlock()
			sm.mu.Lock()
			defer sm.mu.Unlock()
			if len(repo.messages) != 0 || len(sm.sentFrom) != 0 {
				t.Error("a refused message was stored or sent")
			}
		})
	}
}

// A display name that identity filled from the email or the subject never reaches the agent.
func TestRunSenderAgentFrom_NoEmailOrIDAsName(t *testing.T) {
	for _, name := range []string{"dana.lee@example.org", "usr-1"} {
		s := &RunSender{ExternalID: "1", Name: "dana-lee", UserID: "usr-1", UserName: name, Match: "link", Provider: "github"}
		if got := s.agentFrom(); got.Name != "" || got.Account != "dana-lee" {
			t.Errorf("agent reads %+v for user name %q, want the account only", got, name)
		}
	}
}

// The first message of a run started by a matched sender names the person.
func TestFirstMessage_CarriesTheRunSender(t *testing.T) {
	f, repo, _, sm := newTestService(t)
	at := seedAutonomousAgentType(t, repo, "at-1", "t1", "reviewer")
	ctx := withPrincipalCtx(context.Background(), "t1", token.PrincipalTypeService, "trigger-source:src-1")
	req := StartRunRequest{AgentTypeID: at.ID, InitialMessage: "review", TriggerID: "trig-1", TriggerName: "PRs",
		Sender: &RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link", Provider: "github"}}
	if _, err := startAndSchedule(ctx, f.run, req); err != nil {
		t.Fatalf("startAndSchedule: %v", err)
	}
	sm.mu.Lock()
	defer sm.mu.Unlock()
	if len(sm.sentFrom) != 1 || sm.sentFrom[0].Sender == nil {
		t.Fatalf("senders = %+v, want the run's sender", sm.sentFrom)
	}
	if got := *sm.sentFrom[0].Sender; got.Account != "dana-lee" || got.Provider != "github" || got.Match != "link" {
		t.Errorf("first message sender = %+v", got)
	}
}
