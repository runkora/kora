package agents

import (
	"context"
	"encoding/json"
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

// The sender of a joined message is a record, and the message is not a person's
// turn. TestPostgres_JoinedMessageSender holds the run to its principal and starting sender.
func TestSendMessage_JoinedSenderChangesNoPrincipal(t *testing.T) {
	svc, repo, sm := joinedRunSetup(t)
	ctx := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeService, "trigger-source:src-1")
	sender := RunSender{ExternalID: "583231", Name: "dana-lee", UserID: "usr-1", Match: "link", Provider: "github"}
	if err := svc.run.SendMessage(ctx, "run-1", SendMessageRequest{Content: "x", TriggerID: "trig-1", Sender: &sender}); err != nil {
		t.Fatalf("SendMessage: %v", err)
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

// A matched person with no name of their own, as the run reads them when the
// profile holds only the subject fallback, reaches the agent as the account.
func TestRunSenderAgentFrom_MatchedPersonWithNoName(t *testing.T) {
	s := &RunSender{ExternalID: "1", Name: "dana-lee", UserID: "usr-1", Match: "link", Provider: "github"}
	if got := s.agentFrom(); got.Name != "" || got.Account != "dana-lee" || got.Match != "link" {
		t.Errorf("agent reads %+v, want the account only", got)
	}
}
