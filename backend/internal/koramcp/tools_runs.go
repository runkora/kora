package koramcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
)

// usageDescription documents the usage object that runs.list and runs.get return on every run.
const usageDescription = "Each run carries `usage`: cost_usd (estimated spend in US dollars), input_tokens, output_tokens and request_count, " +
	"summed over the run's inference requests. A run that has made none reads zero, and a live run reports its total so far."

// registerRunTools wires the runs domain: the lifecycle of an agent run (an
// execution of an agent type). Reads and writes forward the caller's token to
// kora-agents, which enforces the real platform scope. Event streaming (SSE) is
// intentionally not exposed as a tool — poll runs.get for status and summary.
func registerRunTools(srv *sdk.Server, b Backends, jc *korajson.Client) {
	base := b.Agents + "/api/v1/runs"

	addTool(srv, "runs.list",
		"List agent runs in the caller's tenant, newest first, optionally filtered to one agent type, to run states, or to a time window. "+
			"created_after (inclusive) and created_before (exclusive) are RFC 3339 timestamps bounding when runs were created; "+
			"keep the same window while paging. "+
			"grader (a Grader name), question and verdict (pass, fail, uncertain, or skipped with question) filter to runs "+
			"by their grades, as on the REST runs list: question and verdict need grader, and a combination REST rejects is rejected here. "+
			"mine=true keeps runs the caller created or an integration started for the caller. "+
			"started_by_user keeps runs started from an integration by that user id, or by the caller for me. "+
			"Paginated: it returns at most `limit` runs plus `next_cursor`. Fetch the next page by calling again with "+
			"cursor = the previous next_cursor and the same filters; next_cursor is null on the last page. "+
			usageDescription,
		func(ctx context.Context, a listRunsArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), base, "", listRunsQuery(a)))
		})

	addTool(srv, "runs.get",
		"Get a single run by id — its status, agent type, summary, and metadata. "+usageDescription,
		func(ctx context.Context, a runIDArgs) (*sdk.CallToolResult, error) {
			if a.RunID == "" {
				return toolError(errors.New("run_id is required")), nil
			}
			return jsonResult(jc.Get(ctx, caller(ctx), base, "/{runID}", nil, a.RunID))
		})

	addTool(srv, "runs.start",
		"Start a new run of an agent type. Provide agent_slug (preferred: the agent's slug, as agents.list shows) or agent_type_id, exactly one of them, and an optional initial_message. The run returns as pending. It becomes active once a pod takes it, or failed if it cannot start. Poll runs.get before sending messages: a message to a pending or starting run fails with \"run is starting\".",
		func(ctx context.Context, a startRunArgs) (*sdk.CallToolResult, error) {
			if a.AgentTypeID != "" && a.AgentSlug != "" {
				return toolError(errors.New("pass agent_slug or agent_type_id, not both")), nil
			}
			if a.AgentTypeID == "" && a.AgentSlug == "" {
				return toolError(errors.New("agent_slug or agent_type_id is required")), nil
			}
			id := a.AgentTypeID
			if id == "" {
				var err error
				if id, err = resolveActiveAgentSlug(ctx, jc, caller(ctx), b.Agents+"/api/v1/agent-types", a.AgentSlug); err != nil {
					return jsonResult(nil, err)
				}
			}
			return jsonResult(jc.Post(ctx, caller(ctx), base, "", startRunBody{AgentTypeID: id, InitialMessage: a.InitialMessage}))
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

	registerRunEventTools(srv, base, jc)
}

// registerRunEventTools wires runs.events and runs.event_get.
func registerRunEventTools(srv *sdk.Server, base string, jc *korajson.Client) {
	addTool(srv, "runs.events",
		"Read a page of a run's recorded events - the conversation (human messages, agent replies), tool calls, and "+
			"state changes. Long runs have hundreds of events, so this is paginated: it returns at most `limit` events "+
			"plus `next_seq` and `has_more`, and the page is kept under 25 KB by dropping trailing events (has_more is then true). "+
			"Page forward by calling again with after_seq = the previous next_seq. "+
			"Tool inputs and results over 2 KB are cut, with a marker holding the original size; call runs.event_get with the "+
			"event's sequence_no for the full event. event_types (comma-separated, e.g. tool_use,tool_result) keeps only those "+
			"event types on the page; next_seq still advances over the whole page, so paging does not stall.",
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
			body, err := jc.Get(ctx, caller(ctx), base, "/{runID}/events", q, a.RunID)
			if err != nil {
				return jsonResult(body, err)
			}
			shaped, err := shapeRunEvents(body, a.AfterSeq, splitList(a.EventTypes))
			if err != nil {
				return toolError(err), nil
			}
			return jsonResult(shaped, nil)
		})

	addTool(srv, "runs.event_get",
		"Get one recorded event of a run by its sequence_no, untruncated (runs.events cuts long tool inputs and results). "+
			"The result is always valid JSON under 25 KB. An event that fits is returned whole. A longer event comes back as "+
			"{truncated, total_bytes, offset, next_offset, event_json}, where event_json is a slice of the event's JSON text; "+
			"call again with offset = next_offset until next_offset is null, and join the slices in order.",
		func(ctx context.Context, a runEventGetArgs) (*sdk.CallToolResult, error) {
			if a.RunID == "" || a.SequenceNo < 1 {
				return toolError(errors.New("run_id and a sequence_no of 1 or more are required")), nil
			}
			q := url.Values{"after_seq": {strconv.FormatInt(a.SequenceNo-1, 10)}, "limit": {"1"}}
			body, err := jc.Get(ctx, caller(ctx), base, "/{runID}/events", q, a.RunID)
			if err != nil {
				return jsonResult(body, err)
			}
			var page runEventsPage
			if err = json.Unmarshal(body, &page); err != nil {
				return toolError(fmt.Errorf("decode run events: %w", err)), nil
			}
			if len(page.Events) == 0 || shapedSeq(page.Events[0]) != a.SequenceNo {
				return toolError(fmt.Errorf("event not found: run %s has no event with sequence_no %d", a.RunID, a.SequenceNo)), nil
			}
			ev, err := chunkEvent(page.Events[0], a.Offset)
			if err != nil {
				return toolError(err), nil
			}
			return jsonResult(ev, nil)
		})
}

// shapedSeq reads an event's sequence_no.
func shapedSeq(ev map[string]json.RawMessage) int64 {
	var n int64
	_ = json.Unmarshal(ev["sequence_no"], &n)
	return n
}

// ── tool argument types (JSON schema is generated from these) ─────────────────

type runIDArgs struct {
	RunID string `json:"run_id" jsonschema:"the run id"`
}

type listRunsArgs struct {
	AgentTypeID   string `json:"agent_type_id,omitempty" jsonschema:"filter runs to this agent type id (optional) — call the agents.list tool for ids"`
	State         string `json:"state,omitempty" jsonschema:"comma-separated run states to filter to (optional), e.g. pending,starting,active,completing"`
	CreatedAfter  string `json:"created_after,omitempty" jsonschema:"only runs created at or after this RFC 3339 timestamp (optional)"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"only runs created before this RFC 3339 timestamp (optional)"`
	Grader        string `json:"grader,omitempty" jsonschema:"only runs graded by this Grader name (optional) — call graders.list for names"`
	Question      string `json:"question,omitempty" jsonschema:"only runs where this Grader question matches verdict (optional, needs grader)"`
	Verdict       string `json:"verdict,omitempty" jsonschema:"grade verdict to match: pass, fail or uncertain; skipped needs question (optional, needs grader)"`
	Mine          bool   `json:"mine,omitempty" jsonschema:"only runs the caller created or an integration started for the caller (optional)"`
	StartedByUser string `json:"started_by_user,omitempty" jsonschema:"only runs started from an integration by this user id, or by the caller for me (optional)"`
	Cursor        string `json:"cursor,omitempty" jsonschema:"the previous response's next_cursor, to fetch the next page"`
	Limit         int    `json:"limit,omitempty" jsonschema:"max runs to return (default 50, max 200)"`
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
	if a.Mine {
		q.Set("mine", "true")
	}
	if a.Limit != 0 {
		q.Set("limit", strconv.Itoa(a.Limit))
	}
	return q
}

type startRunArgs struct {
	AgentSlug      string `json:"agent_slug,omitempty" jsonschema:"the agent's slug (exact match among active agents) — preferred; pass this or agent_type_id, not both"`
	AgentTypeID    string `json:"agent_type_id,omitempty" jsonschema:"the agent type id, as an alternative to agent_slug — call the agents.list tool for ids"`
	InitialMessage string `json:"initial_message,omitempty" jsonschema:"the first user message to send to the agent"`
}

// startRunBody is what kora-agents receives: the resolved id, never the slug.
type startRunBody struct {
	AgentTypeID    string `json:"agent_type_id"`
	InitialMessage string `json:"initial_message,omitempty"`
}

type sendMessageArgs struct {
	RunID   string `json:"run_id" jsonschema:"the run id to send the message to"`
	Content string `json:"content" jsonschema:"the message content"`
}

type runEventsArgs struct {
	RunID      string `json:"run_id" jsonschema:"the run id"`
	AfterSeq   int64  `json:"after_seq,omitempty" jsonschema:"return events after this sequence number (0 = from the start); pass the previous response's next_seq to page forward"`
	Limit      int    `json:"limit,omitempty" jsonschema:"max events to return (default 50, max 200)"`
	EventTypes string `json:"event_types,omitempty" jsonschema:"comma-separated event types to keep on the page, e.g. human_message,tool_use (optional)"`
}

type runEventGetArgs struct {
	RunID      string `json:"run_id" jsonschema:"the run id"`
	SequenceNo int64  `json:"sequence_no" jsonschema:"the event's sequence_no, from runs.events"`
	Offset     int    `json:"offset,omitempty" jsonschema:"byte offset into the event's JSON text, from the previous response's next_offset (0 = from the start)"`
}
