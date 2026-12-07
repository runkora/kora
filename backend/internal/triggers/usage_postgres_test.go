package triggers

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestPostgres_TriggerCounterCountsEveryTriggerOfTheTenant(t *testing.T) {
	r, tenant := testRepo(t)
	other := tenant + "-other"
	ctx := context.Background()
	counter := NewTriggerCounter(r.pool)

	if n, err := counter.Count(ctx, tenant); err != nil || n != 0 {
		t.Fatalf("Count of a tenant with none = %d, %v, want 0", n, err)
	}
	for i, enabled := range []bool{true, false} {
		tr := &Trigger{
			ID: uuid.NewString(), TenantID: tenant, Kind: KindManual, Name: "t" + string(rune('a'+i)),
			AgentTypeID: "at-1", PromptTemplate: "go", Enabled: enabled,
		}
		admissionDefaults(tr)
		if err := r.CreateTrigger(ctx, tr, nil); err != nil {
			t.Fatalf("CreateTrigger: %v", err)
		}
	}
	t.Cleanup(func() { _, _ = r.pool.Exec(ctx, `DELETE FROM triggers WHERE tenant_id = $1`, other) })
	if n, err := counter.Count(ctx, tenant); err != nil || n != 2 {
		t.Errorf("Count = %d, %v, want 2: a disabled trigger counts", n, err)
	}
	if n, err := counter.Count(ctx, other); err != nil || n != 0 {
		t.Errorf("Count of another tenant = %d, %v, want 0", n, err)
	}
}
