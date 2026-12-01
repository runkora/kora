package agents

import (
	"context"
	"slices"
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

	linked := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "583231", Name: "alice-gh", UserID: alice, Match: "link"})
	foreign := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U1", UserID: elsewhere, Match: "email"})
	unmatched := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "999", Name: "stranger", Match: "none"})
	emailNamed := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U2", Name: "kim", UserID: byEmail, Match: "email"})
	subjectNamed := senderRun(t, r, tenant, at.ID, &RunSender{ExternalID: "U3", Name: "sam", UserID: bySubject, Match: "link"})
	plain := senderRun(t, r, tenant, at.ID, nil)

	want := map[string]*RunSender{
		linked:       {ExternalID: "583231", Name: "alice-gh", UserID: alice, UserName: "Alice Liddell", Match: "link"},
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

// started_by_user narrows what the caller can already read. A matched person
// with no scope on the agent, or matched on a delegated agent's run, does not see the run.
func TestPostgres_StartedByUserFilter(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	deploy := seedRunAgentType(t, r, tenant, IdentityModeAutonomous).ID
	review := seedRunAgentType(t, r, tenant, IdentityModeAutonomous).ID
	del := seedRunAgentType(t, r, tenant, IdentityModeDelegated).ID
	by := func(user string) *RunSender {
		return &RunSender{ExternalID: "ext-" + user, UserID: user, Match: "link"}
	}

	a := senderRun(t, r, tenant, deploy, by("alice"))
	b := senderRun(t, r, tenant, review, by("alice"))
	c := senderRun(t, r, tenant, deploy, by("bob"))
	d := senderRun(t, r, tenant, del, by("alice"))
	senderRun(t, r, tenant, deploy, &RunSender{ExternalID: "ext-stranger", Match: "none"})
	own := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: review, CreatedBy: "alice"}
	if _, err := r.CreateRun(ctx, own); err != nil {
		t.Fatal(err)
	}

	all := []string{deploy, review, del}
	for _, tc := range []struct {
		name  string
		scope RunScope
		user  string
		want  []string
	}{
		{"me, every agent", RunScope{AgentTypeIDs: all, Vis: RunVisibility{Subject: "alice"}}, "me", []string{a, b}},
		{"me, one agent in scope", RunScope{AgentTypeIDs: []string{deploy}, Vis: RunVisibility{Subject: "alice"}}, "me", []string{a}},
		{"me, own runs only", RunScope{Vis: RunVisibility{Subject: "alice"}, Own: true}, "me", nil},
		{"me, nothing granted", RunScope{Vis: RunVisibility{Subject: "alice"}}, "me", nil},
		{"me, no subject", RunScope{AgentTypeIDs: all, Vis: RunVisibility{SeeAll: true}}, "me", nil},
		{"an id, as an admin", RunScope{AgentTypeIDs: all, Vis: RunVisibility{SeeAll: true, Subject: "bob"}}, "alice", []string{a, b, d}},
		{"me, as an admin", RunScope{AgentTypeIDs: all, Vis: RunVisibility{SeeAll: true, Subject: "bob"}}, "me", []string{c}},
		{"an id, without the agent in scope", RunScope{AgentTypeIDs: []string{review}, Vis: RunVisibility{Subject: "bob"}}, "bob", nil},
		{"an id, a delegated agent only", RunScope{AgentTypeIDs: []string{del}, Vis: RunVisibility{Subject: "bob"}}, "alice", nil},
		{"an id nobody has", RunScope{AgentTypeIDs: all, Vis: RunVisibility{SeeAll: true, Subject: "bob"}}, "nobody", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs, err := r.ListRuns(ctx, tenant, RunListQuery{Scope: tc.scope, StartedByUser: tc.user, Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, run := range runs {
				got = append(got, run.ID)
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tc.want))
			if !slices.Equal(got, want) {
				t.Errorf("runs = %v, want %v", got, want)
			}
		})
	}
}
