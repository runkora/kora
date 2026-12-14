package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Postgres integration test for the run→trigger backlink. Runs only when
// KORA_TEST_DB_URL points at a database with the kora-agents migrations
// applied; otherwise it skips. Mirrors drafts_postgres_test.go.
//
//	KORA_TEST_DB_URL='postgres://kora:kora@localhost:5432/kora_test?sslmode=disable' \
//	  go test ./internal/agents/ -run Postgres_RunTrigger
func testRunRepo(t *testing.T) (*PostgresRepository, string) {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run run-attribution Postgres integration tests")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("database unreachable: %v", err)
	}
	tenant := "test-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM event_outbox WHERE tenant_id=$1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM events WHERE tenant_id=$1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM runs WHERE tenant_id=$1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM run_link_chains WHERE tenant_id=$1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM tenant_claim_state WHERE tenant_id=$1`, tenant)
		_, _ = pool.Exec(ctx, `DELETE FROM agent_types WHERE tenant_id=$1`, tenant)
		pool.Close()
	})
	return NewPostgresRepository(storage.NewPool(pool)), tenant
}

func seedRunAgentType(t *testing.T, r *PostgresRepository, tenant string, mode IdentityMode) AgentType {
	t.Helper()
	at := AgentType{
		ID:                uuid.NewString(),
		TenantID:          tenant,
		Name:              "Reviewer",
		Slug:              "reviewer-" + uuid.NewString()[:8],
		State:             AgentTypeStateActive,
		MaxConcurrentRuns: 5,
		IdentityMode:      mode,
		GrantScopes:       []string{},
		Connectors:        []Connector{},
		MCPTools:          []string{},
	}
	if err := r.CreateAgentType(context.Background(), at, nil); err != nil {
		t.Fatalf("CreateAgentType: %v", err)
	}
	return at
}

// The attribution round-trips through the real columns, and a run nobody
// attributed reads back with none — the absence is what "a person started this"
// means everywhere downstream.
func TestPostgres_RunTriggerAttribution(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)

	started := Run{
		ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "trigger:trig-1",
		StartedBy: &StartedByTrigger{
			TriggerID:   "trig-1",
			TriggerName: "Nightly review",
			TriggerKind: "scheduled",
			DeliveryID:  "deliv-1",
		},
	}
	if _, _, err := r.CreateRun(ctx, started); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	got, err := r.GetRun(ctx, started.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.StartedBy == nil {
		t.Fatal("started_by lost in the round trip")
	}
	if *got.StartedBy != *started.StartedBy {
		t.Errorf("started_by = %+v, want %+v", got.StartedBy, started.StartedBy)
	}

	human := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "user-1"}
	if _, _, err := r.CreateRun(ctx, human); err != nil {
		t.Fatalf("CreateRun(human): %v", err)
	}
	gotHuman, err := r.GetRun(ctx, human.ID)
	if err != nil {
		t.Fatalf("GetRun(human): %v", err)
	}
	if gotHuman.StartedBy != nil {
		t.Errorf("started_by = %+v, want nil for a human-started run", gotHuman.StartedBy)
	}

	// The list path shares selectRun, so the attribution has to survive it too:
	// the runs list is where a person notices a run they did not start.
	runs, err := r.ListRuns(ctx, tenant, RunListQuery{Scope: RunScope{AgentTypeIDs: []string{at.ID}, Vis: RunVisibility{SeeAll: true}}, Limit: 50})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	var found bool
	for _, run := range runs {
		if run.ID == started.ID {
			found = true
			if run.StartedBy == nil || *run.StartedBy != *started.StartedBy {
				t.Errorf("listed run started_by = %+v, want the attribution", run.StartedBy)
			}
		}
	}
	if !found {
		t.Error("the trigger-started run is missing from the listing")
	}
}

// The name is a snapshot, not a reference: nothing joins to a triggers table
// that lives in another service's schema, so a run started by a trigger that no
// longer exists still reads as something a person recognizes.
func TestPostgres_RunTriggerAttribution_NoForeignKey(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)

	run := Run{
		ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "trigger:ghost",
		StartedBy: &StartedByTrigger{TriggerID: "no-such-trigger", TriggerName: "Deleted trigger"},
	}
	if _, _, err := r.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun with an unknown trigger id must be accepted: %v", err)
	}
	got, err := r.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if got.StartedBy == nil || got.StartedBy.TriggerName != "Deleted trigger" {
		t.Errorf("started_by = %+v, want the snapshot name", got.StartedBy)
	}
	if got.StartedBy.DeliveryID != "" || got.StartedBy.TriggerKind != "" {
		t.Errorf("started_by = %+v, want delivery_id and trigger_kind empty when none was recorded", got.StartedBy)
	}
}

// Sources round-trip through the jsonb column, a join appends without
// duplicating by URL, and a run with none reads as an empty list.
func TestPostgres_RunSources(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)

	run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "trigger:t", Sources: []RunSource{srcSlack, srcPR}}
	if _, _, err := r.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if linkErr, err := r.AppendRunMessage(ctx, RunMessage{RunID: run.ID, TenantID: tenant, Content: "join", Sources: []RunSource{srcPR, srcRepo}}); err != nil || linkErr != nil {
		t.Fatalf("AppendRunMessage: %v, link %v", err, linkErr)
	}
	got, err := r.GetRun(ctx, run.ID)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	want := []RunSource{srcSlack, srcPR, srcRepo}
	if len(got.Sources) != len(want) {
		t.Fatalf("sources = %+v, want %+v", got.Sources, want)
	}
	for i := range want {
		if !reflect.DeepEqual(got.Sources[i], want[i]) {
			t.Errorf("sources[%d] = %+v, want %+v", i, got.Sources[i], want[i])
		}
	}

	none := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "user-1"}
	if _, _, err := r.CreateRun(ctx, none); err != nil {
		t.Fatalf("CreateRun(none): %v", err)
	}
	gotNone, _ := r.GetRun(ctx, none.ID)
	if gotNone.Sources == nil || len(gotNone.Sources) != 0 {
		t.Errorf("sources = %#v, want an empty list", gotNone.Sources)
	}
	// The run total is capped; further distinct sources are dropped.
	for i := range maxRunSourcesPerRun/agentsclient.MaxRunSourcesPerRequest + 1 {
		batch := make([]RunSource, agentsclient.MaxRunSourcesPerRequest)
		for j := range batch {
			batch[j] = RunSource{Kind: srcPR.Kind, URL: fmt.Sprintf("https://example.com/%d/%d", i, j), Label: "x"}
		}
		if _, err := r.AppendRunMessage(ctx, RunMessage{RunID: run.ID, TenantID: tenant, Content: "join", Sources: batch}); err != nil {
			t.Fatalf("AppendRunMessage(batch %d): %v", i, err)
		}
	}
	capped, _ := r.GetRun(ctx, run.ID)
	if len(capped.Sources) != maxRunSourcesPerRun {
		t.Errorf("sources = %d, want capped at %d", len(capped.Sources), maxRunSourcesPerRun)
	}
	// A join names the run's tenant. A join with sources from another tenant is refused.
	if _, err := r.AppendRunMessage(ctx, RunMessage{RunID: none.ID, TenantID: "other-" + tenant, Content: "join", Sources: []RunSource{srcPR}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("join across tenants: err = %v, want ErrNotFound", err)
	}
}

// A person's message stores its sender; a trigger's message stores none.
func TestPostgres_RunMessageSender(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := context.Background()
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	run := Run{ID: uuid.NewString(), TenantID: tenant, AgentTypeID: at.ID, CreatedBy: "user-1"}
	if _, _, err := r.CreateRun(ctx, run); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	sender := &MessageSender{ID: "user-1", Type: "USER", Name: "Dev User"}
	if _, err := r.AppendRunMessage(ctx, RunMessage{RunID: run.ID, Content: "from a person", Sender: sender}); err != nil {
		t.Fatalf("AppendRunMessage(person): %v", err)
	}
	if _, err := r.AppendRunMessage(ctx, RunMessage{RunID: run.ID, Content: "from a trigger", From: &StartedByTrigger{TriggerID: "trig-1"}}); err != nil {
		t.Fatalf("AppendRunMessage(trigger): %v", err)
	}
	rows, err := r.pool.Query(ctx, `SELECT content, sender_id, sender_type, sender_name FROM run_messages WHERE run_id=$1 ORDER BY sequence_no`, run.ID)
	if err != nil {
		t.Fatalf("select run_messages: %v", err)
	}
	defer rows.Close()
	type row struct {
		content          string
		id, typ, display *string
	}
	var got []row
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.content, &x.id, &x.typ, &x.display); err != nil {
			t.Fatalf("scan: %v", err)
		}
		got = append(got, x)
	}
	if len(got) != 2 {
		t.Fatalf("rows = %d, want 2", len(got))
	}
	if p := got[0]; p.id == nil || *p.id != "user-1" || p.typ == nil || *p.typ != "USER" || p.display == nil || *p.display != "Dev User" {
		t.Errorf("person's message sender = %v %v %v, want user-1 USER Dev User", p.id, p.typ, p.display)
	}
	if tr := got[1]; tr.id != nil || tr.typ != nil || tr.display != nil {
		t.Errorf("trigger's message sender = %v %v %v, want none", tr.id, tr.typ, tr.display)
	}
}
