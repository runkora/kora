package koramcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	{tool: "runs.list", args: map[string]any{}, budget: 15_000, pending: "FAC-168"},
	{tool: "runs.get", args: map[string]any{"run_id": "run-1"}, budget: 5_000},
	{tool: "skills.list", args: map[string]any{}, budget: 8_000},
	{tool: "skills.list", args: map[string]any{"limit": 100}, budget: maxResponseBytes - 5_000},
	{tool: "skills.get", args: map[string]any{"marketplace": "team-skills", "path": "skills/pdf"}, budget: 20_000},
	{tool: "skills.bundles.list", args: map[string]any{}, budget: 8_000},
	{tool: "runs.events", args: map[string]any{"run_id": "run-1"}, budget: maxResponseBytes - 1_000},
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

// fixtureSkillPage is a full default page (skills-service defaults to 10).
func fixtureSkillPage(n int) map[string]any {
	skills := make([]map[string]any, n)
	for i := range skills {
		skills[i] = map[string]any{
			"marketplace": "team-skills", "path": fmt.Sprintf("skills/skill-%d", i+1), "name": fmt.Sprintf("skill-%d", i+1),
			"title": "A skill", "description": strings.Repeat("Does one thing well. ", 20), "version": "1.0.0",
			"tags": []string{"docs", "pdf"}, "tools": []string{"Read", "Write", "Bash"}, "manualOnly": false,
		}
	}
	return map[string]any{"skills": skills, "total": 120, "offset": 0, "limit": n}
}

func fixtureEvents(n int) []map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = map[string]any{
			"sequence_no": i + 1, "event_type": "tool_result", "created_at": "2026-12-02T08:00:00Z",
			"payload": map[string]any{"tool_use_id": "t", "content": strings.Repeat("r", 28_000), "is_error": false},
		}
	}
	return out
}

func fixtureBundles(n int) map[string]any {
	out := make([]map[string]any, n)
	for i := range out {
		skills := make([]map[string]any, 30)
		for j := range skills {
			skills[j] = map[string]any{"marketplace": "team-skills", "path": fmt.Sprintf("skills/s-%d", j), "name": "s", "title": "S", "description": strings.Repeat("d", 200)}
		}
		out[i] = map[string]any{"id": fmt.Sprintf("b-%d", i), "slug": fmt.Sprintf("bundle-%d", i), "name": "Bundle", "description": "A bundle.", "source": "api", "skills": skills}
	}
	return map[string]any{"bundles": out}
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
		case p == "/v1/marketplaces/skills":
			n := 10
			if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil {
				n = l
			}
			v = fixtureSkillPage(n)
		case strings.HasPrefix(p, "/v1/marketplaces/team-skills/skills/"):
			v = map[string]any{"marketplace": "team-skills", "path": "skills/pdf", "name": "pdf",
				"content": strings.Repeat("Read the PDF, then summarise it.\n", 300), // ~10 KB SKILL.md
				"files":   []string{"scripts/extract.py", "reference.md"}}
		case p == "/v1/bundles":
			v = fixtureBundles(60)
		case p == "/api/v1/runs":
			v = map[string]any{"runs": runs, "next_cursor": nil}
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

// checkResponse reports why a tool result is not a usable default response, or
// "". A tool error or a body that is not JSON fails before size is considered.
// A pending tool may be cut at the cap, so its body need not parse.
func checkResponse(b sizeBudget, isError bool, text string) string {
	if isError {
		return fmt.Sprintf("%s returned a tool error: %s", b.tool, text)
	}
	if b.pending == "" && !json.Valid([]byte(text)) {
		return fmt.Sprintf("%s default response is not valid JSON", b.tool)
	}
	return checkBudget(b, len(text))
}

func TestDefaultResponsesStayWithinSizeBudget(t *testing.T) {
	backend := sizeBudgetBackend(t)
	defer backend.Close()
	srv := NewServer(Backends{Agents: backend.URL, Skills: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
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
			isError, _ := result["isError"].(bool)
			if b.pending != "" {
				// Not yet shaped: only the cap protects the caller.
				if isError {
					t.Errorf("%s returned a tool error: %s", b.tool, text)
				}
				if len(text) > maxResponseBytes {
					t.Errorf("%s response is %d bytes, over the %d byte cap", b.tool, len(text), maxResponseBytes)
				}
				t.Logf("%s is %d bytes; default shaped by %s", b.tool, len(text), b.pending)
				return
			}
			if msg := checkResponse(b, isError, text); msg != "" {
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

func TestSizeBudgetCheckFailsOnToolError(t *testing.T) {
	b := sizeBudget{tool: "x.get", budget: 1000}
	if msg := checkResponse(b, false, `{"ok":true}`); msg != "" {
		t.Errorf("valid small JSON should pass, got %q", msg)
	}
	// A short error body is well within budget but must still fail.
	if msg := checkResponse(b, true, `{"error":"not found"}`); msg == "" {
		t.Error("a tool error should fail the check")
	}
	if msg := checkResponse(b, false, "upstream returned 502"); msg == "" {
		t.Error("a body that is not JSON should fail the check")
	}
	// A pending tool cut at the cap is not valid JSON, and that is allowed.
	b.pending = "FAC-1"
	b.budget = 2 * maxResponseBytes
	if msg := checkResponse(b, false, strings.Repeat("x", 50)); msg != "" {
		t.Errorf("a pending tool need not return JSON, got %q", msg)
	}
	if msg := checkResponse(b, true, "boom"); msg == "" {
		t.Error("a pending tool that errors should still fail")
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
	list = `{"agent_types":[{"id":"a","slug":"x","state":"active"},{"id":"b","slug":"x","state":"provisioning"},{"id":"c","slug":"y","state":"active"},{"id":"d","slug":"y","state":"active"}]}`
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
	for pages := range 30 {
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

// TestAgentsListPagesSurviveCreateAndDelete pages through agents while one is
// created and one deleted between pages: none is repeated, none other is skipped.
func TestAgentsListPagesSurviveCreateAndDelete(t *testing.T) {
	ids := []string{"b", "d", "f", "h", "j", "l"}
	var mu sync.Mutex
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		// Newest first, as the agents service lists them.
		list := make([]map[string]any, 0, len(ids))
		for i := len(ids) - 1; i >= 0; i-- {
			list = append(list, map[string]any{"id": ids[i], "slug": "s-" + ids[i], "name": ids[i], "state": "active"})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"agent_types": list})
	}))
	defer backend.Close()
	jc := korajson.NewClient(logging.NewLogger())
	page := func(cursor string) agentListResult {
		res, err := listAgents(context.Background(), jc, korajson.Caller{}, backend.URL, listAgentsArgs{Limit: 2, Cursor: cursor})
		if err != nil || res.IsError {
			t.Fatalf("list: %v %v", err, res)
		}
		var r agentListResult
		if err := json.Unmarshal([]byte(res.Content[0].(*sdk.TextContent).Text), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	var got []string
	collect := func(r agentListResult) {
		for _, a := range r.AgentTypes {
			got = append(got, a["id"].(string))
		}
	}
	r := page("")
	collect(r) // b, d
	mu.Lock()
	ids = []string{"a", "d", "f", "h", "j", "l"} // "b" deleted, "a" created (both behind the cursor)
	mu.Unlock()
	r2 := page(*r.NextCursor)
	collect(r2) // f, h
	mu.Lock()
	ids = []string{"a", "d", "f", "g", "j", "l"} // "h" deleted, "g" created behind the cursor
	mu.Unlock()
	for r2.NextCursor != nil {
		r2 = page(*r2.NextCursor)
		collect(r2)
	}
	if want := []string{"b", "d", "f", "h", "j", "l"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestAgentsGetSlugLookupForbiddenIsNotShownAsPolicyReason(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"deny: policy reason"}`))
	}))
	defer backend.Close()
	jc := korajson.NewClient(logging.NewLogger())
	res, err := getAgent(context.Background(), jc, korajson.Caller{}, backend.URL, getAgentTypeArgs{Slug: "x"})
	if err == nil && res != nil && res.IsError {
		t.Errorf("403 on the slug lookup was returned as a tool error: %v", res.Content)
	}
}

func TestAgentsGetIncludeAllReturnsPromptAndUnknownIncludeIsRejected(t *testing.T) {
	text, isErr := agentToolText(t, "agents.get", map[string]any{"agent_type_id": "at-1", "include": "all"})
	if isErr || !strings.Contains(text, "system_prompt") {
		t.Errorf("include=all: isErr=%v, prompt missing: %.200s", isErr, text)
	}
	if _, isErr := agentToolText(t, "agents.get", map[string]any{"agent_type_id": "at-1", "include": "grant_scopes"}); !isErr {
		t.Error("agents.get accepted include=grant_scopes")
	}
}
