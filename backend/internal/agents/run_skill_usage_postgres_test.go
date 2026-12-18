package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

func skillResult(id, parent, name, harness, kind string, failed bool) RunEvent {
	return RunEvent{EventType: "tool_result", Payload: json.RawMessage(fmt.Sprintf(
		`{"tool_use_id":%q,"parent_tool_use_id":%q,"is_error":%t,"skill_load":{"name":%q,"harness":%q,"kind":%q}}`,
		id, parent, failed, name, harness, kind))}
}

func TestConfirmedSkillLoad(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event RunEvent
		want  bool
	}{
		{"claude", skillResult("1", "", "review", "claude-code", "native", false), true},
		{"child", skillResult("1", "agent", "review", "opencode", "native", false), true},
		{"codex read", skillResult("2", "", "review", "codex", "manifest_read", false), true},
		{"claude read", skillResult("2", "", "review", "claude-code", "manifest_read", false), true},
		{"opencode read", skillResult("2", "", "review", "opencode", "manifest_read", false), true},
		{"codex shell", skillResult("2", "", "review", "codex", "manifest_content", false), true},
		{"claude shell", skillResult("2", "", "review", "claude-code", "manifest_content", false), true},
		{"opencode shell", skillResult("2", "", "review", "opencode", "manifest_content", false), true},
		{"failed shell", skillResult("2", "", "review", "opencode", "manifest_content", true), false},
		{"unknown shell harness", skillResult("2", "", "review", "other", "manifest_content", false), false},
		{"unknown read harness", skillResult("2", "", "review", "other", "manifest_read", false), false},
		{"mention", skillResult("2", "", "review", "codex", "mention", false), false},
		{"failed", skillResult("3", "", "review", "claude-code", "native", true), false},
		{"wrong kind", skillResult("3", "", "review", "codex", "native", false), false},
		{"unknown harness", skillResult("3", "", "review", "other", "native", false), false},
		{"oversized id", skillResult(strings.Repeat("x", maxSkillCallIDBytes+1), "", "review", "opencode", "native", false), false},
		{"no id", skillResult("", "", "review", "opencode", "native", false), false},
		{"no name", skillResult("3", "", "", "claude-code", "native", false), false},
		{"ordinary result", RunEvent{EventType: "tool_result", Payload: json.RawMessage(`{"tool_use_id":"x","is_error":false,"content":"skill_load"}`)}, false},
		{"incomplete", RunEvent{EventType: "tool_result", Payload: json.RawMessage(`{"tool_use_id":"x","skill_load":{"name":"review","harness":"claude-code","kind":"native"}}`)}, false},
		{"request", RunEvent{EventType: "tool_use", Payload: skillResult("1", "", "review", "opencode", "native", false).Payload}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := confirmedSkillLoad(tc.event); (got != nil) != tc.want {
				t.Errorf("confirmedSkillLoad = %+v, want accepted %t", got, tc.want)
			}
		})
	}
}

func TestPostgres_RunSkillProjection(t *testing.T) {
	r, tenant := testRunRepo(t)
	at := seedRunAgentType(t, r, tenant, IdentityModeAutonomous)
	ctx := context.Background()
	id := uuid.NewString()
	if _, _, err := r.CreateRun(ctx, Run{ID: id, TenantID: tenant, AgentTypeID: at.ID}); err != nil {
		t.Fatal(err)
	}
	snapshot := json.RawMessage(`{
		"bundles":[
			{"slug":"a","name":"A","skills":[{"marketplace":"m","path":"one"},{"marketplace":"m","path":"two"},{"marketplace":"m","path":"failed"}]},
			{"slug":"b","name":"B","skills":[{"marketplace":"m","path":"one"}]},
			{"slug":"c","skills":[]}
		],
		"skills":[
			{"name":"review","marketplace":"m","path":"one","commit":"abc","bundles":["a","b"]},
			{"name":"test","marketplace":"m","path":"two","commit":"def","bundles":["a"]},
			{"name":"skipped","marketplace":"m","path":"failed","commit":"def","error":"too_large","bundles":["a"]}
		]}`)
	// A recorded snapshot from before tracking remains readable without a fabricated zero.
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET skills=$1 WHERE id=$2`, snapshot, id); err != nil {
		t.Fatal(err)
	}
	assertCount := func(want ...int) {
		t.Helper()
		raw, err := r.RunSkillsWithUsage(ctx, tenant, id)
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Skills []struct {
				Invocations *int `json:"invocations"`
			} `json:"skills"`
		}
		if err := json.Unmarshal(raw, &got); err != nil || len(got.Skills) != len(want) {
			t.Fatalf("skills = %s, %v", raw, err)
		}
		for i, skill := range got.Skills {
			if (want[i] < 0 && skill.Invocations != nil) || (want[i] >= 0 && (skill.Invocations == nil || *skill.Invocations != want[i])) {
				t.Fatalf("skills = %s, want %v (-1 absent)", raw, want)
			}
		}
	}
	assertCount(-1, -1, -1)
	if _, err := r.RunSkillsWithUsage(ctx, "other-"+tenant, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-tenant detail error = %v", err)
	}
	// The winning session replaces the first attempt. Empty and unavailable attachments remain indexed.
	if err := r.SetRunAgentConfig(ctx, id, "first", json.RawMessage(`{"bundles":[{"slug":"old","skills":[]}],"skills":null}`)); err != nil {
		t.Fatal(err)
	}
	var longPath strings.Builder
	for range 180 {
		longPath.WriteString(uuid.NewString())
	}
	unavailable := json.RawMessage(fmt.Sprintf(`{"bundles":[{"slug":"old","skills":[{"marketplace":"m","path":%q}]}]}`, longPath.String()))
	if err := r.SetRunAgentConfig(ctx, id, "long", unavailable); err != nil {
		t.Fatalf("long unavailable path blocked the run: %v", err)
	}
	if err := r.SetRunAgentConfig(ctx, id, "empty", nil); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM run_skill_attachments WHERE run_id=$1`, id).Scan(&left); err != nil || left != 0 {
		t.Fatalf("empty replacement kept %d attachments, %v", left, err)
	}
	if err := r.SetRunAgentConfig(ctx, id, "winner", snapshot); err != nil {
		t.Fatal(err)
	}
	var attachments, delivered, empty int
	if err := r.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE delivered), count(*) FILTER (WHERE bundle_slug='c' AND path='')
		FROM run_skill_attachments WHERE run_id=$1`, id).Scan(&attachments, &delivered, &empty); err != nil || attachments != 5 || delivered != 3 || empty != 1 {
		t.Fatalf("attachments = %d, delivered = %d, empty = %d, %v", attachments, delivered, empty, err)
	}
	assertCount(0, 0, -1)
	instant := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	appendResult := func(ctx context.Context, toolID, parent, name string) int64 {
		t.Helper()
		e := skillResult(toolID, parent, name, "claude-code", "native", false)
		e.RunID, e.CreatedAt = id, instant
		seq, err := r.AppendRunEvent(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	// Two different loaded skills with the same name cannot identify one revision.
	if _, err := r.pool.Exec(ctx, `UPDATE run_skill_attachments SET name='review' WHERE run_id=$1 AND path='two'`, id); err != nil {
		t.Fatal(err)
	}
	appendResult(ctx, "ambiguous", "", "review")
	assertCount(0, 0, -1)
	if err := r.SetRunAgentConfig(ctx, id, "winner", snapshot); err != nil {
		t.Fatal(err)
	}
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		appendResult(ctx, "rollback", "", "review")
		return ErrConflict
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	var persisted bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM run_events WHERE run_id=$1 AND payload->>'tool_use_id'='rollback')`, id).Scan(&persisted); err != nil || persisted {
		t.Fatalf("event persisted without the invocation: %t, %v", persisted, err)
	}
	assertCount(0, 0, -1)
	first := appendResult(ctx, "1", "", "review")
	appendResult(ctx, "1", "", "review")
	appendResult(ctx, "1", "child", "review")
	appendResult(ctx, "2", "", "review")
	appendResult(ctx, "3", "", "skipped")
	appendResult(ctx, "4", "", "unknown")
	assertCount(3, 0, -1)
	var count int
	var sequence int64
	var when time.Time
	if err := r.pool.QueryRow(ctx, `
		SELECT count(*), min(sequence_no), min(created_at) FROM run_skill_invocations
		WHERE run_id=$1 AND marketplace='m' AND path='one' AND harness='claude-code' AND kind='native'`, id).Scan(&count, &sequence, &when); err != nil || count != 3 || sequence != first || !when.Equal(instant) {
		t.Fatalf("attribution = %d %d %v, want 3 %d %v, %v", count, sequence, when, first, instant, err)
	}
	// Replaying a shell call must preserve its original evidence and count it once.
	shell := skillResult("5", "child", "test", "claude-code", "manifest_content", false)
	shell.RunID, shell.CreatedAt = id, instant
	for range 2 {
		if _, err := r.AppendRunEvent(ctx, shell); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.pool.QueryRow(ctx, `
		SELECT count(*) FROM run_skill_invocations
		WHERE run_id=$1 AND path='two' AND harness='claude-code' AND kind='manifest_content'
		  AND parent_tool_use_id='child' AND tool_use_id='5'`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("shell attribution = %d, want 1, %v", count, err)
	}
	if err := r.SetRunAgentConfig(ctx, id, "late", nil); err != nil {
		t.Fatal(err)
	}
	assertCount(3, 1, -1)
	if run, err := r.GetRun(ctx, id); err != nil || run.AgentConfig == nil || *run.AgentConfig != "winner" {
		t.Fatalf("winning config lost: %v", err)
	}
}
