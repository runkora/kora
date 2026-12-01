package agents

import (
	"context"
	"testing"

	"github.com/google/uuid"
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
// is read from the tenant's own profiles, never another tenant's row, and
// created_by stays the trigger principal.
func TestPostgres_RunSender(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	alice, elsewhere := "alice-"+uuid.NewString()[:8], "elsewhere-"+uuid.NewString()[:8]
	seedProfile(t, r, tenant, alice, "Alice Liddell")
	seedProfile(t, r, "other-"+tenant, elsewhere, "Someone Elsewhere")

	linked := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "583231", Name: "alice-gh", UserID: alice, Match: "link", Provider: "github"})
	foreign := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U1", UserID: elsewhere, Match: "email"})
	unmatched := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "999", Name: "stranger", Match: "none"})
	plain := senderRun(t, r, tenant, at.ID, nil)

	want := map[string]*RunSender{
		linked:    {ExternalID: "583231", Name: "alice-gh", UserID: alice, UserName: "Alice Liddell", Match: "link", Provider: "github"},
		foreign:   {ExternalID: "U1", UserID: elsewhere, Match: "email"},
		unmatched: {ExternalID: "999", Name: "stranger", Match: "none"},
		plain:     nil,
	}
	rows, err := r.GetRunRows(ctx, tenant, []string{linked, foreign, unmatched, plain})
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
