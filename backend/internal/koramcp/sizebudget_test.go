package koramcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
)

// Size-budget harness. See docs/adr/2026-12-02-mcp-response-cap-and-compact-defaults.md.
// A fake backend serves production-sized fixtures; each tool's default call must
// stay within its budget and below the response cap.

// sizeBudget is one tool's default call and the most bytes it may return.
type sizeBudget struct {
	tool   string
	args   map[string]any
	budget int
	// pending names the work-item that shapes this tool's default. Until then
	// the tool is held only to the cap, and it may reach it.
	pending string
}

var sizeBudgets = []sizeBudget{
	{tool: "agents.list", args: map[string]any{}, budget: 15_000},
	{tool: "agents.get", args: map[string]any{"agent_type_id": "at-1"}, budget: 15_000},
	{tool: "runs.list", args: map[string]any{}, budget: 15_000},
	{tool: "runs.get", args: map[string]any{"run_id": "run-1"}, budget: 5_000},
	{tool: "runs.events", args: map[string]any{"run_id": "run-1"}, budget: maxResponseBytes, pending: "FAC-169"},
}

func fixtureAgents(n int) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = map[string]any{
			"id": fmt.Sprintf("at-%d", i+1), "slug": fmt.Sprintf("agent-%d", i+1), "name": fmt.Sprintf("Agent %d", i+1),
			"description": "Does one job.", "state": "active", "can_run": true, "model_id": "anthropic/claude-sonnet-5-5",
			"system_prompt": strings.Repeat("You are a careful agent. ", 280), // ~7 KB
			"grant_scopes":  []string{"runs:read", "runs:write", "agents:read"},
		}
	}
	return out
}

func fixtureRun(i int) map[string]any {
	return map[string]any{
		"id": fmt.Sprintf("run-%d", i), "agent_type_id": "at-1", "agent_slug": "agent-1", "state": "completed",
		"created_at": "2026-12-02T08:00:00Z", "completed_at": "2026-12-02T08:05:00Z",
		"summary":      strings.Repeat("Did the work. ", 20),
		"usage":        map[string]any{"cost_usd": 0.42, "input_tokens": 12000, "output_tokens": 3400},
		"started_by":   map[string]any{"user_id": "u-1", "email": "dev@example.com"},
		"sources":      []any{map[string]any{"kind": "webhook", "ref": strings.Repeat("x", 300)}},
		"agent_config": map[string]any{"model_id": "anthropic/claude-sonnet-5-5", "system_prompt": strings.Repeat("p", 800)},
		"pod_name":     "agent-pod-0",
	}
}

func fixtureEvents(n int) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = map[string]any{
			"sequence_no": i + 1, "type": "tool_result",
			"payload": map[string]any{"content": strings.Repeat("r", 28_000)},
		}
	}
	return out
}

// sizeBudgetBackend serves the fixtures the budgeted tools read.
func sizeBudgetBackend(t *testing.T) *httptest.Server {
	t.Helper()
	runs := make([]map[string]any, 50)
	for i := range runs {
		runs[i] = fixtureRun(i + 1)
	}
	agents := fixtureAgents(23)
	events := fixtureEvents(200)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var v any
		switch p := r.URL.Path; {
		case p == "/api/v1/agent-types":
			v = map[string]any{"agent_types": agents, "next_cursor": nil}
		case strings.HasPrefix(p, "/api/v1/agent-types/"):
			v = agents[0]
		case p == "/api/v1/runs":
			v = fakeRunsPage(runs, r.URL.Query())
		case strings.HasSuffix(p, "/events"):
			v = map[string]any{"events": events, "next_seq": 200, "has_more": false}
		case strings.HasPrefix(p, "/api/v1/runs/"):
			v = fixtureRun(1)
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}))
}

// checkBudget reports why a response of size bytes breaks the budget, or "".
func checkBudget(b sizeBudget, size int) string {
	if size > b.budget {
		return fmt.Sprintf("%s default response is %d bytes, over its %d byte budget", b.tool, size, b.budget)
	}
	if b.pending == "" && size >= maxResponseBytes {
		return fmt.Sprintf("%s default response is %d bytes and reaches the %d byte cap", b.tool, size, maxResponseBytes)
	}
	return ""
}

func TestDefaultResponsesStayWithinSizeBudget(t *testing.T) {
	backend := sizeBudgetBackend(t)
	defer backend.Close()
	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	defer gw.Close()
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})

	for _, b := range sizeBudgets {
		t.Run(b.tool, func(t *testing.T) {
			resp := call("tools/call", map[string]any{"name": b.tool, "arguments": b.args})
			result, _ := resp["result"].(map[string]any)
			content := asSlice(result["content"])
			if len(content) == 0 {
				t.Fatalf("no content: %v", resp)
			}
			text, _ := content[0].(map[string]any)["text"].(string)
			size := len(text)
			if b.pending != "" {
				// Not yet shaped: only the cap protects the caller.
				if size > maxResponseBytes {
					t.Errorf("%s response is %d bytes, over the %d byte cap", b.tool, size, maxResponseBytes)
				}
				t.Logf("%s is %d bytes; default shaped by %s", b.tool, size, b.pending)
				return
			}
			if msg := checkBudget(b, size); msg != "" {
				t.Error(msg)
			}
		})
	}
}

func TestSizeBudgetCheckFailsOverBudget(t *testing.T) {
	b := sizeBudget{tool: "x.list", budget: 1000}
	if msg := checkBudget(b, 1000); msg != "" {
		t.Errorf("at budget should pass, got %q", msg)
	}
	if msg := checkBudget(b, 1001); msg == "" {
		t.Error("over budget should fail")
	}
	capped := sizeBudget{tool: "x.list", budget: 2 * maxResponseBytes}
	if msg := checkBudget(capped, maxResponseBytes); msg == "" {
		t.Error("a default reaching the cap should fail")
	}
	capped.pending = "FAC-1"
	if msg := checkBudget(capped, maxResponseBytes); msg != "" {
		t.Errorf("a pending tool may reach the cap, got %q", msg)
	}
}

func TestCapResponseCutsOnRuneBoundary(t *testing.T) {
	if got := capResponse("short"); got != "short" {
		t.Errorf("small body changed: %q", got)
	}
	// 3-byte runes, so a byte cut lands inside a rune for most limits.
	body := strings.Repeat("日", maxResponseBytes)
	got := capResponse(body)
	if len(got) > maxResponseBytes {
		t.Errorf("capped response is %d bytes, over %d", len(got), maxResponseBytes)
	}
	if !utf8.ValidString(got) {
		t.Error("capped response is not valid UTF-8")
	}
	i := strings.Index(got, "… [truncated:")
	if i < 0 {
		t.Fatalf("no marker in %q", got[len(got)-120:])
	}
	cut, marker := got[:i], got[i:]
	if strings.Trim(cut, "日") != "" {
		t.Error("marker text leaked into the cut text")
	}
	if !strings.HasPrefix(body, cut) {
		t.Error("cut text is not a prefix of the body")
	}
	if !strings.Contains(marker, fmt.Sprint(len(body))) || !strings.Contains(marker, "limit") || !strings.Contains(marker, "cursor") {
		t.Errorf("marker lacks size or advice: %q", marker)
	}
}

func TestJSONResultCapsOversizedBody(t *testing.T) {
	body := json.RawMessage(`{"x":"` + strings.Repeat("é", maxResponseBytes) + `"}`)
	res, err := jsonResult(body, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*sdk.TextContent).Text
	if len(text) > maxResponseBytes || !utf8.ValidString(text) || !strings.Contains(text, "[truncated: original") {
		t.Errorf("oversized body not capped on a rune boundary: %d bytes", len(text))
	}
	small := json.RawMessage(`{"ok":true}`)
	res, _ = jsonResult(small, nil)
	if got := res.Content[0].(*sdk.TextContent).Text; got != string(small) {
		t.Errorf("small body changed: %q", got)
	}
}

func TestTruncateString(t *testing.T) {
	if got := truncateString("hello", 10); got != "hello" {
		t.Errorf("got %q", got)
	}
	s := strings.Repeat("日", 10) // 30 bytes
	got := truncateString(s, 10) // 10 is mid-rune: keeps 3 runes
	if !strings.HasPrefix(got, "日日日…") || !utf8.ValidString(got) {
		t.Errorf("not cut on a rune boundary: %q", got)
	}
	if !strings.Contains(got, "original 30 bytes") {
		t.Errorf("marker lacks the original size: %q", got)
	}
	if got := truncateString("abc", 0); !strings.HasPrefix(got, "…") {
		t.Errorf("max 0 should keep nothing: %q", got)
	}
}

// agentToolText calls an agents tool against the size-budget backend and
// returns its text and whether it is an error result.
func agentToolText(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	backend := sizeBudgetBackend(t)
	t.Cleanup(backend.Close)
	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	t.Cleanup(gw.Close)
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	resp := call("tools/call", map[string]any{"name": tool, "arguments": args})
	result, _ := resp["result"].(map[string]any)
	content := asSlice(result["content"])
	if len(content) == 0 {
		t.Fatalf("no content: %v", resp)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	isErr, _ := result["isError"].(bool)
	return text, isErr
}

type agentListResult struct {
	AgentTypes []map[string]any `json:"agent_types"`
	NextCursor *string          `json:"next_cursor"`
}

func listAgentsVia(t *testing.T, args map[string]any) agentListResult {
	t.Helper()
	text, isErr := agentToolText(t, "agents.list", args)
	if isErr {
		t.Fatalf("agents.list failed: %s", text)
	}
	var r agentListResult
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return r
}

func TestAgentsListDefaultIsCompact(t *testing.T) {
	text, _ := agentToolText(t, "agents.list", map[string]any{})
	if len(text) >= 15_000 {
		t.Errorf("default list is %d bytes", len(text))
	}
	r := listAgentsVia(t, map[string]any{})
	if len(r.AgentTypes) != 23 || r.NextCursor != nil {
		t.Fatalf("got %d agents, cursor %v", len(r.AgentTypes), r.NextCursor)
	}
	a := r.AgentTypes[0]
	if _, ok := a["system_prompt"]; ok {
		t.Error("system_prompt in default list")
	}
	for _, k := range []string{"id", "slug", "name", "description", "state", "can_run", "model_id"} {
		if _, ok := a[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
}

func TestAgentsListFiltersAndPages(t *testing.T) {
	if r := listAgentsVia(t, map[string]any{"slug": "agent-7"}); len(r.AgentTypes) != 1 || r.AgentTypes[0]["id"] != "at-7" {
		t.Errorf("slug filter: %v", r.AgentTypes)
	}
	// "Agent 2" matches Agent 2 and Agent 20-23 by name; q is case-insensitive.
	if r := listAgentsVia(t, map[string]any{"q": "agent 2"}); len(r.AgentTypes) != 5 {
		t.Errorf("q filter returned %d", len(r.AgentTypes))
	}
	seen := map[any]bool{}
	args := map[string]any{"limit": 10}
	pages := 0
	for {
		r := listAgentsVia(t, args)
		pages++
		for _, a := range r.AgentTypes {
			seen[a["id"]] = true
		}
		if r.NextCursor == nil {
			break
		}
		args = map[string]any{"limit": 10, "cursor": *r.NextCursor}
	}
	if pages != 3 || len(seen) != 23 {
		t.Errorf("pages %d, distinct agents %d", pages, len(seen))
	}
	if text, isErr := agentToolText(t, "agents.list", map[string]any{"cursor": "!!"}); !isErr {
		t.Errorf("bad cursor accepted: %s", text)
	}
	if _, isErr := agentToolText(t, "agents.list", map[string]any{"include": "bogus"}); !isErr {
		t.Error("unknown include accepted")
	}
}

func TestAgentsListInclude(t *testing.T) {
	r := listAgentsVia(t, map[string]any{"slug": "agent-1", "include": "system_prompt"})
	if _, ok := r.AgentTypes[0]["system_prompt"]; !ok {
		t.Error("include=system_prompt did not return the prompt")
	}
	if _, ok := r.AgentTypes[0]["grant_scopes"]; ok {
		t.Error("grant_scopes returned without include")
	}
	r = listAgentsVia(t, map[string]any{"slug": "agent-1", "include": "all"})
	if _, ok := r.AgentTypes[0]["grant_scopes"]; !ok {
		t.Error("include=all did not return grant_scopes")
	}
}

func TestAgentsGetBySlugAndInclude(t *testing.T) {
	text, isErr := agentToolText(t, "agents.get", map[string]any{"slug": "agent-1"})
	if isErr || strings.Contains(text, "system_prompt") || !strings.Contains(text, `"at-1"`) {
		t.Errorf("get by slug: err=%v %.200s", isErr, text)
	}
	text, _ = agentToolText(t, "agents.get", map[string]any{"agent_type_id": "at-1", "include": "system_prompt"})
	if !strings.Contains(text, "system_prompt") {
		t.Error("include=system_prompt did not return the prompt")
	}
	if _, isErr := agentToolText(t, "agents.get", map[string]any{}); !isErr {
		t.Error("get with no id or slug should fail")
	}
	if _, isErr := agentToolText(t, "agents.get", map[string]any{"slug": "agent-1", "agent_type_id": "at-1"}); !isErr {
		t.Error("get with both id and slug should fail")
	}
}

func TestResolveActiveAgentSlug(t *testing.T) {
	var list string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(list))
	}))
	defer backend.Close()
	jc := korajson.NewClient(logging.NewLogger())
	resolve := func(slug string) (string, error) {
		return resolveActiveAgentSlug(context.Background(), jc, korajson.Caller{}, backend.URL, slug)
	}
	list = `{"agent_types":[{"id":"a","slug":"x","state":"active"},{"id":"b","slug":"x","state":"archived"},{"id":"c","slug":"y","state":"active"},{"id":"d","slug":"y","state":"active"}]}`
	if id, err := resolve("x"); err != nil || id != "a" {
		t.Errorf("x: %q %v", id, err)
	}
	if _, err := resolve("nope"); err == nil {
		t.Error("no match should error")
	}
	if _, err := resolve("y"); err == nil || !strings.Contains(err.Error(), "c, d") {
		t.Errorf("ambiguous slug: %v", err)
	}
}

func TestAgentsListIncludeStaysUnderCapAndPages(t *testing.T) {
	args := map[string]any{"include": "system_prompt"}
	seen := map[any]bool{}
	for pages := 0; pages < 30; pages++ {
		text, isErr := agentToolText(t, "agents.list", args)
		if isErr || len(text) >= maxResponseBytes {
			t.Fatalf("page %d: err=%v, %d bytes", pages, isErr, len(text))
		}
		var r agentListResult
		if err := json.Unmarshal([]byte(text), &r); err != nil {
			t.Fatalf("page %d is not valid JSON: %v", pages, err)
		}
		for _, a := range r.AgentTypes {
			seen[a["id"]] = true
		}
		if r.NextCursor == nil {
			if len(seen) != 23 {
				t.Errorf("saw %d agents, want 23", len(seen))
			}
			return
		}
		args = map[string]any{"include": "system_prompt", "cursor": *r.NextCursor}
	}
	t.Fatal("paging did not finish")
}

// fakeRunsPage honours the runs list limit, cursor (an offset) and agent_type_id.
func fakeRunsPage(runs []map[string]any, q url.Values) map[string]any {
	var matched []map[string]any
	for _, r := range runs {
		if id := q.Get("agent_type_id"); id == "" || r["agent_type_id"] == id {
			matched = append(matched, r)
		}
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	start, _ := strconv.Atoi(q.Get("cursor"))
	start = min(start, len(matched))
	end := min(start+limit, len(matched))
	var next any
	if end < len(matched) {
		next = strconv.Itoa(end)
	}
	return map[string]any{"runs": matched[start:end], "next_cursor": next}
}

type runListResult struct {
	Runs       []map[string]any `json:"runs"`
	NextCursor *string          `json:"next_cursor"`
}

func listRunsVia(t *testing.T, args map[string]any) runListResult {
	t.Helper()
	text, isErr := agentToolText(t, "runs.list", args)
	if isErr {
		t.Fatalf("runs.list failed: %s", text)
	}
	var r runListResult
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return r
}

func TestRunsListDefaultIsCompact(t *testing.T) {
	text, _ := agentToolText(t, "runs.list", map[string]any{})
	if len(text) >= 15_000 {
		t.Errorf("default list is %d bytes", len(text))
	}
	r := listRunsVia(t, map[string]any{})
	if len(r.Runs) != 20 || r.NextCursor == nil {
		t.Fatalf("got %d runs, cursor %v", len(r.Runs), r.NextCursor)
	}
	run := r.Runs[0]
	for _, k := range []string{"started_by", "sources", "agent_config", "pod_name"} {
		if _, ok := run[k]; ok {
			t.Errorf("%s in default run", k)
		}
	}
	for _, k := range []string{"id", "agent_type_id", "agent_slug", "state", "created_at", "completed_at", "summary"} {
		if _, ok := run[k]; !ok {
			t.Errorf("missing %s", k)
		}
	}
	usage, _ := run["usage"].(map[string]any)
	if len(usage) != 1 || usage["cost_usd"] != 0.42 {
		t.Errorf("usage = %v, want cost_usd only", usage)
	}
	if s, _ := run["summary"].(string); len(s) > runSummaryMax+60 {
		t.Errorf("summary not truncated: %d bytes", len(s))
	}
}

func TestRunsListIncludeFieldsAndPaging(t *testing.T) {
	r := listRunsVia(t, map[string]any{"limit": 2, "include": "started_by,usage"})
	run := r.Runs[0]
	if _, ok := run["started_by"]; !ok {
		t.Error("include started_by missing")
	}
	if usage, _ := run["usage"].(map[string]any); usage["input_tokens"] == nil {
		t.Errorf("include usage not full: %v", run["usage"])
	}
	if _, ok := run["pod_name"]; ok {
		t.Error("pod_name leaked")
	}
	if r := listRunsVia(t, map[string]any{"include": "all", "limit": 1}); r.Runs[0]["pod_name"] == nil || r.Runs[0]["agent_config"] == nil {
		t.Errorf("include all: %v", r.Runs[0])
	}

	f := listRunsVia(t, map[string]any{"fields": "id,state", "limit": 2})
	if len(f.Runs[0]) != 2 || f.Runs[0]["id"] != "run-1" || f.Runs[0]["state"] == nil {
		t.Errorf("fields: %v", f.Runs[0])
	}

	// The cursor from page one yields the next runs.
	if r.NextCursor == nil {
		t.Fatal("no next_cursor")
	}
	p2 := listRunsVia(t, map[string]any{"limit": 2, "cursor": *r.NextCursor})
	if len(p2.Runs) != 2 || p2.Runs[0]["id"] != "run-3" {
		t.Errorf("page 2: %v", p2.Runs)
	}
}

func TestRunsListAgentSlug(t *testing.T) {
	// Agent agent-1 is at-1, and every fixture run belongs to it.
	if r := listRunsVia(t, map[string]any{"agent_slug": "agent-1", "limit": 3}); len(r.Runs) != 3 {
		t.Errorf("agent-1: %d runs", len(r.Runs))
	}
	// agent-7 is at-7, which has no runs: the slug resolved and filtered.
	if r := listRunsVia(t, map[string]any{"agent_slug": "agent-7"}); len(r.Runs) != 0 {
		t.Errorf("agent-7: %d runs", len(r.Runs))
	}
	if text, isErr := agentToolText(t, "runs.list", map[string]any{"agent_slug": "nope"}); !isErr || !strings.Contains(text, "no active agent") {
		t.Errorf("unknown slug: %v %q", isErr, text)
	}
	if _, isErr := agentToolText(t, "runs.list", map[string]any{"agent_slug": "agent-1", "agent_type_id": "at-1"}); !isErr {
		t.Error("slug with agent_type_id accepted")
	}
}

func TestRunsGetCompactAndInclude(t *testing.T) {
	text, isErr := agentToolText(t, "runs.get", map[string]any{"run_id": "run-1"})
	if isErr || len(text) >= 5_000 {
		t.Fatalf("runs.get: %v, %d bytes", isErr, len(text))
	}
	var run map[string]any
	_ = json.Unmarshal([]byte(text), &run)
	if run["agent_config"] != nil || run["id"] != "run-1" {
		t.Errorf("default get: %v", run)
	}
	text, _ = agentToolText(t, "runs.get", map[string]any{"run_id": "run-1", "include": "agent_config"})
	run = nil
	_ = json.Unmarshal([]byte(text), &run)
	if run["agent_config"] == nil {
		t.Errorf("include agent_config missing: %v", run)
	}
}
