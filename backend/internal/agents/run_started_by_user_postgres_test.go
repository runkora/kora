package agents

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/events"
)

// senderRun stores a webhook run of the agent whose delivery's sender is the given one.
func senderRun(t *testing.T, r *PostgresRepository, tenant, agentTypeID string, sender *RunSender) string {
	t.Helper()
	run := Run{
		ID: uuid.NewString(), TenantID: tenant, AgentTypeID: agentTypeID, CreatedBy: "trigger-source:src-1",
		StartedBy: &StartedByTrigger{TriggerID: "trig-1", TriggerKind: "webhook", DeliveryID: uuid.NewString(), Sender: sender},
	}
	if _, err := r.CreateRun(context.Background(), run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return run.ID
}

func seedProfile(t *testing.T, r *PostgresRepository, tenant, id, name string) {
	t.Helper()
	ctx := context.Background()
	if _, err := r.pool.Exec(ctx, `INSERT INTO user_profiles (id, tenant_id, email, display_name) VALUES ($1, $2, $1 || '@example.org', $3)`, id, tenant, name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.pool.Exec(ctx, `DELETE FROM user_profiles WHERE tenant_id = $1`, tenant) })
}

// The sender round-trips through the runs columns. The person's display name
// is read from the tenant's own profiles, never the subject and never another
// tenant's row. created_by stays the trigger principal, and the created event carries the match.
func TestPostgres_RunSender(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	alice, elsewhere := "alice-"+uuid.NewString()[:8], "elsewhere-"+uuid.NewString()[:8]
	seedProfile(t, r, tenant, alice, "Alice Liddell")
	seedProfile(t, r, "other-"+tenant, elsewhere, "Someone Elsewhere")
	// Identity names a profile with no name by its email, then its subject.
	byEmail, bySubject := "kim-"+uuid.NewString()[:8], "sam-"+uuid.NewString()[:8]
	seedProfile(t, r, tenant, byEmail, byEmail+"@example.org")
	seedProfile(t, r, tenant, bySubject, bySubject)

	linked := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "583231", Name: "alice-gh", UserID: alice, Match: "link", Provider: "github"})
	foreign := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U1", UserID: elsewhere, Match: "email"})
	unmatched := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "999", Name: "stranger", Match: "none"})
	emailNamed := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U2", Name: "kim", UserID: byEmail, Match: "email"})
	subjectNamed := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U3", Name: "sam", UserID: bySubject, Match: "link"})
	plain := senderRun(t, r, tenant, at.ID, nil)

	want := map[string]*RunSender{
		linked:       {ExternalID: "583231", Name: "alice-gh", UserID: alice, UserName: "Alice Liddell", Match: "link", Provider: "github"},
		foreign:      {ExternalID: "U1", UserID: elsewhere, Match: "email"},
		unmatched:    {ExternalID: "999", Name: "stranger", Match: "none"},
		emailNamed:   {ExternalID: "U2", Name: "kim", UserID: byEmail, UserName: byEmail + "@example.org", Match: "email"},
		subjectNamed: {ExternalID: "U3", Name: "sam", UserID: bySubject, Match: "link"},
		plain:        nil,
	}
	rows, err := r.GetRunRows(ctx, tenant, []string{linked, foreign, unmatched, emailNamed, subjectNamed, plain})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		got, err := r.GetRun(ctx, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, run := range []*Run{&row, got} {
			if run.CreatedBy != "trigger-source:src-1" {
				t.Errorf("run %s created_by = %q, want the trigger principal", run.ID, run.CreatedBy)
			}
			switch sender, w := run.StartedBy.Sender, want[run.ID]; {
			case w == nil && sender != nil:
				t.Errorf("run %s sender = %+v, want none", run.ID, sender)
			case w != nil && (sender == nil || *sender != *w):
				t.Errorf("run %s sender = %+v, want %+v", run.ID, sender, w)
			}
		}
	}

	var created map[string]any
	for _, e := range runEvents(recorded(t, r, tenant)) {
		if e.Subject == "runs/"+linked && e.Type == events.RunCreated {
			created, _ = e.Data.Entity.(map[string]any)
		}
	}
	if created["started_by_user_id"] != alice || created["sender_external_id"] != "583231" || created["sender_match"] != "link" ||
		created["created_by"] != "trigger-source:src-1" {
		t.Errorf("run created event = %+v, want the sender fields and the trigger principal", created)
	}
}

// PersonName reads the tenant's own profile, and a person with no row has no name.
func TestPostgres_PersonName(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	alice, elsewhere := "alice-"+uuid.NewString()[:8], "elsewhere-"+uuid.NewString()[:8]
	seedProfile(t, r, tenant, alice, "Alice Liddell")
	seedProfile(t, r, "other-"+tenant, elsewhere, "Someone Elsewhere")
	// Identity names a profile with no name by its email, then its subject. The subject is not a name here.
	byEmail, bySubject := "kim-"+uuid.NewString()[:8], "sam-"+uuid.NewString()[:8]
	seedProfile(t, r, tenant, byEmail, byEmail+"@example.org")
	seedProfile(t, r, tenant, bySubject, bySubject)
	for id, want := range map[string]string{alice: "Alice Liddell", elsewhere: "", "nobody": "", byEmail: byEmail + "@example.org", bySubject: ""} {
		if got, err := r.PersonName(ctx, tenant, id); err != nil || got != want {
			t.Errorf("PersonName(%s) = %q, %v, want %q", id, got, err, want)
		}
	}
}

// A joined message's sender rides on its message_received event in its own
// fields. The run keeps its starter in the run's sender columns and fields.
func TestPostgres_JoinedMessageSender(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	runID := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "1", UserID: "usr-0", Match: "link", Provider: "github"})
	joined := &StartedByTrigger{TriggerID: "trig-1", Sender: &RunSender{ExternalID: "U2", Name: "dana", UserID: "usr-2", Match: "email", Provider: "slack"}}
	if err := r.AppendRunMessage(ctx, RunMessage{RunID: runID, Content: "more", From: joined}); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CreatedBy != "trigger-source:src-1" || got.StartedBy.Sender.UserID != "usr-0" {
		t.Errorf("run = %s %+v, want the trigger principal and the starting sender", got.CreatedBy, got.StartedBy.Sender)
	}
	var message map[string]any
	for _, e := range runEvents(recorded(t, r, tenant)) {
		if e.Subject == "runs/"+runID && e.Type == events.RunMessageReceived {
			message, _ = e.Data.Entity.(map[string]any)
		}
	}
	if message["started_by_user_id"] != "usr-0" || message["sender_external_id"] != "1" ||
		message["message_sender_external_id"] != "U2" || message["message_sender_user_id"] != "usr-2" ||
		message["message_sender_match"] != "email" || message["message_sender_provider"] != "slack" {
		t.Errorf("message_received = %+v, want the starter and the joining sender apart", message)
	}
}
