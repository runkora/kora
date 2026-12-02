# Omni MCP and aifx - Product Requirements Document

**Status:** Draft  
**Created:** 2026-12-01  
**Last Updated:** 2026-12-02  
**Owner:** Sarthak Joshi  
**Stakeholders:** Platform team, agent builders, tenant administrators  

---

## Executive Summary

Today, every agent run loads the schema of every MCP tool the agent is granted before it reads its task, and it sends those schemas with every model request. Omni MCP is a single MCP endpoint on the tool gateway. It fronts every server the agent may use and serves tools on demand: the agent lists them, reads one schema and calls the tool. `aifx` is a command-line client of the same endpoint that runs in the run's sandbox, so an agent can call a tool from Bash, keep the result in a file and filter it with shell tools. Both ideas come from Uber's work on its MCP gateway. Access stays governed by the existing per-tool grants.

---

## Problem Statement

### Current State

*   The session-manager gives each run one HTTP MCP entry per granted server (`/v1/mcp/<server>`). At session start, the harness loads every tool's name, description and input schema from each entry.
*   Those schemas go out with every model request in the run, whether or not the run uses the tools.
*   Harness tool search is off (`ENABLE_TOOL_SEARCH=false`) because the Bedrock path rejects its `tool_reference` blocks.
*   Every tool result enters the model's context in full. An agent has no way to keep a large result out of its context and filter it.
*   The sandbox has no network path to the tool gateway, so commands the agent runs in the sandbox cannot call an MCP tool.

### User Pain Points

*   An agent owner who grants more servers or tools pays more on every request of every run, including runs that use none of them.
*   An agent that needs one field from a large result still receives the whole result in its context.
*   An agent that processes many records through a tool passes each record through the model.

### Business Impact

*   Inference cost per run grows with the size of the agent's grant, not with the work the run does.
*   Agent owners narrow grants to save tokens rather than to limit access.
*   Uber measured the same cost: about 50K to 70K tokens of tool schemas sent again on every turn with over 100 tools installed. It names loading tool definitions before any user input as a cost anti-pattern.

---

## Goals and Objectives

### Primary Goals

1.  A run starts with the same small set of MCP tools however large its grant is.
2.  An agent finds and calls any tool it is granted at the moment it needs it.
3.  An agent with a sandbox calls a tool from Bash and keeps the result in a file.
4.  Access control does not change: the same grants, the same per-tool checks and the same delegated intersection.

### Success Metrics

Every comparison uses the same model before and after.

*   For agents whose measured schema overhead is at least 5,000 tokens, prompt tokens on each run's first model request fall by at least 70% of that overhead. The overhead is computed from the input schemas the catalog stores for the agent's granted servers. Prompt tokens count every input token, whether or not it comes from a cache.
*   For every agent, Omni's three tool schemas take at most 1,000 tokens together.
*   Prompt tokens and estimated cost per run fall by at least 30% for agents with at least 3 servers or at least 30 tools. Cost is measured as billed, so it includes prompt-cache pricing. Cached input tokens cost less than uncached ones, so cost can fall by less than tokens do.
*   Results for small agents (1 or 2 servers) are reported, with no target.
*   Guards: run success rate and grader pass rate stay within 2 points of the baseline. Turns and duration per run rise by no more than 15%. Tool-call denial and error rates are watched.
*   The baseline is 2 weeks of `inference_usage` from before the upgrade, plus the comparison run before release. The review takes place 30 days after the upgrade.

### Non-Goals

*   The other levers in Uber's post: cache lifetimes, compaction, model routing, reasoning effort, spend tiers, analysis of session anti-patterns and the context graph.
*   Changes to prompt caching.
*   Searching tool descriptions.
*   Pre-built `aifx` skills for individual servers.
*   Checking tool arguments at the gateway.
*   A per-agent switch back to per-server MCP entries.
*   Any change for human and external MCP clients. They keep the per-server routes.
*   MCP resources and prompts.

---

## User Stories

### Primary User Stories

**As an** agent owner,  
**I want** my agent's runs to start without every tool schema in their context,  
**So that** a larger grant does not make every request cost more.

**Acceptance Criteria:**
*   [ ] Every run gets one MCP entry named `omni` and no per-server entries.
*   [ ] `omni` offers three tools: `list_tools`, `get_tool_schema` and `invoke_tool`.
*   [ ] The capabilities brief lists the agent's granted servers with their descriptions and says the list was fixed when the run started.
*   [ ] A run whose agent has no MCP grants still gets `omni`, and `list_tools` returns no tools.

---

**As an** agent,  
**I want to** list my tools, read one tool's schema and call the tool,  
**So that** I load only what the task needs.

**Acceptance Criteria:**
*   [ ] `list_tools` returns the server, tool name and a one-line description for each granted tool, and nothing else.
*   [ ] A delegated run lists only the tools that both the agent and the delegator may use.
*   [ ] `get_tool_schema` returns one tool's input schema and full description.
*   [ ] `invoke_tool` takes the server, the tool, the arguments and an optional list of fields.
*   [ ] A call to a tool the agent is not granted is denied, and the denial gives the policy reason.
*   [ ] A grant change reaches `list_tools` and `invoke_tool` within the policy bundle poll interval, about 30 seconds.
*   [ ] An error from the upstream server reaches the agent with the upstream server's message.

---

**As an** agent with a sandbox,  
**I want to** call a tool from Bash and keep the result in a file,  
**So that** I filter large results with shell tools instead of reading them into my context.

**Acceptance Criteria:**
*   [ ] `aifx mcp list`, `aifx mcp schema <server> <tool>` and `aifx mcp call <server> <tool>` work in every sandbox built on a base image that includes `aifx`.
*   [ ] `aifx mcp call` writes the result to a file and prints the file's path, its size and the result's top-level shape.
*   [ ] `--stdout` prints the result instead of writing a file.
*   [ ] `--fields` keeps only the listed JSON paths of a JSON result.
*   [ ] An error or a denial goes to standard error with a non-zero exit code, and no file is written.
*   [ ] Images and other non-text content go to separate files.
*   [ ] `aifx` handles no credential. The platform attaches the run's identity.
*   [ ] The capabilities brief mentions `aifx` only when the run's sandbox image includes it.

---

**As a** tenant administrator,  
**I want to** decide for each MCP server whether commands in a sandbox may call it,  
**So that** scripted calls reach only the servers I trust with them.

**Acceptance Criteria:**
*   [ ] An `MCPServer` has `sandboxAccess`, either `deny` or `allow`, and the default is `deny`.
*   [ ] The gateway refuses a call from a sandbox to a `deny` server on every MCP route.
*   [ ] `aifx mcp list` shows only `allow` servers.
*   [ ] The sandbox gets a network path to the tool gateway only in tenants that have at least one `allow` server it can reach.
*   [ ] The global kora MCP server stays `deny`.

---

**As an** operator,  
**I want** each tool call on the run page to show its server and tool,  
**So that** a run's record stays as clear as it is today.

**Acceptance Criteria:**
*   [ ] The run page shows each `invoke_tool` call as the server and tool it called.
*   [ ] Each call from a sandbox records a run event with the server, tool, decision, duration and size.
*   [ ] Graders read `invoke_tool` calls as the server and tool they called.

### Secondary User Stories

**As a** platform operator,  
**I want to** know before upgrading what changes for existing agents,  
**So that** I can fix prompts and check the results.

**Acceptance Criteria:**
*   [ ] The release notes say that every agent moves to `omni` on upgrade and that rolling back means reverting the release.
*   [ ] A check lists the agent system prompts that name a tool as `mcp__<server>__<tool>`.
*   [ ] The comparison run before release is published with the ADR.

---

## Proposed Solution

### High-Level Approach

The tool gateway gets one more MCP route, `POST /v1/mcp`, called Omni MCP. It serves three tools over the same policy checks and the same upstream proxy as the per-server routes. The session-manager gives every run one MCP entry, `omni`, in place of the per-server entries. The capabilities brief names the agent's granted servers. In a sandbox, `aifx` calls the same route. A new `MCPServer` field, `sandboxAccess`, decides which servers accept calls from a sandbox.

### User Experience

#### User Flow

1.  A run starts. The brief names the granted servers and says how to list their tools.
2.  The agent calls `list_tools`, or runs `aifx mcp list` in the sandbox, and gets tool names with one-line descriptions.
3.  The agent fetches the schema of the tool it chose.
4.  For a small result, the agent calls `invoke_tool`. For a large one, it runs `aifx mcp call` in the sandbox, which writes the result to a file, and then reads only the lines it needs with `grep` or `jq`.

A tenant administrator sets `sandboxAccess: allow` on the `MCPServer` resources whose tools may be called from a sandbox.

### Key Components

*   **Omni MCP:** the `POST /v1/mcp` route on the tool gateway, with `list_tools`, `get_tool_schema` and `invoke_tool`.
*   **`aifx`:** a command-line client of Omni MCP, built into the sandbox base image.
*   **`sandboxAccess`:** a field on `MCPServer` that the gateway enforces for callers in a sandbox.
*   **Capabilities brief:** gains a section naming the granted servers and, where it applies, `aifx`.
*   **Run record:** the run page and graders unwrap `invoke_tool`, and the gateway records calls made from a sandbox.

---

## Scope

### In Scope

*   The Omni MCP route and its three tools.
*   Every run using `omni` in place of per-server entries.
*   The servers section of the capabilities brief.
*   `aifx` in the sandbox base image.
*   `sandboxAccess` and the network path from the sandbox to the tool gateway.
*   Optional field trimming on `invoke_tool` and `aifx`.
*   A cap on the size of each result.
*   Run events for calls from a sandbox, and the run page and graders unwrapping `invoke_tool`.
*   The comparison run before release and the check for prompts that name tools.

### Out of Scope

*   The items under Non-Goals.

### Future Considerations

*   Omni tool descriptions that carry the server names, and `notifications/tools/list_changed` when a grant changes.
*   Searching tool descriptions, if real grants grow to hundreds of tools.
*   Pre-built `aifx` skills for the most-used servers, like the code-mode skills Uber ships.
*   `sandboxAccess` shown in the MCP catalog UI.
*   `allow` for the global kora MCP server.

---

## Requirements

### Functional Requirements

**Must Have (P0):**
*   [ ] `POST /v1/mcp` offers `list_tools`, `get_tool_schema` and `invoke_tool`, and checks every call against `mcp:<server>:<tool>:use`.
*   [ ] Each run's MCP configuration holds the runtime MCP server and `omni` only.
*   [ ] The capabilities brief lists the granted servers when the run starts.
*   [ ] `aifx` is in `kora-sandbox-base` at `/usr/local/bin/aifx`.
*   [ ] `sandboxAccess` defaults to `deny`, and the gateway enforces it from the caller's token.
*   [ ] The gateway forwards the caller's identity only to `kora-system` servers that set `callerIdentity: forward`, through `invoke_tool` as through the per-server routes.
*   [ ] Each result has a size cap.
*   [ ] The run page and graders show `invoke_tool` calls as the server and tool they called.
*   [ ] The gateway records one run event for each call from a sandbox.

**Should Have (P1):**
*   [ ] `invoke_tool` takes an optional `fields` list, and `aifx mcp call` takes `--fields`.
*   [ ] A check lists the agent system prompts that name tools as `mcp__<server>__<tool>`.

### Non-Functional Requirements

**Performance:**
*   `list_tools` and `get_tool_schema` read the gateway's catalog and the in-process policy, with no call to an upstream server.

**Security:**
*   No new place stores permissions. The gateway checks every call.
*   `aifx` is a convenience, not a security boundary. The gateway takes the sandbox check from the caller's token, never from anything `aifx` sends.
*   A tenant with no `allow` server keeps today's sandbox network lockdown.

**Reliability:**
*   `/v1/mcp` stays backward compatible with older `aifx` builds.

**Scalability:**
None at this time.

**Observability:**
*   The gateway's call spans carry the run ID and where the call came from.

---

## Dependencies

### Internal Dependencies

*   The tool gateway's catalog and in-process policy checks ([MCP / Tool Gateway](mcp-tool-gateway.md)).
*   The per-run sandbox identity and its `run_id` claim ([delegated agent identity ADR](../adr/2026-07-23-delegated-agent-identity.md)).
*   The sandbox base image and its version label ([Bundled Sandbox Images](bundled-sandbox-images.md)).
*   The capabilities brief in kora-agents.
*   `inference_usage` for the success metrics ([Agent Token Breakdown and Spend Card](agent-token-breakdown-and-spend-card.md)).

### External Dependencies

None at this time.

---

## Risks and Mitigations

| Risk | Impact | Probability | Mitigation |
|------|--------|-------------|------------|
| Every existing agent changes behaviour on upgrade, and rolling back means reverting the release | High | High | Run the comparison on every runtime before release. The comparison decides whether the per-server entries can go. |
| Small agents pay for extra round trips | Low | High | Report small agents separately. |
| Codex and OpenCode handle the extra step worse than Claude Code | High | Medium | The comparison covers all three runtimes, with repeat runs. |
| Prompts that name `mcp__<server>__<tool>` break | Medium | Medium | Scan for such prompts and list them in the release notes. |
| Badly formed arguments reach upstream servers because nothing checks them before the call | Medium | Medium | The upstream server's error goes back to the agent unchanged. Watch the denial and error rates. |
| Calls from a sandbox reach a server that can change things | High | Low | `sandboxAccess` defaults to `deny`, and each server's owner opts in. |

---

## Alternatives Considered

### Alternative 1: Turn Harness Tool Search Back On

**Description:** Keep the per-server entries and let Claude Code load schemas on demand.

**Why not chosen:** It helps Claude Code only, the Bedrock path rejects it, and it gives none of the benefits of files and filtering.

### Alternative 2: Omni Beside Per-Server Entries, With a Switch per Agent

**Description:** Keep per-server entries as the default or as a hidden fallback, and let each agent choose.

**Why not chosen:** Agents that are never switched get no benefit, and a second mode stays to be supported. The comparison before release does the job a fallback would do.

### Alternative 3: Omni Only, With No CLI

**Description:** Ship Omni MCP and leave `aifx` out.

**Why not chosen:** Large results would still pass through the model's context, which is where code mode saves the most.

---

## Open Questions

1.  **Which tasks make up the comparison run before release?**
    *   **Status:** Open
    *   **Owner:** Platform team

---

## Timeline and Milestones

### Phases

**Phase 1: Gateway and CLI**
*   `POST /v1/mcp`, field trimming, the result size cap and run events for calls from a sandbox.
*   `sandboxAccess`, the sandbox network path and `aifx` in the base image.

**Phase 2: Comparison**
*   The runtime comparison on a test build that gives runs `omni`.
*   Kora's version of Uber's code-mode table, with repeat runs.

**Phase 3: Switch**
*   Runs get `omni` only, the brief lists servers, and the run page and graders unwrap `invoke_tool`.
*   The prompt check and release notes.

**Phase 4: Review**
*   The 30-day review against the success metrics.

### Key Milestones

*   [ ] PRD Approved
*   [x] ADR Created
*   [ ] Comparison published
*   [ ] Release

---

## Appendix

### Related Documents

*   [Omni MCP and aifx ADR](../adr/2026-12-01-omni-mcp-and-aifx.md)
*   [MCP / Tool Gateway](mcp-tool-gateway.md). This PRD replaces its FR-12 and its section 4 (Agent MCP Provisioning) for agent runs: a run gets `omni`, not an entry for each configured tool source. Human and external clients keep the per-server routes.
*   [Sandbox Environments](sandbox-environments.md)
*   [Bundled Sandbox Images](bundled-sandbox-images.md)

### References

*   [Uber Engineering: efficient software factory](https://www.uber.com/us/en/blog/efficient-software-factory/)
*   [Uber Engineering: Designing MCP Gateway](https://www.uber.com/us/en/blog/designing-mcp-gateway/)

### Glossary

*   **Omni MCP:** the `POST /v1/mcp` route on the tool gateway and its three tools.
*   **`aifx`:** the command-line client of Omni MCP in the sandbox. The name and the `mcp` command group follow Uber's tool.
*   **Schema overhead:** the tokens that a run's granted tool schemas add to each model request.
*   **Call from a sandbox:** a call whose token is the run's per-run sandbox identity.
*   **Code mode:** calling tools from code or the shell and keeping their results out of the model's context.
