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

// The partial index idx_runs_tenant_claimed serves the in-flight count only while its predicate is the one
// claimedPendingSQL builds into the claim and the reaper.
func TestClaimedPendingPredicateMatchesTenantClaimedIndex(t *testing.T) {
	files, err := filepath.Glob("../../cmd/kora-agents/migrations/*_add_runs_tenant_claimed_index.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("tenant claimed index migration = %v, %v; want exactly one", files, err)
	}
	body, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	want := "ON runs (tenant_id) WHERE " + claimedPendingSQL + ";"
	if !strings.Contains(string(body), want) {
		t.Errorf("migration does not contain the index predicate %q", want)
	}
}

// A claim costs strideUnit divided by the weight, a weight below 1 is read as 1, and the largest weight the
// registry allows loses less than 0.0001 percent of a stride to integer division.
func TestClaimStride(t *testing.T) {
	for _, tc := range []struct {
		weight int32
		want   int64
	}{
		{weight: -4, want: 1_000_000_000},
		{weight: 0, want: 1_000_000_000},
		{weight: 1, want: 1_000_000_000},
		{weight: 3, want: 333_333_333},
		{weight: 1000, want: 1_000_000},
	} {
		if got := claimStride(tc.weight); got != tc.want {
			t.Errorf("claimStride(%d) = %d, want %d", tc.weight, got, tc.want)
		}
	}
	for w := int32(1); w <= 1000; w++ {
		exact := float64(strideUnit) / float64(w)
		if lost := (exact - float64(claimStride(w))) / exact; lost >= 1e-6 {
			t.Fatalf("weight %d loses %g of a stride to truncation, want under 0.0001 percent", w, lost)
		}
	}
}
