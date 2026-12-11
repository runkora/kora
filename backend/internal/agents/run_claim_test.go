package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The partial index idx_runs_tenant_live serves the claim's count only while its predicate lists the states
// liveRunSQLList builds. A change to the live states in Go must change the migration that creates the index.
func TestLiveRunStatesMatchTenantLiveIndex(t *testing.T) {
	files, err := filepath.Glob("../../cmd/kora-agents/migrations/*_tenant_claim_state.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("tenant_claim_state migration = %v, %v; want exactly one", files, err)
	}
	body, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	want := "ON runs (tenant_id) WHERE state IN (" + liveRunSQLList() + ");"
	if !strings.Contains(string(body), want) {
		t.Errorf("migration does not contain the index predicate %q", want)
	}
}
