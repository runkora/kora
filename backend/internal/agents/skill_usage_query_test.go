package agents

import (
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSkillUsageQuery(t *testing.T) {
	now := time.Date(2026, 12, 14, 14, 5, 0, 0, time.UTC)
	for _, raw := range []string{"", "marketplace=x", "bundle=bad!", "bundle=a&marketplace=x&path=b", "marketplace=x&path=../a", "bundle=a&bundle=b", "bundle=a&period=12h", "bundle=a&calls=unknown", "bundle=a&sort=unknown", "bundle=a&dir=invalid", "bundle=a&page=-1", "bundle=a&q=%00"} {
		v, _ := url.ParseQuery(raw)
		if _, err := parseSkillUsage(v, now); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, tc := range []struct {
		period  string
		buckets int
	}{{"24h", 24}, {"7d", 7}, {"30d", 30}, {"90d", 90}} {
		q, err := parseSkillUsage(url.Values{"bundle": {"a"}, "period": {tc.period}, "agent": {"a", "b"}}, now)
		if err != nil || len(q.Agents) != 2 || q.Start != now.Truncate(q.Bucket).Add(-time.Duration(tc.buckets-1)*q.Bucket) {
			t.Errorf("period %s: %+v, %v", tc.period, q, err)
		}
	}
}

func TestPostgres_SkillUsage(t *testing.T) {
	r, tenant := testRunRepo(t)
	ctx := t.Context()
	// Run the query over one visible cohort and several rows the caller cannot see.
	auto := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	del := seedRunAgentType(t, r, tenant, IdentityModeDelegated)
	hidden := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	now := time.Now().UTC()
	scope := RunScope{AgentTypeIDs: []string{auto.ID, del.ID}, Vis: RunVisibility{Subject: "alice"}}
	seed := func(agent, starter string, age time.Duration, calls int) string {
		t.Helper()
		id := uuid.NewString()
		if _, _, err := r.CreateRun(ctx, Run{ID: id, TenantID: tenant, AgentTypeID: agent, CreatedBy: starter}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.pool.Exec(ctx, "UPDATE runs SET started_at=$2 WHERE id=$1", id, now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.pool.Exec(ctx, `INSERT INTO run_skill_attachments
   (run_id,bundle_slug,bundle_name,marketplace,path,name,commit_sha,delivered)
   VALUES ($1,'product','Product','market','skills/a','alpha','rev',true),
          ($1,'other','Other','market','skills/a','alpha','rev',true),
          ($1,'product','Product','market','skills/b','beta','',false)`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := r.pool.Exec(ctx, `INSERT INTO run_skill_invocations
   (run_id,parent_tool_use_id,tool_use_id,marketplace,path,created_at,harness,kind,sequence_no)
   SELECT $1,'',n::text,'market','skills/a',$2,'claude-code','native',n FROM generate_series(1,$3::int) n`, id, now.Add(-age), calls); err != nil {
			t.Fatal(err)
		}
		return id
	}
	for i := 1; i <= 10; i++ {
		seed(auto.ID, "alice", time.Duration(i)*time.Minute, 1)
	}
	repeated := seed(del.ID, "alice", time.Hour, 3)
	seed(auto.ID, "alice", 2*time.Hour, 0)
	seed(del.ID, "bob", time.Hour, 7)
	seed(hidden.ID, "bob", time.Hour, 8)
	seed(auto.ID, "alice", 31*24*time.Hour, 9)
	deleted := seed(auto.ID, "alice", time.Hour, 6)
	if _, err := r.pool.Exec(ctx, "UPDATE runs SET deleted_at=now() WHERE id=$1", deleted); err != nil {
		t.Fatal(err)
	}
	read := func(raw string) SkillUsage {
		t.Helper()
		v, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		q, err := parseSkillUsage(v, now)
		if err != nil {
			t.Fatal(err)
		}
		out, err := r.ReadSkillUsage(ctx, tenant, scope, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	hourly := read("bundle=product&period=24h")
	if len(hourly.Buckets) != 24 || hourly.Buckets[1].At-hourly.Buckets[0].At != time.Hour.Milliseconds() || hourly.Total.Attached != 12 {
		t.Fatalf("hourly usage %+v", hourly)
	}
	got := read("bundle=product")
	if got.Total.Attached != 12 || got.Total.Calls != 13 || got.Total.Used != 11 || got.Matches != 12 || len(got.Runs) != 8 || len(got.Skills) != 2 || len(got.Agents) != 2 || got.Single != 10 || got.Repeats != 1 || len(got.Buckets) != 30 {
		t.Fatalf("bundle %+v", got)
	}
	var attached, used int64
	for _, b := range got.Buckets {
		attached += b.Attached
		used += b.Used
	}
	if attached != 12 || used != 11 {
		t.Fatalf("buckets %d %d", attached, used)
	}
	filtered := read("bundle=product&skill=market/skills/a&calls=multiple&agent=" + del.ID)
	if filtered.Matches != 1 || filtered.Runs[0].ID != repeated || filtered.Total.Calls != 13 || filtered.Runs[0].Skills[0].Count != 3 {
		t.Fatalf("filtered %+v", filtered)
	}
	ordered := read("bundle=product&sort=calls&dir=desc")
	if ordered.Runs[0].ID != repeated || ordered.Runs[0].Calls != 3 {
		t.Fatal("sort limited to first page")
	}
	last := read("bundle=product&sort=calls&dir=desc&page=1")
	if len(last.Runs) != 4 || last.Runs[3].Calls != 0 {
		t.Fatal("unexpected second page")
	}
	skill := read("marketplace=market&path=skills/a&in_bundle=other&calls=repeated")
	if skill.Total.Calls != 13 || skill.Total.Attached != 12 || len(skill.Bundles) != 2 || skill.Matches != 1 || len(skill.Runs[0].Bundles) != 2 || skill.Runs[0].Commit != "rev" {
		t.Fatalf("shared skill %+v", skill)
	}
	if got := read("marketplace=market&path=skills/b&calls=undelivered"); got.Matches != 12 || got.Total.Used != 0 {
		t.Fatal("undelivered skill")
	}
	if got := read("bundle=product&q=" + repeated); got.Matches != 1 {
		t.Fatal("run search")
	}
	scope = RunScope{}
	if got := read("bundle=product"); got.Total.Attached != 0 || len(got.Agents)+len(got.Skills)+len(got.Runs) != 0 || got.Matches != 0 {
		t.Fatal("leaked rows outside scope")
	}
}
