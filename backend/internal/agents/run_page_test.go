package agents

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/usagewindow"
)

// pathAllowEvaluator allows only candidates whose resource path contains
// segment, so a test can permit one agent type's runs and deny the rest.
type pathAllowEvaluator struct {
	allowAllEvaluator
	segment string
}

func (e pathAllowEvaluator) Query(_ context.Context, in policy.QueryInput) ([]string, error) {
	out := make([]string, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		if slices.Contains(c.PathSegments, e.segment) {
			out = append(out, c.ID)
		}
	}
	return out, nil
}

// countingQueryEvaluator allows every candidate and records how they were batched.
type countingQueryEvaluator struct {
	allowAllEvaluator
	calls      int
	candidates int
}

func (c *countingQueryEvaluator) Query(_ context.Context, in policy.QueryInput) ([]string, error) {
	c.calls++
	c.candidates += len(in.Candidates)
	out := make([]string, 0, len(in.Candidates))
	for _, cand := range in.Candidates {
		out = append(out, cand.ID)
	}
	return out, nil
}

// seedRunsAcrossTypes seeds n runs for one tenant over typeCount agent types.
// Runs come in threes that share a created_at, so pages cross ties.
func seedRunsAcrossTypes(t *testing.T, repo *mockRepository, tenant string, n, typeCount int) {
	t.Helper()
	base := time.Now().UTC().Truncate(time.Microsecond)
	for i := range n {
		seedRun(t, repo, Run{
			ID:          fmt.Sprintf("run-%04d", i),
			TenantID:    tenant,
			AgentTypeID: fmt.Sprintf("at-%d", i%typeCount),
			State:       RunStateActive,
			CreatedAt:   base.Add(-time.Duration(i-i%3) * time.Second),
		})
	}
}

// walkRuns follows next cursors from the first page and returns every run in order.
func walkRuns(t *testing.T, ctx context.Context, svc *RunService, agentTypeIDs []string, p RunListQuery) (runs []Run, pages int) {
	t.Helper()
	for {
		page, err := svc.ListRuns(ctx, agentTypeIDs, p)
		if err != nil {
			t.Fatalf("ListRuns: %v", err)
		}
		pages++
		runs = append(runs, page.Runs...)
		if page.NextCursor == "" {
			return runs, pages
		}
		if len(page.Runs) != p.Limit {
			t.Fatalf("page %d holds %d runs and has a next cursor, want a full page of %d", pages, len(page.Runs), p.Limit)
		}
		if p.After, err = decodeRunCursor(page.NextCursor); err != nil {
			t.Fatalf("decode cursor: %v", err)
		}
		if pages > 100 {
			t.Fatal("pagination did not terminate")
		}
	}
}

func assertNewestFirstNoDuplicates(t *testing.T, runs []Run) {
	t.Helper()
	seen := map[string]bool{}
	for i, r := range runs {
		if seen[r.ID] {
			t.Fatalf("run %s appears twice", r.ID)
		}
		seen[r.ID] = true
		if i > 0 {
			prev := runs[i-1]
			if r.CreatedAt.After(prev.CreatedAt) || (r.CreatedAt.Equal(prev.CreatedAt) && r.ID > prev.ID) {
				t.Fatalf("run %s is out of (created_at, id) DESC order after %s", r.ID, prev.ID)
			}
		}
	}
}

func TestListRuns_PagesCoverEveryRunOnce(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	seedRunsAcrossTypes(t, repo, "t-1", 130, 3)

	runs, pages := walkRuns(t, withTenantCtx(context.Background(), "t-1"), svc.run, nil, RunListQuery{Limit: 50})
	if pages != 3 || len(runs) != 130 {
		t.Fatalf("got %d runs over %d pages, want 130 over 3", len(runs), pages)
	}
	assertNewestFirstNoDuplicates(t, runs)
}

// The read grant is part of the query, so a caller who may read one agent's
// runs gets full pages of them, not pages thinned after the limit.
func TestListRuns_GrantFilterKeepsPagesFull(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	seedRunsAcrossTypes(t, repo, "t-1", 90, 3)
	svc.run.authz = NewAuthz(&pathAllowEvaluator{segment: "stub-at-0"})
	ctx := withTenantCtx(context.Background(), "t-1")

	runs, _ := walkRuns(t, ctx, svc.run, nil, RunListQuery{Limit: 10})
	if len(runs) != 30 {
		t.Fatalf("got %d runs, want the 30 runs of at-0", len(runs))
	}
	for _, r := range runs {
		if r.AgentTypeID != "at-0" {
			t.Errorf("run %s of %s is outside the grant", r.ID, r.AgentTypeID)
		}
	}
	assertNewestFirstNoDuplicates(t, runs)

	page, err := svc.run.ListRuns(ctx, []string{"at-1"}, RunListQuery{Limit: 10})
	if err != nil || len(page.Runs) != 0 || page.NextCursor != "" {
		t.Errorf("an agent outside the grant gave %d runs, cursor %q, %v; want none", len(page.Runs), page.NextCursor, err)
	}
}

func TestListRuns_AgentTypeAndStateFilters(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	seedRunsAcrossTypes(t, repo, "t-1", 30, 3)
	repo.runs["run-0003"].State = RunStateFailed
	repo.runs["run-0004"].State = RunStateFailed
	repo.runs["run-0006"].State = RunStateFailed
	ctx := withTenantCtx(context.Background(), "t-1")

	runs, _ := walkRuns(t, ctx, svc.run, []string{"at-0"}, RunListQuery{States: []RunState{RunStateFailed}, Limit: 1})
	var ids []string
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	if !reflect.DeepEqual(ids, []string{"run-0003", "run-0006"}) {
		t.Errorf("failed runs of at-0 = %v, want [run-0003 run-0006]", ids)
	}
}

// One policy query per page, over the tenant's agent types rather than its runs.
func TestListRuns_OnePolicyQueryOverAgentTypes(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	seedRunsAcrossTypes(t, repo, "t-1", 400, 5)
	counting := &countingQueryEvaluator{}
	svc.run.authz = NewAuthz(counting)

	if _, err := svc.run.ListRuns(withTenantCtx(context.Background(), "t-1"), nil, RunListQuery{Limit: 200}); err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	if counting.calls != 1 || counting.candidates != 5 {
		t.Errorf("policy queries = %d over %d candidates, want 1 over the 5 agent types", counting.calls, counting.candidates)
	}
}

func TestRunCursor_RoundTrip(t *testing.T) {
	want := runCursor{CreatedAt: time.Date(2026, 10, 7, 9, 30, 0, 123456000, time.UTC), ID: "run|with|bars"}
	got, err := decodeRunCursor(want.encode())
	if err != nil || !got.CreatedAt.Equal(want.CreatedAt) || got.ID != want.ID {
		t.Errorf("decode(encode(%+v)) = %+v, %v", want, got, err)
	}
	if got, err := decodeRunCursor(""); got != nil || err != nil {
		t.Errorf("an empty cursor = %+v, %v; want the first page", got, err)
	}
	for _, raw := range []string{
		"not base64!",
		base64.RawURLEncoding.EncodeToString([]byte("no-separator")),
		base64.RawURLEncoding.EncodeToString([]byte("yesterday|run-1")),
		base64.RawURLEncoding.EncodeToString([]byte("2026-10-07T09:30:00Z|")),
	} {
		if _, err := decodeRunCursor(raw); !errors.Is(err, ErrInvalidRunCursor) {
			t.Errorf("decode(%q) err = %v, want ErrInvalidRunCursor", raw, err)
		}
	}
}

func TestParseRunStates(t *testing.T) {
	got, err := parseRunStates("pending, active")
	if err != nil || !reflect.DeepEqual(got, []RunState{RunStatePending, RunStateActive}) {
		t.Errorf("parse = %v, %v", got, err)
	}
	if _, err := parseRunStates("active,sleeping"); !errors.Is(err, ErrInvalidRunState) {
		t.Errorf("an unknown state gave %v, want ErrInvalidRunState", err)
	}
}

func TestParseRunFilters(t *testing.T) {
	q, err := url.ParseQuery("created_by=me&trigger_kind=webhook,none&trigger_kind=event&q=%20Review%20&agent_type_id=at-1&agent_type_id=&state=idle&started_by=trigger")
	if err != nil {
		t.Fatal(err)
	}
	p, ids, apiErr := parseRunFilters(q)
	if apiErr != nil {
		t.Fatalf("parse: %v", apiErr)
	}
	if !p.CreatedByMe || !slices.Equal(p.TriggerKinds, []string{"webhook", "none", "event"}) || p.Search != "Review" ||
		!slices.Equal(ids, []string{"at-1"}) || !slices.Equal(p.States, []RunState{RunStateIdle}) || !p.StartedByTrigger {
		t.Errorf("filters = %+v, agent types %v", p, ids)
	}
	for _, kind := range append(slices.Clone(triggerKinds), triggerKindNone) {
		if p, _, apiErr := parseRunFilters(url.Values{"trigger_kind": {kind}}); apiErr != nil || !slices.Equal(p.TriggerKinds, []string{kind}) {
			t.Errorf("trigger_kind=%s gave %v, %v", kind, p.TriggerKinds, apiErr)
		}
	}
	if p, _, apiErr := parseRunFilters(url.Values{"mine": {"true"}}); apiErr != nil || !p.Mine {
		t.Errorf("mine=true gave %v, %v", p.Mine, apiErr)
	}
	for _, user := range []string{"me", "usr-1"} {
		if p, _, apiErr := parseRunFilters(url.Values{"started_by_user": {user}}); apiErr != nil || p.StartedByUser != user {
			t.Errorf("started_by_user=%s gave %q, %v", user, p.StartedByUser, apiErr)
		}
	}
}

// A rejected filter is a 400 that names its field.
func TestHandleListRuns_BadFilterNamesItsField(t *testing.T) {
	c, _, _, _ := newTestController(t)
	for query, field := range map[string]string{
		"trigger_kind=cron":                  "trigger_kind",
		"trigger_kind=webhook&trigger_kind=": "trigger_kind",
		"state=sleeping":                     "state",
		"started_by=person":                  "started_by",
		"created_after=yesterday":            "created_after",
		"verdict=pass":                       "grader",
		"limit=0":                            "limit",
		"limit=-1":                           "limit",
		"limit=ten":                          "limit",
		"cursor=%21%21":                      "cursor",
		"created_by=user-1":                  "created_by",
		"mine=false":                         "mine",
		"started_by_user=" + strings.Repeat("x", 256): "started_by_user",
	} {
		w := getRequest(t, c.handleListRuns, query)
		var body struct {
			Details map[string]any `json:"details"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusBadRequest || body.Details["field"] != field {
			t.Errorf("%s gave %d naming %v, want 400 naming %s", query, w.Code, body.Details["field"], field)
		}
	}
}

// The new filters reach the repository inside the caller's scope, which they only narrow.
func TestListRuns_NewFiltersKeepTheScope(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, pathAllowEvaluator{segment: "agent-0"})
	for i := range 2 {
		seedAgentType(t, repo, AgentType{ID: fmt.Sprintf("at-%d", i), TenantID: "t-1", Slug: fmt.Sprintf("agent-%d", i)})
	}
	ctx := withTenantCtx(context.Background(), "t-1")
	if _, err := svc.run.ListRuns(ctx, nil, RunListQuery{CreatedByMe: true, TriggerKinds: []string{"none"}, Search: "review", Limit: 10}); err != nil {
		t.Fatal(err)
	}
	got := repo.lastRunList
	if !got.CreatedByMe || !slices.Equal(got.TriggerKinds, []string{"none"}) || got.Search != "review" {
		t.Errorf("repository got %+v, want the filters", got)
	}
	if !slices.Equal(got.Scope.AgentTypeIDs, []string{"at-0"}) || got.Limit != 11 {
		t.Errorf("scope %v, limit %d; want the granted agent and one row past the page", got.Scope.AgentTypeIDs, got.Limit)
	}
}

// ── GET /api/v1/runs ──────────────────────────────────────────────────────────

type listRunsBody struct {
	Runs       []Run   `json:"runs"`
	NextCursor *string `json:"next_cursor"`
	Limit      int     `json:"limit"`
}

func listRuns(t *testing.T, c *Controller, query string) (int, listRunsBody) {
	t.Helper()
	w := getRequest(t, c.handleListRuns, query)
	var body listRunsBody
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
	}
	return w.Code, body
}

func TestHandleListRuns_Limits(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedRunsAcrossTypes(t, repo, "t-1", 260, 2)
	for _, id := range []string{"run-0001", "run-0002", "run-0003"} {
		repo.runs[id].State = RunStateFailed
	}

	for _, tc := range []struct {
		name, query         string
		wantRuns, wantLimit int
		wantNext            bool
	}{
		{"absent takes the default", "", defaultRunsLimit, defaultRunsLimit, true},
		{"an explicit limit", "limit=7", 7, 7, true},
		{"the maximum", "limit=200", maxRunsLimit, maxRunsLimit, true},
		{"above the maximum is clamped", "limit=5000", maxRunsLimit, maxRunsLimit, true},
		{"the last page has a null cursor", "state=failed", 3, defaultRunsLimit, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := listRuns(t, c, tc.query)
			if code != http.StatusOK || len(body.Runs) != tc.wantRuns || body.Limit != tc.wantLimit || (body.NextCursor != nil) != tc.wantNext {
				t.Errorf("status %d, %d runs, limit %d, cursor %v; want 200, %d runs, limit %d, next cursor %v",
					code, len(body.Runs), body.Limit, body.NextCursor, tc.wantRuns, tc.wantLimit, tc.wantNext)
			}
		})
	}
}

func TestHandleListRuns_RepeatedStateKeysCombine(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedRunsAcrossTypes(t, repo, "t-1", 6, 1)
	repo.runs["run-0001"].State = RunStateFailed
	repo.runs["run-0002"].State = RunStatePending
	code, body := listRuns(t, c, "state=failed&state=pending")
	if code != http.StatusOK || len(body.Runs) != 2 {
		t.Errorf("status %d, %d runs; want 200 and the failed and pending runs", code, len(body.Runs))
	}
}

func TestHandleListRuns_StartedByAndAgentTypeFilters(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedRunsAcrossTypes(t, repo, "t-1", 9, 3)
	for _, id := range []string{"run-0000", "run-0001", "run-0004", "run-0005"} {
		repo.runs[id].StartedBy = &StartedByTrigger{TriggerID: "trig-1"}
	}
	repo.runs["run-0004"].State = RunStateIdle

	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"no filter lists every run", "", []string{"run-0000", "run-0001", "run-0002", "run-0003", "run-0004", "run-0005", "run-0006", "run-0007", "run-0008"}},
		{"started_by=trigger keeps trigger runs", "started_by=trigger", []string{"run-0000", "run-0001", "run-0004", "run-0005"}},
		{"one agent type", "agent_type_id=at-1", []string{"run-0001", "run-0004", "run-0007"}},
		{"repeated agent types combine", "agent_type_id=at-1&agent_type_id=at-2", []string{"run-0001", "run-0002", "run-0004", "run-0005", "run-0007", "run-0008"}},
		{"every filter together", "started_by=trigger&agent_type_id=at-1&agent_type_id=at-2&state=idle", []string{"run-0004"}},
		{"an unknown agent type matches nothing", "agent_type_id=at-9", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body := listRuns(t, c, tc.query)
			var got []string
			for _, r := range body.Runs {
				got = append(got, r.ID)
			}
			slices.Sort(got)
			if code != http.StatusOK || !slices.Equal(got, tc.want) {
				t.Errorf("status %d, runs %v; want 200 and %v", code, got, tc.want)
			}
		})
	}
}

func TestListRuns_AgentTypeFilterStaysInsideTheGrant(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, pathAllowEvaluator{segment: "agent-0"})
	for i := range 2 {
		seedAgentType(t, repo, AgentType{ID: fmt.Sprintf("at-%d", i), TenantID: "t-1", Slug: fmt.Sprintf("agent-%d", i)})
	}
	seedRunsAcrossTypes(t, repo, "t-1", 4, 2)

	page, err := svc.run.ListRuns(withTenantCtx(context.Background(), "t-1"), []string{"at-0", "at-1"}, RunListQuery{Limit: 10})
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	for _, r := range page.Runs {
		if r.AgentTypeID != "at-0" {
			t.Errorf("run %s of %s listed; only at-0 is readable", r.ID, r.AgentTypeID)
		}
	}
	if len(page.Runs) != 2 {
		t.Errorf("%d runs, want the 2 runs of at-0", len(page.Runs))
	}
}

// ── Tenant run stats ──────────────────────────────────────────────────────────

func TestTenantRunStats_ScopeIsReadableAgentsUnderVisibility(t *testing.T) {
	f, repo, _, _ := newTestServiceWithEval(t, auditorEval)
	seedAgentType(t, repo, AgentType{ID: "at-auto", TenantID: "t1", Slug: "helper"})
	seedDelegatedAgentType(t, repo, "at-del", "t1", "reviewer")
	seedAgentType(t, repo, AgentType{ID: "at-other", TenantID: "t2", Slug: "elsewhere"})
	repo.statsResult = RunStats{Total: 4}

	got, err := f.run.TenantRunStats(withRunCallerCtx(context.Background(), "t1", "alice"), usagewindow.Period7d, time.Now())
	if err != nil || got.Total != 4 {
		t.Fatalf("stats %+v, %v; want the repository result", got, err)
	}
	slices.Sort(repo.statsScope.AgentTypeIDs)
	want := RunScope{AgentTypeIDs: []string{"at-auto", "at-del"}, Vis: RunVisibility{Subject: "alice"}, Own: true}
	if !reflect.DeepEqual(repo.statsScope, want) {
		t.Errorf("scope = %+v, want %+v", repo.statsScope, want)
	}
}

func TestHandleTenantRunStats(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		listErr    error
		want       int
	}{
		{"a bad period", "/api/v1/runs/stats?period=1y", nil, http.StatusBadRequest},
		{"the default period", "/api/v1/runs/stats", nil, http.StatusOK},
		{"an agent type lookup failure", "/api/v1/runs/stats?period=24h", errors.New("connection reset"), http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, repo, _, _ := newTestControllerWithEval(t, auditorEval)
			repo.listAgentTypesErr = tc.listErr
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req = req.WithContext(withRunCallerCtx(req.Context(), "t1", "alice"))
			w := httptest.NewRecorder()
			c.handleTenantRunStats(w, req)
			if w.Code != tc.want {
				t.Errorf("status = %d, want %d (body: %s)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func TestListRuns_TimeWindowPages(t *testing.T) {
	svc, repo, _, _ := newTestService(t)
	seedRunsAcrossTypes(t, repo, "t-1", 130, 3)
	ctx := withTenantCtx(context.Background(), "t-1")
	all, _ := walkRuns(t, ctx, svc.run, nil, RunListQuery{Limit: 200})

	after, before := all[100].CreatedAt, all[20].CreatedAt
	var want []string
	for _, r := range all {
		if !r.CreatedAt.Before(after) && r.CreatedAt.Before(before) {
			want = append(want, r.ID)
		}
	}
	if len(want) == 0 || len(want) == len(all) {
		t.Fatalf("window holds %d of %d runs, want a strict subset", len(want), len(all))
	}

	got, pages := walkRuns(t, ctx, svc.run, nil, RunListQuery{CreatedAfter: after, CreatedBefore: before, Limit: 7})
	if pages < 2 {
		t.Errorf("window fit on %d page, want it to span pages", pages)
	}
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("window runs = %v, want %v", ids, want)
	}

	onlyAfter, _ := walkRuns(t, ctx, svc.run, nil, RunListQuery{CreatedAfter: after, Limit: 50})
	for _, r := range onlyAfter {
		if r.CreatedAt.Before(after) {
			t.Errorf("run %s created before created_after", r.ID)
		}
	}
	onlyBefore, _ := walkRuns(t, ctx, svc.run, nil, RunListQuery{CreatedBefore: before, Limit: 50})
	for _, r := range onlyBefore {
		if !r.CreatedAt.Before(before) {
			t.Errorf("run %s not before created_before", r.ID)
		}
	}
}

func TestHandleListRuns_TimeWindow(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedRunsAcrossTypes(t, repo, "t-1", 30, 1)

	_, all := listRuns(t, c, "tenant_id=t-1&limit=200")
	cut := all.Runs[10].CreatedAt.UTC().Format(time.RFC3339Nano)
	code, got := listRuns(t, c, "tenant_id=t-1&created_after="+url.QueryEscape(cut))
	if code != http.StatusOK || len(got.Runs) == 0 || len(got.Runs) >= len(all.Runs) {
		t.Errorf("created_after: status %d with %d of %d runs", code, len(got.Runs), len(all.Runs))
	}

	for _, q := range []string{"created_after=yesterday", "created_before=2026-13-01T00:00:00Z"} {
		if code, _ := listRuns(t, c, "tenant_id=t-1&"+q); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, code)
		}
	}
}

// matchesRun in memory, for the filters the Postgres agreement test covers only when it runs.
func TestMatchesRun_Filters(t *testing.T) {
	at := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	summary := "Fix the Login bug"
	alice := Run{CreatedBy: "alice", CreatedByName: "Alice Liddell", AgentName: "Deploy Bot", Summary: &summary, CreatedAt: at}
	hook := Run{CreatedBy: "trigger:t1", CreatedAt: at, StartedBy: &StartedByTrigger{TriggerID: "t1", TriggerName: "Nightly hook", TriggerKind: "webhook"}}
	legacy := Run{CreatedBy: "trigger:t2", CreatedAt: at, StartedBy: &StartedByTrigger{TriggerID: "t2", TriggerName: "Old hook"}}
	asAlice := RunScope{Vis: RunVisibility{Subject: "alice"}}
	sent := func(userID, match string) Run {
		return Run{CreatedBy: "trigger-source:s1", CreatedAt: at, StartedBy: &StartedByTrigger{
			TriggerID: "t1", Sender: &RunSender{ExternalID: "583231", UserID: userID, Match: match},
		}}
	}
	for _, tt := range []struct {
		name string
		q    RunListQuery
		run  Run
		want bool
	}{
		{"mine, a run the caller created", RunListQuery{Scope: asAlice, Mine: true}, alice, true},
		{"mine, the caller's event", RunListQuery{Scope: asAlice, Mine: true}, sent("alice", "link"), true},
		{"mine, another person's event", RunListQuery{Scope: asAlice, Mine: true}, sent("bob", "email"), false},
		{"mine, another's run", RunListQuery{Scope: asAlice, Mine: true}, hook, false},
		{"mine, no subject", RunListQuery{Mine: true}, sent("", "none"), false},
		{"started_by_user=me, the caller's event", RunListQuery{Scope: asAlice, StartedByUser: "me"}, sent("alice", "link"), true},
		{"started_by_user=me, another person's event", RunListQuery{Scope: asAlice, StartedByUser: "me"}, sent("bob", "email"), false},
		{"started_by_user=me, a run the caller created", RunListQuery{Scope: asAlice, StartedByUser: "me"}, alice, false},
		{"started_by_user=me, no subject", RunListQuery{StartedByUser: "me"}, sent("", "none"), false},
		{"started_by_user=id", RunListQuery{Scope: asAlice, StartedByUser: "bob"}, sent("bob", "link"), true},
		{"started_by_user=id, no sender", RunListQuery{StartedByUser: "bob"}, hook, false},
		{"created_by=me, own run", RunListQuery{Scope: asAlice, CreatedByMe: true}, alice, true},
		{"created_by=me, another's run", RunListQuery{Scope: asAlice, CreatedByMe: true}, hook, false},
		{"created_by=me, no subject", RunListQuery{CreatedByMe: true}, Run{CreatedAt: at}, false},
		{"trigger_kind=webhook", RunListQuery{TriggerKinds: []string{"webhook"}}, hook, true},
		{"trigger_kind=webhook, person's run", RunListQuery{TriggerKinds: []string{"webhook"}}, alice, false},
		{"trigger_kind=none, person's run", RunListQuery{TriggerKinds: []string{triggerKindNone}}, alice, true},
		{"trigger_kind=none, trigger run", RunListQuery{TriggerKinds: []string{triggerKindNone}}, hook, false},
		{"trigger_kind with no recorded kind", RunListQuery{TriggerKinds: []string{"webhook", "scheduled"}}, legacy, false},
		{"q in the summary, any case", RunListQuery{Search: "login"}, alice, true},
		{"q in the agent name", RunListQuery{Search: "deploy"}, alice, true},
		{"q in the starter's name", RunListQuery{Search: "LIDDELL"}, alice, true},
		{"q in the trigger name", RunListQuery{Search: "nightly"}, hook, true},
		{"q nowhere", RunListQuery{Search: "nightly"}, alice, false},
		{"created_after, at the bound", RunListQuery{CreatedAfter: at}, alice, true},
		{"created_after, before it", RunListQuery{CreatedAfter: at.Add(time.Second)}, alice, false},
		{"created_before, at the bound", RunListQuery{CreatedBefore: at}, alice, false},
		{"created_before, after it", RunListQuery{CreatedBefore: at.Add(time.Second)}, alice, true},
		{"terminated run", RunListQuery{}, Run{CreatedAt: at, DeletedAt: &at}, false},
	} {
		if got := tt.q.matchesRun(&tt.run); got != tt.want {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestSkillUsage_ScopeIsReadableAgentsUnderVisibility(t *testing.T) {
	c, repo, _, _ := newTestControllerWithEval(t, auditorEval)
	seedAgentType(t, repo, AgentType{ID: "at-auto", TenantID: "t1", Slug: "helper"})
	seedDelegatedAgentType(t, repo, "at-del", "t1", "reviewer")
	seedAgentType(t, repo, AgentType{ID: "at-other", TenantID: "t2", Slug: "elsewhere"})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runs/skill-usage?bundle=product", nil)
	req = req.WithContext(withRunCallerCtx(req.Context(), "t1", "alice"))
	w := httptest.NewRecorder()
	c.handleSkillUsage(w, req)
	if w.Code != http.StatusOK || repo.usageTenant != "t1" {
		t.Fatalf("status %d, tenant %q", w.Code, repo.usageTenant)
	}
	slices.Sort(repo.usageScope.AgentTypeIDs)
	want := RunScope{AgentTypeIDs: []string{"at-auto", "at-del"}, Vis: RunVisibility{Subject: "alice"}, Own: true}
	if !reflect.DeepEqual(repo.usageScope, want) {
		t.Errorf("scope = %+v, want %+v", repo.usageScope, want)
	}
}

func TestHandleSkillUsage(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		readErr     error
		want        int
	}{
		{"missing subject", "period=24h", nil, http.StatusBadRequest},
		{"bad period", "bundle=product&period=1y", nil, http.StatusBadRequest},
		{"read failure", "bundle=product", errors.New("connection reset"), http.StatusInternalServerError},
		{"hourly", "bundle=product&period=24h", nil, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, repo, _, _ := newTestControllerWithEval(t, auditorEval)
			repo.usageReadErr = tc.readErr
			req := httptest.NewRequest(http.MethodGet, "/api/v1/runs/skill-usage?"+tc.query, nil)
			w := httptest.NewRecorder()
			c.handleSkillUsage(w, req.WithContext(withRunCallerCtx(req.Context(), "t1", "alice")))
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusBadRequest && repo.usageTenant != "" {
				t.Fatal("invalid request reached repository")
			}
		})
	}
}
