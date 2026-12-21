package koramcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
	"github.com/runkora/kora/backend/internal/platform/harnesses"
)

// registerAgentTools wires the agents domain: the agent-type (agent definition)
// lifecycle. Reads forward the caller's token to kora-agents; writes do the
// same and the agents service enforces the real platform scope (agents:types:*).
func registerAgentTools(srv *sdk.Server, b Backends, jc *korajson.Client, product string) {
	base := b.Agents + "/api/v1/agent-types"

	addTool(srv, "agents.list",
		"List the agent types (agent definitions) in the caller's tenant as a compact summary: id, slug, name, "+
			"description, state, can_run and model_id, plus next_cursor when more remain. Filter with slug (exact) or "+
			"q (substring of slug, name or description); page with limit (default 50) and cursor; results are ordered by id, not newest first. Add heavy fields "+
			"per agent with include (comma list of system_prompt, mcp_tools, connectors, grant_scopes, or all); "+
			"agents.get returns one agent in full. Use an agent's slug with runs.start (agent_slug) rather than its id.",
		func(ctx context.Context, a listAgentsArgs) (*sdk.CallToolResult, error) {
			return listAgents(ctx, jc, caller(ctx), base, a)
		})

	addTool(srv, "agents.get",
		"Get a single agent type by agent_type_id or by slug, including model, scopes, connectivity, and budget. "+
			"The system prompt is omitted unless include is system_prompt or all.",
		func(ctx context.Context, a getAgentTypeArgs) (*sdk.CallToolResult, error) {
			return getAgent(ctx, jc, caller(ctx), base, a)
		})

	addEnumTool(srv, "agents.create",
		"Create an agent type (agent definition) in the caller's tenant. Returns the created agent type. "+
			"Supplying name, slug and model_id is enough — grant_scopes are auto-derived from the model. "+
			"Pass bundles (skill bundle slugs) to attach skill bundles. "+
			guardrailsDescription(product),
		map[string][]any{"framework": agentFrameworks, "identity_mode": agentIdentityModes},
		func(ctx context.Context, a createAgentArgs) (*sdk.CallToolResult, error) {
			if a.Name == "" || a.Slug == "" {
				return toolError(errors.New("name and slug are required")), nil
			}
			return jsonResult(jc.Post(ctx, caller(ctx), base, "", a))
		})

	addEnumTool(srv, "agents.update",
		"Update an agent type by id. Only the fields you supply are changed; omitted fields are left untouched. "+
			"If you change model_id without setting grant_scopes, the inference grant_scopes are re-derived to match. "+
			"bundles replaces the attached skill bundles; an empty array clears them. "+
			guardrailsDescription(product),
		map[string][]any{"framework": agentFrameworks},
		func(ctx context.Context, a updateAgentArgs) (*sdk.CallToolResult, error) {
			if a.AgentTypeID == "" {
				return toolError(errors.New("agent_type_id is required")), nil
			}
			return jsonResult(jc.Patch(ctx, caller(ctx), base, "/{agentTypeID}", a, a.AgentTypeID))
		})

	addTool(srv, "agents.delete",
		"Delete (archive) an agent type by id. The agent type must be in the active state.",
		func(ctx context.Context, a getAgentArgs) (*sdk.CallToolResult, error) {
			if a.AgentTypeID == "" {
				return toolError(errors.New("agent_type_id is required")), nil
			}
			return jsonResult(jc.Delete(ctx, caller(ctx), base, "/{agentTypeID}", nil, a.AgentTypeID))
		})

	addTool(srv, "agents.connectors",
		"List the credential connections available in the caller's tenant — each connection's name, adapter, and "+
			"the actions it supports. Use this to fill the connectors field of agents.create / agents.update.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), b.Agents, "/api/v1/connections", nil))
		})

	addTool(srv, "agents.mcp_tools",
		"List the governed MCP tools that can be granted to an agent — each tool's mcp:<server>:<tool>:use scope, "+
			"its server, and what it does, from the tool-gateway catalog. Use this to choose values for the "+
			"mcp_tools field of agents.create / agents.update.",
		func(ctx context.Context, _ noArgs) (*sdk.CallToolResult, error) {
			return jsonResult(jc.Get(ctx, caller(ctx), b.ToolGateway, "/v1/catalog", nil))
		})
}

// agentFrameworks is the closed set of agent CLI frameworks, surfaced as a
// JSON-Schema enum on the framework field. It is the shared harness list.
var agentFrameworks = func() []any {
	ids := harnesses.IDs()
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}()

// agentIdentityModes is the closed set of agent identity models, surfaced as a
// JSON-Schema enum on the identity_mode field of agents.create. Mirrors
// internal/agents.IdentityMode — keep in sync if it changes. Deliberately not
// offered on agents.update: the identity model is immutable after creation
// (docs/adr/2026-07-23-delegated-agent-identity.md, Decision 1).
var agentIdentityModes = []any{"autonomous", "delegated"}

// ── tool argument types (JSON schema is generated from these) ─────────────────

type getAgentArgs struct {
	AgentTypeID string `json:"agent_type_id" jsonschema:"the agent type id"`
}

// getAgentTypeArgs is the input to agents.get: an id or a slug, plus include.
type getAgentTypeArgs struct {
	AgentTypeID string `json:"agent_type_id,omitempty" jsonschema:"the agent type id; pass this or slug"`
	Slug        string `json:"slug,omitempty" jsonschema:"the agent slug (exact match among active agents); pass this or agent_type_id"`
	Include     string `json:"include,omitempty" jsonschema:"system_prompt or all to add the system prompt (omitted by default)"`
}

// listAgentsArgs is the input to agents.list.
type listAgentsArgs struct {
	Slug    string `json:"slug,omitempty" jsonschema:"return only the agent with this exact slug"`
	Q       string `json:"q,omitempty" jsonschema:"case-insensitive substring to match in slug, name or description"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most agents to return (default 50, at most 200)"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"opaque cursor from a previous next_cursor"`
	Include string `json:"include,omitempty" jsonschema:"comma list of heavy fields to add to each agent: system_prompt, mcp_tools, connectors, grant_scopes, or all"`
}

// createAgentArgs is the input to agents.create. The tenant is derived from the
// caller's token by the agents service; any tenant in the body is ignored.
type createAgentArgs struct {
	Name              string           `json:"name" jsonschema:"display name for the agent type"`
	Slug              string           `json:"slug" jsonschema:"unique slug within the tenant: lowercase letters, digits and hyphens, starting with a letter, ending with a letter or digit, at most 52 characters"`
	Description       string           `json:"description,omitempty" jsonschema:"short human description of what the agent does"`
	SystemPrompt      string           `json:"system_prompt,omitempty" jsonschema:"the system prompt the agent runs with"`
	Framework         string           `json:"framework,omitempty" jsonschema:"agent CLI framework"`
	IdentityMode      string           `json:"identity_mode,omitempty" jsonschema:"identity model, immutable after creation (default autonomous): autonomous = the agent acts as itself on its own grant; delegated = the agent acts on behalf of the person who runs it, bounded by the intersection of its grant and that person's live access"`
	ModelID           string           `json:"model_id" jsonschema:"inference model id — call the models.list tool first to get valid ids (e.g. anthropic/claude-sonnet-5)"`
	GrantScopes       []string         `json:"grant_scopes,omitempty" jsonschema:"platform grant scopes for the agent. Optional — the server derives the inference scopes from model_id automatically; set this only to override the inference grant or add other scopes"`
	Connectivity      *connectivityArg `json:"connectivity,omitempty" jsonschema:"outbound egress posture for the agent's sandboxes (default: none)"`
	Connectors        []connectorArg   `json:"connectors,omitempty" jsonschema:"credential connections the agent may use and the actions allowed — call the agents.connectors tool to list available connections"`
	MCPTools          []string         `json:"mcp_tools,omitempty" jsonschema:"governed MCP tools the agent may call through the gateway, as mcp:<server>:<tool>:use scopes, in either case (stored lower case); an unknown tool is refused — call the agents.mcp_tools tool to list what is available. The coarse mcp:invoke gate is derived automatically"`
	Environments      []environmentRef `json:"environments,omitempty" jsonschema:"sandbox environments to attach; mark one is_default. Omit for the built-in default environment. Call agents.environments.list for ids"`
	Bundles           []string         `json:"bundles,omitempty" jsonschema:"skill bundle slugs to attach to the agent"`
	MaxConcurrentRuns int              `json:"max_concurrent_runs,omitempty" jsonschema:"concurrent runs of the agent across all its pods (0 = service default)"`
	IdleTimeoutSecs   int              `json:"idle_timeout_secs,omitempty" jsonschema:"seconds a run of the agent may stay idle before its session closes, when a person or another agent starts it (not a trigger, which sets its own), 1 to 86400 (0 = install default)"`
	Guardrails        *guardrailsArg   `json:"guardrails,omitempty" jsonschema:"loop-guard thresholds for this agent's runs; omitted fields take the platform defaults"`
}

// guardrailsArg is an agent type's loop-guard thresholds. Each warn is at least
// 1 and each pause is greater than its warn; there is no off switch.
// The tag descriptions cannot read the product name, so guardrailsDescription names it.
type guardrailsArg struct {
	RepeatedCallWarn  *int `json:"repeated_call_warn,omitempty" jsonschema:"identical consecutive tool calls before the agent is warned (default 4)"`
	RepeatedCallPause *int `json:"repeated_call_pause,omitempty" jsonschema:"identical consecutive tool calls before the run is paused; greater than repeated_call_warn (default 8)"`
	WaitRearmWarn     *int `json:"wait_rearm_warn,omitempty" jsonschema:"waits re-armed with no progress before the agent is warned (default 6)"`
	WaitRearmPause    *int `json:"wait_rearm_pause,omitempty" jsonschema:"waits re-armed with no progress before the run is paused; greater than wait_rearm_warn (default 12)"`
}

// guardrailsDescription is the guardrails sentence on each tool that takes guardrailsArg.
func guardrailsDescription(product string) string {
	return "Guardrails are the loop-guard thresholds: " + product + " warns the agent at each warn count and pauses the run at each pause count."
}

// connectorArg is one credential connection the agent may use and the actions
// allowed on it. Call agents.connectors for valid connection names, actions,
// and the connection's resource-qualifier dimension (if any).
type connectorArg struct {
	Connection string   `json:"connection" jsonschema:"the registered connection name (e.g. github)"`
	Actions    []string `json:"actions" jsonschema:"adapter actions to allow on this connection (e.g. contents:read, issues:write)"`
	Resources  []string `json:"resources,omitempty" jsonschema:"optionally narrow the connector to specific upstream resources of the connection's qualifier dimension (e.g. bare repository names for a github connection). Omit for all resources — agents.connectors lists the dimension and any allowlist ceiling"`
}

// environmentRef attaches one environment to an agent.
type environmentRef struct {
	EnvironmentID string `json:"environment_id" jsonschema:"the environment id"`
	IsDefault     bool   `json:"is_default,omitempty" jsonschema:"sandboxes start in this environment unless the agent chooses another; a lone environment is the default"`
}

// connectivityArg is the agent's outbound egress posture.
type connectivityArg struct {
	Mode  string   `json:"mode" jsonschema:"egress posture: none (deny all egress), open (any host), or whitelist (only the listed hosts)"`
	Hosts []string `json:"hosts,omitempty" jsonschema:"hosts the agent may reach — required when mode is whitelist (e.g. api.github.com)"`
}

// updateAgentArgs is the input to agents.update. All mutable fields are optional
// pointers/slices: nil/omitted means "leave unchanged". agent_type_id selects the
// target and is ignored by the agents service when present in the body.
type updateAgentArgs struct {
	AgentTypeID       string            `json:"agent_type_id" jsonschema:"the agent type id to update"`
	Name              *string           `json:"name,omitempty" jsonschema:"new display name"`
	Description       *string           `json:"description,omitempty" jsonschema:"new description"`
	SystemPrompt      *string           `json:"system_prompt,omitempty" jsonschema:"new system prompt"`
	Framework         *string           `json:"framework,omitempty" jsonschema:"new agent CLI framework"`
	ModelID           *string           `json:"model_id,omitempty" jsonschema:"new inference model id — call the models.list tool first to get valid ids"`
	MaxConcurrentRuns *int              `json:"max_concurrent_runs,omitempty" jsonschema:"new total of concurrent runs of the agent across all its pods, at least 1"`
	IdleTimeoutSecs   *int              `json:"idle_timeout_secs,omitempty" jsonschema:"new idle timeout in seconds for runs a person or another agent starts, 1 to 86400; 0 restores the install default"`
	Guardrails        *guardrailsArg    `json:"guardrails,omitempty" jsonschema:"replacement loop-guard thresholds; omitted fields return to the platform defaults, an empty object restores all of them"`
	GrantScopes       []string          `json:"grant_scopes,omitempty" jsonschema:"replacement grant scopes. Optional — the server re-derives the inference scopes from model_id when you change the model; set this only to override"`
	Connectivity      *connectivityArg  `json:"connectivity,omitempty" jsonschema:"replacement egress posture for the agent's sandboxes"`
	Connectors        []connectorArg    `json:"connectors,omitempty" jsonschema:"replacement set of connectors — call the agents.connectors tool to list available connections"`
	MCPTools          []string          `json:"mcp_tools,omitempty" jsonschema:"replacement set of governed MCP tools the agent may call through the gateway, as mcp:<server>:<tool>:use scopes, in either case (stored lower case); an unknown tool is refused — call the agents.mcp_tools tool to list what is available. An empty array clears all MCP tool access; the coarse mcp:invoke gate is derived automatically"`
	Environments      *[]environmentRef `json:"environments,omitempty" jsonschema:"replacement set of attached environments; mark one is_default. An empty array leaves the built-in default. Call agents.environments.list for ids"`
	Bundles           *[]string         `json:"bundles,omitempty" jsonschema:"replacement set of skill bundle slugs; replaces the attached bundles, and an empty array clears them. Omit to leave them unchanged"`
}

// agentSummaryFields are the fields agents.list returns for every agent.
var agentSummaryFields = []string{"id", "slug", "name", "description", "state", "can_run", "model_id"}

// agentIncludeFields are the heavy fields a caller can add with include.
var agentIncludeFields = []string{"system_prompt", "mcp_tools", "connectors", "grant_scopes"}

// agentPageBudget is the most encoded agent bytes one agents.list page holds,
// leaving room under maxResponseBytes for the envelope.
const agentPageBudget = 20_000

const (
	defaultAgentListLimit = 50
	maxAgentListLimit     = 200
)

// parseAgentInclude validates an include list against the fields the caller may
// ask for. With allowAll, "all" selects every one of them.
func parseAgentInclude(raw string, allowed []string, allowAll bool) (map[string]bool, error) {
	out := map[string]bool{}
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		switch {
		case part == "":
		case part == "all" && allowAll:
			for _, f := range allowed {
				out[f] = true
			}
		case slices.Contains(allowed, part):
			out[part] = true
		default:
			want := strings.Join(allowed, ", ")
			if allowAll {
				want += ", or all"
			}
			return nil, fmt.Errorf("unknown include %q: use %s", part, want)
		}
	}
	return out, nil
}

// fetchAgentTypes reads the backend's agent-type list.
func fetchAgentTypes(ctx context.Context, jc *korajson.Client, c korajson.Caller, base string) ([]map[string]json.RawMessage, error) {
	body, err := jc.Get(ctx, c, base, "", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		AgentTypes []map[string]json.RawMessage `json:"agent_types"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode agent types: %w", err)
	}
	return resp.AgentTypes, nil
}

func rawString(m map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(m[key], &s)
	return s
}

// errAgentSlug marks a slug that matches no active agent or more than one: a
// problem with the caller's input, unlike a failed backend call.
var errAgentSlug = errors.New("slug lookup failed")

// resolveActiveAgentSlug returns the id of the one active agent type whose slug is
// exactly slug. No match, or more than one, is an error. It is the single slug
// lookup the agents, runs and other tools share.
func resolveActiveAgentSlug(ctx context.Context, jc *korajson.Client, c korajson.Caller, base, slug string) (string, error) {
	if slug == "" {
		return "", errors.New("slug is required")
	}
	types, err := fetchAgentTypes(ctx, jc, c, base)
	if err != nil {
		return "", err
	}
	var ids []string
	for _, t := range types {
		if rawString(t, "slug") == slug && rawString(t, "state") == "active" {
			ids = append(ids, rawString(t, "id"))
		}
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("%w: no active agent with slug %q: call agents.list to see the available agents", errAgentSlug, slug)
	case 1:
		return ids[0], nil
	default:
		return "", fmt.Errorf("%w: slug %q matches %d active agents (%s): use the agent id instead", errAgentSlug, slug, len(ids), strings.Join(ids, ", "))
	}
}

func listAgents(ctx context.Context, jc *korajson.Client, c korajson.Caller, base string, a listAgentsArgs) (*sdk.CallToolResult, error) {
	inc, err := parseAgentInclude(a.Include, agentIncludeFields, true)
	if err != nil {
		return toolError(err), nil
	}
	if a.Limit < 0 {
		return toolError(errors.New("limit must not be negative")), nil
	}
	limit := a.Limit
	if limit == 0 {
		limit = defaultAgentListLimit
	}
	limit = min(limit, maxAgentListLimit)
	after, err := parseAgentCursor(a.Cursor)
	if err != nil {
		return toolError(err), nil
	}
	types, err := fetchAgentTypes(ctx, jc, c, base)
	if err != nil {
		return jsonResult(nil, err)
	}
	var matched []map[string]json.RawMessage
	for _, t := range types {
		// Ids are stable and ordered, so the cursor is the last id returned: an
		// agent created or deleted between pages never repeats or skips another.
		if (after == "" || rawString(t, "id") > after) && agentMatches(t, a) {
			matched = append(matched, t)
		}
	}
	sort.Slice(matched, func(i, j int) bool { return rawString(matched[i], "id") < rawString(matched[j], "id") })
	end := min(limit, len(matched))
	page := make([]map[string]json.RawMessage, 0, end)
	size := 0
	for i, t := range matched[:end] {
		item := agentSummary(t, inc)
		enc, merr := json.Marshal(item)
		if merr != nil {
			return toolError(merr), nil
		}
		// Stop before the page nears the response cap; next_cursor resumes here.
		// One agent is always returned so the caller can make progress.
		if i > 0 && size+len(enc) > agentPageBudget {
			end = i
			break
		}
		size += len(enc) + 1
		page = append(page, item)
	}
	var next any
	if end < len(matched) {
		next = base64.RawURLEncoding.EncodeToString([]byte(rawString(page[len(page)-1], "id")))
	}
	out, err := json.Marshal(map[string]any{"agent_types": page, "next_cursor": next})
	return jsonResult(out, err)
}

// getAgent serves agents.get: by id or by slug, system prompt only on request.
func getAgent(ctx context.Context, jc *korajson.Client, c korajson.Caller, base string, a getAgentTypeArgs) (*sdk.CallToolResult, error) {
	if a.AgentTypeID != "" && a.Slug != "" {
		return toolError(errors.New("pass agent_type_id or slug, not both")), nil
	}
	if a.AgentTypeID == "" && a.Slug == "" {
		return toolError(errors.New("agent_type_id or slug is required")), nil
	}
	inc, err := parseAgentInclude(a.Include, []string{"system_prompt"}, true)
	if err != nil {
		return toolError(err), nil
	}
	id := a.AgentTypeID
	if id == "" {
		if id, err = resolveActiveAgentSlug(ctx, jc, c, base, a.Slug); err != nil {
			if errors.Is(err, errAgentSlug) {
				return toolError(err), nil
			}
			return jsonResult(nil, err)
		}
	}
	body, err := jc.Get(ctx, c, base, "/{agentTypeID}", nil, id)
	if err != nil {
		return jsonResult(nil, err)
	}
	if !inc["system_prompt"] {
		var obj map[string]json.RawMessage
		if json.Unmarshal(body, &obj) == nil {
			if _, ok := obj["system_prompt"]; ok {
				delete(obj, "system_prompt")
				if out, merr := json.Marshal(obj); merr == nil {
					body = out
				}
			}
		}
	}
	return jsonResult(body, nil)
}

// parseAgentCursor decodes an opaque agents.list cursor into the last agent id
// of the previous page.
func parseAgentCursor(cursor string) (string, error) {
	if cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(raw) == 0 {
		return "", errors.New("invalid cursor: pass the next_cursor from a previous agents.list call")
	}
	return string(raw), nil
}

// agentMatches reports whether t passes the slug and q filters.
func agentMatches(t map[string]json.RawMessage, a listAgentsArgs) bool {
	if a.Slug != "" && rawString(t, "slug") != a.Slug {
		return false
	}
	if a.Q == "" {
		return true
	}
	hay := rawString(t, "slug") + "\n" + rawString(t, "name") + "\n" + rawString(t, "description")
	return strings.Contains(strings.ToLower(hay), strings.ToLower(a.Q))
}

// agentSummary keeps the summary fields plus the included heavy ones.
func agentSummary(t map[string]json.RawMessage, inc map[string]bool) map[string]json.RawMessage {
	item := map[string]json.RawMessage{}
	for _, f := range agentSummaryFields {
		if v, ok := t[f]; ok {
			item[f] = v
		}
	}
	for f := range inc {
		if v, ok := t[f]; ok {
			item[f] = v
		}
	}
	return item
}
