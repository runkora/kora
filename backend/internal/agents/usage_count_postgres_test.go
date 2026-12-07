package agents

import (
	"context"
	"testing"
)

// The agent count the usage status reports is the one the agents limit admits a create against:
// a deleted agent does not count, and another tenant's agents do not either.
func TestPostgres_CountTenantAgents(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()
	env := testEnvironment(t, r, tenant, "go")

	if n, err := r.CountTenantAgents(ctx, tenant); err != nil || n != 0 {
		t.Fatalf("CountTenantAgents of a tenant with none = %d, %v, want 0", n, err)
	}
	var ids []string
	for range 3 {
		at := testAgentType(tenant, AgentEnvironment{EnvironmentID: env.ID, IsDefault: true})
		at.Name = at.Slug
		if err := r.CreateAgentType(ctx, at, nil); err != nil {
			t.Fatalf("CreateAgentType: %v", err)
		}
		ids = append(ids, at.ID)
	}
	if n, err := r.CountTenantAgents(ctx, tenant); err != nil || n != 3 {
		t.Fatalf("CountTenantAgents = %d, %v, want 3", n, err)
	}
	if err := r.SoftDeleteAgentType(ctx, ids[0]); err != nil {
		t.Fatalf("SoftDeleteAgentType: %v", err)
	}
	if n, err := r.CountTenantAgents(ctx, tenant); err != nil || n != 2 {
		t.Errorf("CountTenantAgents after a delete = %d, %v, want 2", n, err)
	}
	if n, err := r.CountTenantAgents(ctx, tenant+"-other"); err != nil || n != 0 {
		t.Errorf("CountTenantAgents of another tenant = %d, %v, want 0", n, err)
	}
}
