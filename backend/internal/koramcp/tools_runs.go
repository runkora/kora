package koramcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// usageDescription documents the usage object that runs.list and runs.get return on every run.
const usageDescription = "Runs carry `usage`: cost_usd (estimated spend in US dollars), input_tokens, output_tokens and request_count, " +
	"summed over the run's inference requests. A run that has made none reads zero, and a live run reports its total so far. " +
	"By default only usage.cost_usd is returned; add include=usage for the full object."

// runCompactDescription explains the compact run shape to the tool caller.
const runCompactDescription = "Runs are compact by default: id, agent_type_id, agent_slug, state, created_at, completed_at, " +
	"summary (cut to 300 characters) and usage.cost_usd. include (comma list, or all) adds the omitted groups, " +
	"for example started_by, sources, usage, agent_config or pod_name; fields (comma list) returns only those top-level fields. "

const (
	defaultRunListLimit = 20
	maxRunListLimit     = 200
	runSummaryMax       = 300
)

// runDefaultFields are the top-level run fields returned without include.
var runDefaultFields = []string{"id", "agent_type_id", "agent_slug", "state", "created_at", "completed_at", "summary", "usage"}

// runView is how one run is shaped: the include set, the fields selection, and
// whether every field is kept.
type runView struct {
	include map[string]bool
	all     bool
	fields  map[string]bool
}

func parseRunView(include, fields string) runView {
	v := runView{include: map[string]bool{}}
	for _, p := range strings.Split(include, ",") {
		switch p = strings.TrimSpace(p); p {
		case "":
		case "all":
			v.all = true
		default:
			v.include[p] = true
		}
	}
	for _, p := range strings.Split(fields, ",") {
		if p = strings.TrimSpace(p); p != "" {
			if v.fields == nil {
				v.fields = map[string]bool{}
			}
			v.fields[p] = true
		}
	}
	return v
}

// wanted reports whether the view keeps top-level field k.
func (v runView) wanted(k string) bool {
	if v.all || v.include[k] {
		return true
	}
	if v.fields != nil {
		return v.fields[k]
	}
	return slices.Contains(runDefaultFields, k)
}

// shape reduces one run to the compact default, widened by include and
// narrowed by fields. Usage is cost_usd only unless included in full, and the
// summary is always cut.
func (v runView) shape(run map[string]json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for k, val := range run {
		if !v.wanted(k) {
			continue
		}
		switch k {
		case "summary":
			var str string
			if json.Unmarshal(val, &str) == nil {
				if enc, err := json.Marshal(truncateString(str, runSummaryMax)); err == nil {
					val = enc
				}
			}
		case "usage":
			var u map[string]json.RawMessage
			if !v.all && !v.include["usage"] && !v.fields["usage"] && json.Unmarshal(val, &u) == nil {
				val = costOnly(u)
			}
		}
		out[k] = val
	}
	return out
}

func costOnly(u map[string]json.RawMessage) json.RawMessage {
	enc, err := json.Marshal(map[string]json.RawMessage{"cost_usd": u["cost_usd"]})
	if err != nil || u["cost_usd"] == nil {
		return json.RawMessage("{}")
	}
	return enc
}

// listRuns serves runs.list: the backend page, each run shaped.
func listRuns(ctx context.Context, jc *korajson.Client, c korajson.Caller, b Backends, a listRunsArgs) (*sdk.CallToolResult, error) {
	if a.Limit < 0 {
		return toolError(errors.New("limit must not be negative")), nil
	}
	if a.Slug != "" {
		if a.AgentTypeID != "" {
			return toolError(errors.New("pass agent_type_id or agent_slug, not both")), nil
		}
		id, err := resolveActiveAgentSlug(ctx, jc, c, b.Agents+"/api/v1/agent-types", a.Slug)
		if err != nil {
			return toolError(err), nil
		}
		a.AgentTypeID = id
	}
	switch {
	case a.Limit == 0:
		a.Limit = defaultRunListLimit
	case a.Limit > maxRunListLimit:
		a.Limit = maxRunListLimit
	}
	body, err := jc.Get(ctx, c, b.Agents+"/api/v1/runs", "", listRunsQuery(a))
	if err != nil {
		return jsonResult(nil, err)
	}
	var resp map[string]json.RawMessage
	if err = json.Unmarshal(body, &resp); err != nil {
		return toolError(fmt.Errorf("decode runs: %w", err)), nil
	}
	var runs []map[string]json.RawMessage
	if err = json.Unmarshal(resp["runs"], &runs); err != nil {
		return toolError(fmt.Errorf("decode runs: %w", err)), nil
	}
	view := parseRunView(a.Include, a.Fields)
	shaped := make([]map[string]json.RawMessage, len(runs))
	for i, r := range runs {
		shaped[i] = view.shape(r)
	}
	resp["runs"], err = json.Marshal(shaped)
	if err != nil {
		return toolError(err), nil
	}
	out, err := json.Marshal(resp)
	return jsonResult(out, err)
}

// getRun serves runs.get with the same compact default and include.
func getRun(ctx context.Context, jc *korajson.Client, c korajson.Caller, base string, a getRunArgs) (*sdk.CallToolResult, error) {
	if a.RunID == "" {
		return toolError(errors.New("run_id is required")), nil
	}
	body, err := jc.Get(ctx, c, base, "/{runID}", nil, a.RunID)
	if err != nil {
		return jsonResult(nil, err)
	}
	var run map[string]json.RawMessage
	if err = json.Unmarshal(body, &run); err != nil {
		return jsonResult(body, nil)
	}
	out, err := json.Marshal(parseRunView(a.Include, a.Fields).shape(run))
	return jsonResult(out, err)
}

// registerRunTools wires the runs domain: the lifecycle of an agent run (an
// execution of an agent type). Reads and writes forward the caller's token to
// kora-agents, which enforces the real platform scope. Event streaming (SSE) is
// intentionally not exposed as a tool — poll runs.get for status and summary.
func registerRunTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	base := b.Agents + "/api/v1/runs"

	addTool(srv, "runs.list",
		"List agent runs in the caller's tenant, newest first, optionally filtered to one agent type (agent_type_id or agent_slug), to run states, or to a time window. "+
			runCompactDescription+
			"created_after (inclusive) and created_before (exclusive) are RFC 3339 timestamps bounding when runs were created; "+
			"keep the same window while paging. "+
			"grader (a Grader name), question and verdict (pass, fail, uncertain, or skipped with question) filter to runs "+
			"by their grades, as on the REST runs list: question and verdict need grader, and a combination REST rejects is rejected here. "+
			"started_by_user keeps runs started from an integration by that user id, or by the caller for me. "+
			"Paginated: it returns at most `limit` runs plus `next_cursor`. Fetch the next page by calling again with "+
			"cursor = the previous next_cursor and the same filters; next_cursor is null on the last page. "+
			usageDescription,
		func(ctx context.Context, a listRunsArgs) (*sdk.CallToolResult, error) {
			return listRuns(ctx, jc, caller(ctx), b, a)
		})

	addTool(srv, "runs.get",
		"Get a single run by id — its status, agent type, summary, and metadata. "+runCompactDescription+usageDescription,
		func(ctx context.Context, a getRunArgs) (*sdk.CallToolResult, error) {
			return getRun(ctx, jc, caller(ctx), base, a)
		})

	addTool(srv, "runs.start",
		"Start a new run of an agent type. Provide agent_type_id (call agents.list to find ids) and an optional initial_message. The run returns as pending. It becomes active once a pod takes it, or failed if it cannot start. Poll runs.get before sending messages: a message to a pending or starting run fails with \"run is starting\".",
		func(ctx context.Context, a startRunArgs) (*sdk.CallToolResult, error) {
			if a.AgentTypeID == "" {
				return toolError(errors.New("agent_type_id is required")), nil
			}
			return jsonResult(jc.Post(ctx, caller(ctx), base, "", a))
		})

	addTool(srv, "runs.send_message",
		"Send a message to an active run (continue the conversation).",
		func(ctx context.Context, a sendMessageArgs) (*sdk.CallToolResult, error) {
			if a.RunID == "" || a.Content == "" {
				return toolError(errors.New("run_id and content are required")), nil
			}
			body := map[string]string{"content": a.Content}
			return jsonResult(jc.Post(ctx, caller(ctx), base, "/{runID}/messages", body, a.RunID))
		})

	addTool(srv, "runs.interrupt",
		"Interrupt an active run — stop the current turn without terminating the run.",
		func(ctx context.Context, a runIDArgs) (*sdk.CallToolResult, error) {
			if a.RunID == "" {
				return toolError(errors.New("run_id is required")), nil
			}
			return jsonResult(jc.Post(ctx, caller(ctx), base, "/{runID}/interrupt", nil, a.RunID))
		})

	addTool(srv, "runs.terminate",
		"Terminate a run and tear down its sandbox.",
		func(ctx context.Context, a runIDArgs) (*sdk.CallToolResult, error) {
			if a.RunID == "" {
				return toolError(errors.New("run_id is required")), nil
			}
			return jsonResult(jc.Delete(ctx, caller(ctx), base, "/{runID}", nil, a.RunID))
		})

	addTool(srv, "runs.events",
		"Read a page of a run's recorded events — the conversation (human messages, agent replies), tool calls, and "+
			"state changes. Long runs have hundreds of events, so this is paginated: it returns at most `limit` events "+
			"plus `next_seq` and `has_more`. Page forward (or tail a live run) by calling again with after_seq = the "+
			"previous next_seq.",
		func(ctx context.Context, a runEventsArgs) (*sdk.CallToolResult, error) {
			if a.RunID == "" {
				return toolError(errors.New("run_id is required")), nil
			}
			q := url.Values{}
			if a.AfterSeq > 0 {
				q.Set("after_seq", strconv.FormatInt(a.AfterSeq, 10))
			}
			if a.Limit > 0 {
				q.Set("limit", strconv.Itoa(a.Limit))
			}
			return jsonResult(jc.Get(ctx, caller(ctx), base, "/{runID}/events", q, a.RunID))
		})
}

// ── tool argument types (JSON schema is generated from these) ─────────────────

type runIDArgs struct {
	RunID string `json:"run_id" jsonschema:"the run id"`
}

type getRunArgs struct {
	RunID   string `json:"run_id" jsonschema:"the run id"`
	Include string `json:"include,omitempty" jsonschema:"comma list of omitted groups to add, e.g. started_by,sources,usage,agent_config,pod_name; or all (optional)"`
	Fields  string `json:"fields,omitempty" jsonschema:"comma list of top-level fields to return instead of the default set (optional)"`
}

type listRunsArgs struct {
	Slug          string `json:"agent_slug,omitempty" jsonschema:"filter runs to the active agent with this exact slug (optional); not with agent_type_id"`
	Include       string `json:"include,omitempty" jsonschema:"comma list of omitted groups to add, e.g. started_by,sources,usage,agent_config,pod_name; or all (optional)"`
	Fields        string `json:"fields,omitempty" jsonschema:"comma list of top-level fields to return instead of the default set (optional)"`
	AgentTypeID   string `json:"agent_type_id,omitempty" jsonschema:"filter runs to this agent type id (optional) — call the agents.list tool for ids"`
	State         string `json:"state,omitempty" jsonschema:"comma-separated run states to filter to (optional), e.g. pending,starting,active,completing"`
	CreatedAfter  string `json:"created_after,omitempty" jsonschema:"only runs created at or after this RFC 3339 timestamp (optional)"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"only runs created before this RFC 3339 timestamp (optional)"`
	Grader        string `json:"grader,omitempty" jsonschema:"only runs graded by this Grader name (optional) — call graders.list for names"`
	Question      string `json:"question,omitempty" jsonschema:"only runs where this Grader question matches verdict (optional, needs grader)"`
	Verdict       string `json:"verdict,omitempty" jsonschema:"grade verdict to match: pass, fail or uncertain; skipped needs question (optional, needs grader)"`
	StartedByUser string `json:"started_by_user,omitempty" jsonschema:"only runs started from an integration by this user id, or by the caller for me (optional)"`
	Cursor        string `json:"cursor,omitempty" jsonschema:"the previous response's next_cursor, to fetch the next page"`
	Limit         int    `json:"limit,omitempty" jsonschema:"max runs to return (default 20, max 200)"`
}

// listRunsQuery maps the runs.list arguments to the list endpoint's query
// parameters, leaving out the ones not set.
func listRunsQuery(a listRunsArgs) url.Values {
	q := url.Values{}
	for key, value := range map[string]string{
		"agent_type_id":   a.AgentTypeID,
		"state":           a.State,
		"created_after":   a.CreatedAfter,
		"created_before":  a.CreatedBefore,
		"grader":          a.Grader,
		"question":        a.Question,
		"verdict":         a.Verdict,
		"started_by_user": a.StartedByUser,
		"cursor":          a.Cursor,
	} {
		if value != "" {
			q.Set(key, value)
		}
	}
	if a.Limit != 0 {
		q.Set("limit", strconv.Itoa(a.Limit))
	}
	return q
}

type startRunArgs struct {
	AgentTypeID    string `json:"agent_type_id" jsonschema:"the agent type to run — call the agents.list tool for ids"`
	InitialMessage string `json:"initial_message,omitempty" jsonschema:"the first user message to send to the agent"`
}

type sendMessageArgs struct {
	RunID   string `json:"run_id" jsonschema:"the run id to send the message to"`
	Content string `json:"content" jsonschema:"the message content"`
}

type runEventsArgs struct {
	RunID    string `json:"run_id" jsonschema:"the run id"`
	AfterSeq int64  `json:"after_seq,omitempty" jsonschema:"return events after this sequence number (0 = from the start); pass the previous response's next_seq to page forward or tail"`
	Limit    int    `json:"limit,omitempty" jsonschema:"max events to return (default 50, max 200)"`
}
