package agents

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

// An agent's bundle slugs are written with it, replaced on update, named in
// the updated event's changes and removed with the agent.
func TestPostgres_AgentBundles(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()

	at := testAgentType(tenant)
	at.Bundles = []string{"review", "docs"}
	if err := r.CreateAgentType(ctx, at, nil); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetAgentType(ctx, at.ID)
	if err != nil || !slices.Equal(got.Bundles, []string{"docs", "review"}) {
		t.Fatalf("created bundles = %v, %v, want slug order", got.Bundles, err)
	}
	other := testAgentType(tenant)
	if err := r.CreateAgentType(ctx, other, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetAgentType(ctx, other.ID); got.Bundles == nil || len(got.Bundles) != 0 {
		t.Errorf("an agent with no bundles reads %#v, want an empty list", got.Bundles)
	}

	byBundle := func(slug string) []string {
		t.Helper()
		ats, err := r.ListAgentTypesByBundle(ctx, tenant, slug)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, a := range ats {
			ids = append(ids, a.ID)
		}
		return ids
	}
	if ids := byBundle("review"); !slices.Equal(ids, []string{at.ID}) {
		t.Errorf("agents of review = %v, want only the assigned agent", ids)
	}
	if ids, _ := r.ListAgentTypesByBundle(ctx, "other-"+tenant, "review"); len(ids) != 0 {
		t.Errorf("another tenant lists %v", ids)
	}

	got.Bundles = []string{"docs"}
	if err := r.UpdateAgentType(ctx, *got); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetAgentType(ctx, at.ID); !slices.Equal(got.Bundles, []string{"docs"}) {
		t.Errorf("updated bundles = %v", got.Bundles)
	}
	var changed []string
	var raw json.RawMessage
	if err := r.pool.QueryRow(ctx, `SELECT envelope->'data'->'changed' FROM event_outbox WHERE tenant_id = $1 AND type = 'agents.agent.updated.v1'`, tenant).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &changed); err != nil || !slices.Contains(changed, "bundles") {
		t.Errorf("changed = %s, want bundles named", raw)
	}

	if err := r.DeleteAgentType(ctx, at.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM agent_bundles WHERE agent_type_id = $1`, at.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("bundle rows after delete = %d, %v", left, err)
	}
}
