package inferencegw

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/runkora/kora/backend/cmd/inference-gateway/migrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Postgres integration tests for the inference usage repository. They run only
// when KORA_TEST_DB_URL points at a database with inference_usage migrated;
// otherwise they skip. Each test isolates itself under a random tenant.
//
//	KORA_TEST_DB_URL='postgres://kora:kora@localhost:5432/kora_test?sslmode=disable' \
//	  go test ./internal/inferencegw/ -run Postgres
func testUsageRepo(t *testing.T) (*PostgresInferenceUsageRepository, *pgxpool.Pool, string) {
	t.Helper()
	dsn := os.Getenv("KORA_TEST_DB_URL")
	if dsn == "" {
		t.Skip("set KORA_TEST_DB_URL to run inference usage Postgres integration tests")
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
		_, _ = pool.Exec(ctx, `DELETE FROM inference_usage WHERE tenant_id = $1`, tenant)
		pool.Close()
	})
	return NewPostgresInferenceUsageRepository(pool), pool, tenant
}

type usageRow struct {
	tenant, principalID, principalType string
	prompt, completion, total          int
	cost                               float64
	age                                time.Duration
}

// insertUsage writes rows the way pre-migration binaries did: agent_slug unset.
func insertUsage(t *testing.T, pool *pgxpool.Pool, rows ...usageRow) {
	t.Helper()
	for _, r := range rows {
		_, err := pool.Exec(context.Background(), `
			INSERT INTO inference_usage (id, tenant_id, principal_id, principal_type, model_id, status,
			    prompt_tokens, completion_tokens, total_tokens, estimated_cost_usd, created_at)
			VALUES ($1, $2, $3, $4, 'm', 'success', $5, $6, $7, $8, $9)`,
			uuid.NewString(), r.tenant, r.principalID, r.principalType,
			r.prompt, r.completion, r.total, r.cost, time.Now().Add(-r.age))
		if err != nil {
			t.Fatalf("insert usage: %v", err)
		}
	}
}

// runBackfill executes the UPDATE from the agent_slug migration, so the test
// exercises the shipped SQL rather than a copy of it.
func runBackfill(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	body, err := fs.ReadFile(migrations.FS, "20260929055417_add_inference_usage_agent_slug.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	for block := range strings.SplitSeq(string(body), "-- +goose StatementBegin") {
		stmt, _, _ := strings.Cut(block, "-- +goose StatementEnd")
		if strings.HasPrefix(strings.TrimSpace(stmt), "UPDATE") {
			if _, err := pool.Exec(context.Background(), stmt); err != nil {
				t.Fatalf("backfill: %v", err)
			}
			return
		}
	}
	t.Fatal("no UPDATE statement in the agent_slug migration")
}

func slugsByPrincipal(t *testing.T, pool *pgxpool.Pool, tenant string) map[string]*string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT principal_type || ' ' || principal_id, agent_slug FROM inference_usage WHERE tenant_id = $1`, tenant)
	if err != nil {
		t.Fatalf("query slugs: %v", err)
	}
	defer rows.Close()
	out := map[string]*string{}
	for rows.Next() {
		var key string
		var slug *string
		if err := rows.Scan(&key, &slug); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out[key] = slug
	}
	return out
}

const testNS = "spiffe://runkora.test/tenant/kora-tenant-example/agent/"

func TestPostgres_AgentSlugBackfill(t *testing.T) {
	_, pool, tenant := testUsageRepo(t)
	insertUsage(t, pool,
		usageRow{tenant, testNS + "probe", "AGENT", 1, 0, 1, 0, time.Hour},
		usageRow{tenant, testNS + "token-probe", "AGENT", 1, 0, 1, 0, time.Hour},
		usageRow{tenant, testNS + "probe/sandbox/run-1", "AGENT", 1, 0, 1, 0, time.Hour},
		usageRow{tenant, "spiffe://runkora.test/tenant/kora-tenant-example/service/probe", "SERVICE", 1, 0, 1, 0, time.Hour},
		usageRow{tenant, testNS + "probe", "SERVICE", 1, 0, 1, 0, time.Hour},
		usageRow{tenant, "CgNkZXYSCmxvY2FsLWxkYXA", "HUMAN", 1, 0, 1, 0, time.Hour},
	)
	runBackfill(t, pool)

	want := map[string]string{
		"AGENT " + testNS + "probe":                                              "probe",
		"AGENT " + testNS + "token-probe":                                        "token-probe",
		"AGENT " + testNS + "probe/sandbox/run-1":                                "probe",
		"SERVICE spiffe://runkora.test/tenant/kora-tenant-example/service/probe": "",
		"SERVICE " + testNS + "probe":                                            "",
		"HUMAN CgNkZXYSCmxvY2FsLWxkYXA":                                          "",
	}
	got := slugsByPrincipal(t, pool, tenant)
	for key, w := range want {
		g, ok := got[key]
		if !ok {
			t.Errorf("row %q missing", key)
			continue
		}
		if (w == "" && g != nil) || (w != "" && (g == nil || *g != w)) {
			t.Errorf("agent_slug for %q = %v, want %q", key, g, w)
		}
	}
}

func TestPostgres_WriteUsageRecordsAgentSlug(t *testing.T) {
	repo, pool, tenant := testUsageRepo(t)
	svc := &Service{usage: repo, logger: logging.NewLoggerWithOutput(io.Discard)}

	for _, p := range []struct{ id, typ string }{
		{testNS + "token-probe/sandbox/run-9", "AGENT"},
		{"CgNkZXYSCmxvY2FsLWxkYXA", "HUMAN"},
	} {
		rec := InferenceUsageRecord{
			ID: uuid.NewString(), TenantID: tenant, PrincipalID: p.id, PrincipalType: p.typ,
			APIDialect: "openai", ModelID: "m", Status: "success", CreatedAt: time.Now(),
		}
		if err := svc.writeUsage(context.Background(), rec); err != nil {
			t.Fatalf("writeUsage: %v", err)
		}
	}

	got := slugsByPrincipal(t, pool, tenant)
	if g := got["AGENT "+testNS+"token-probe/sandbox/run-9"]; g == nil || *g != "token-probe" {
		t.Errorf("agent row agent_slug = %v, want token-probe", g)
	}
	if g := got["HUMAN CgNkZXYSCmxvY2FsLWxkYXA"]; g != nil {
		t.Errorf("human row agent_slug = %q, want NULL", *g)
	}
}

// The run's principal is the one its latest usage row charged, delegator included.
func TestPostgres_GetRunPrincipal(t *testing.T) {
	repo, pool, tenant := testUsageRepo(t)
	ctx := context.Background()
	runID := uuid.NewString()
	for _, r := range []struct {
		principal, delegator string
		age                  time.Duration
	}{
		{"spiffe://runkora.test/tenant/t/agent/old", "", time.Hour},
		{"spiffe://runkora.test/tenant/t/agent/coder", "user-1", time.Minute},
	} {
		_, err := pool.Exec(ctx, `
			INSERT INTO inference_usage (id, tenant_id, principal_id, principal_type, model_id, status, run_id, delegator_id, created_at)
			VALUES ($1, $2, $3, 'AGENT', 'm', 'budget_exceeded', $4, NULLIF($5, ''), $6)`,
			uuid.NewString(), tenant, r.principal, runID, r.delegator, time.Now().Add(-r.age))
		if err != nil {
			t.Fatalf("insert usage: %v", err)
		}
	}
	got, err := repo.GetRunPrincipal(ctx, tenant, runID)
	want := RunPrincipal{PrincipalID: "spiffe://runkora.test/tenant/t/agent/coder", PrincipalType: "AGENT", DelegatorID: "user-1"}
	if err != nil || got != want {
		t.Errorf("GetRunPrincipal = %+v, %v; want %+v", got, err, want)
	}
	if _, err := repo.GetRunPrincipal(ctx, tenant, uuid.NewString()); !errors.Is(err, ErrUsageRecordNotFound) {
		t.Errorf("GetRunPrincipal(no usage) = %v, want ErrUsageRecordNotFound", err)
	}
	if _, err := repo.GetRunPrincipal(ctx, "other-"+tenant, runID); !errors.Is(err, ErrUsageRecordNotFound) {
		t.Errorf("GetRunPrincipal(other tenant) = %v, want ErrUsageRecordNotFound", err)
	}
}

// A person's name is their display name. Without one it reads empty, never the email.
func TestPostgres_GetPersonName(t *testing.T) {
	repo, pool, tenant := testUsageRepo(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM user_profiles WHERE tenant_id = $1`, tenant) })
	if _, err := pool.Exec(ctx, `INSERT INTO user_profiles (id, tenant_id, email, display_name) VALUES ('u-named', $1, 'named@example.com', 'Named Person'), ('u-email', $1, 'email@example.com', '')`, tenant); err != nil {
		t.Fatalf("insert profiles: %v", err)
	}
	for id, want := range map[string]string{"u-named": "Named Person", "u-email": "", "u-none": ""} {
		if got, err := repo.GetPersonName(ctx, tenant, id); err != nil || got != want {
			t.Errorf("GetPersonName(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
}

// The started-by read sums the usage of a person's trigger-started runs and
// names them by display name, an email included but never the subject identity
// fills an unnamed profile with. It leaves out runs with no matched person, runs
// of a delegated agent, usage before the window and every other tenant. The
// person is charged nothing: the usage rows keep the agent as their principal.
func TestPostgres_ListStartedByUsage(t *testing.T) {
	repo, pool, tenant := testUsageRepo(t)
	ctx := context.Background()
	other := "other-" + tenant
	tenants := []string{tenant, other}
	t.Cleanup(func() {
		for _, table := range []string{"inference_usage", "runs", "agent_types", "user_profiles"} {
			_, _ = pool.Exec(ctx, `DELETE FROM `+table+` WHERE tenant_id = ANY($1)`, tenants)
		}
	})
	agent := "spiffe://runkora.test/tenant/t/agent/coder"
	auto, delegated := uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO agent_types (id, tenant_id, name, slug, identity_mode) VALUES
		($1, $3, 'Coder', 'coder-' || $1, 'autonomous'), ($2, $3, 'Helper', 'helper-' || $2, 'delegated')`, auto, delegated, tenant); err != nil {
		t.Fatalf("insert agent types: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_profiles (id, tenant_id, email, display_name) VALUES
		('dana', $1, 'dana.lee@example.org', 'Dana Lee'), ('kim', $1, 'kim.wells@example.org', 'kim.wells@example.org'),
		('sam', $1, '', 'sam'), ('dana', $2, 'dana@example.org', 'Dana Elsewhere')`,
		tenant, other); err != nil {
		t.Fatalf("insert profiles: %v", err)
	}
	// run seeds a run started by person's event with requests usage rows of 100 tokens and $0.50 each.
	run := func(runTenant, agentType, person string, requests int, age time.Duration) {
		t.Helper()
		id := uuid.NewString()
		if _, err := pool.Exec(ctx, `INSERT INTO runs (id, tenant_id, agent_type_id, created_by, started_by_user_id)
			VALUES ($1, $2, $3, 'trigger-source:src-1', NULLIF($4, ''))`, id, runTenant, agentType, person); err != nil {
			t.Fatalf("insert run: %v", err)
		}
		for range requests {
			if _, err := pool.Exec(ctx, `
				INSERT INTO inference_usage (id, tenant_id, principal_id, principal_type, model_id, status, run_id, total_tokens, estimated_cost_usd, created_at)
				VALUES ($1, $2, $3, 'AGENT', 'm', 'success', $4, 100, 0.5, $5)`,
				uuid.NewString(), runTenant, agent, id, time.Now().Add(-age)); err != nil {
				t.Fatalf("insert usage: %v", err)
			}
		}
	}
	run(tenant, auto, "dana", 2, time.Hour)
	run(tenant, auto, "dana", 1, 2*time.Hour)
	run(tenant, auto, "kim", 1, time.Hour)
	run(tenant, auto, "sam", 1, time.Hour)
	run(tenant, auto, "", 4, time.Hour)            // an unmatched sender
	run(tenant, delegated, "dana", 8, time.Hour)   // a delegated agent's run
	run(tenant, auto, "dana", 16, 40*24*time.Hour) // before the window
	run(tenant, auto, "dana", 0, time.Hour)        // no usage
	run(other, auto, "dana", 32, time.Hour)        // another tenant's usage

	got, err := repo.ListStartedByUsage(ctx, tenant, time.Now().AddDate(0, 0, -30))
	if err != nil {
		t.Fatalf("ListStartedByUsage: %v", err)
	}
	want := []StartedByUsage{
		{UserID: "dana", DisplayName: "Dana Lee", RunCount: 2, RequestCount: 3, TotalTokens: 300, EstimatedCostUSD: 1.5},
		{UserID: "kim", DisplayName: "kim.wells@example.org", RunCount: 1, RequestCount: 1, TotalTokens: 100, EstimatedCostUSD: 0.5},
		{UserID: "sam", DisplayName: "", RunCount: 1, RequestCount: 1, TotalTokens: 100, EstimatedCostUSD: 0.5},
	}
	if !slices.Equal(got, want) {
		t.Errorf("started-by usage = %+v, want %+v", got, want)
	}
	if elsewhere, err := repo.ListStartedByUsage(ctx, "nobody-"+tenant, time.Now().AddDate(0, 0, -30)); err != nil || len(elsewhere) != 0 {
		t.Errorf("another tenant reads %+v, %v", elsewhere, err)
	}

	// D4 and D14: the match charges nobody. Dana's spend is zero and the agent's is everything in the tenant.
	since := time.Now().AddDate(0, 0, -30)
	if spend, err := repo.GetSpendSince(ctx, tenant, "dana", since); err != nil || spend != 0 {
		t.Errorf("the matched person's spend = %v, %v; want 0", spend, err)
	}
	if spend, err := repo.GetSpendSince(ctx, tenant, agent, since); err != nil || spend != 8.5 {
		t.Errorf("the agent's spend = %v, %v; want 8.5", spend, err)
	}
}
