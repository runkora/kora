# Omni MCP and aifx

**Status:** Proposed
**Date:** 2026-12-01
**Deciders:** Platform Team 
**Technical Story:** [Omni MCP and aifx PRD](../prd/omni-mcp-and-aifx.md). Amends [2026-06-29: MCP / Tool Gateway](2026-06-29-mcp-tool-gateway.md), [2026-06-29: MCP Server Registration & Introspection](2026-06-29-mcp-server-registration-and-introspection.md), [2026-09-18: Authenticated Sandbox Exec and Runner Isolation Parity](2026-09-18-sandbox-exec-trust-boundary.md) and [2026-10-07: Bundled Sandbox Images](2026-10-07-bundled-sandbox-images.md).

---

## Context

The tool gateway mounts one MCP route per server, `POST /v1/mcp/<server>` (`backend/internal/toolgateway/mcp_controller.go`). It introspects each `MCPServer` into its Postgres catalog with descriptions and input schemas, and it publishes `mcp:<server>:<tool>:use`. It checks every `tools/call` in process against the OPA bundle and filters `tools/list` with a policy query. An agent's tools come from the builder's Tools & access step and become its grant. A delegated run gets the grant intersected with the delegator's access.

At run start, the session-manager writes one HTTP MCP entry per granted server (`acpGatewayServers` in `acp_profile.go`). The harness loads every tool schema from every entry and sends them with every model request. Claude Code's tool search is off (`ENABLE_TOOL_SEARCH=false`) because the Bedrock path rejects `tool_reference`. Every tool result enters the context in full.

The sandbox runs every shell command for a run. Its egress reaches only DNS, istiod, identity, the policy service and the egress gateway (`sandbox-egress-to-gateway` in `tenant_netpol.go`), and the egress gateway strips the platform token. The sandbox therefore cannot reach the tool gateway. Its identity-proxy attaches the run's tokens. A per-run sandbox SVID becomes the agent principal with `spiffe_id` and `run_id` claims (`backend/internal/platform/token/xfcc.go`).

This decision touches all three questions:
- **What can it access?** Grants and per-tool checks do not change. A new `MCPServer` field, `sandboxAccess`, narrows which servers accept calls from a sandbox.
- **How does it connect?** A run reaches MCP through one entry, `omni`. The sandbox gains one in-mesh destination, the tool gateway, only where a tenant allows it.
- **Who is this agent?** No new identity. A sandbox call is identified by the run's existing sandbox SVID, and `aifx` holds no credential.

### Background

Uber's [efficient software factory](https://www.uber.com/us/en/blog/efficient-software-factory/) post reports 50K to 70K tokens of tool schemas sent on every turn with over 100 tools installed. Its [MCP gateway](https://www.uber.com/us/en/blog/designing-mcp-gateway/) post describes the answer: Omni MCP, one endpoint that serves tools on demand, and code mode, the `aifx` CLI that writes results to files. The code-mode savings in the first post (55% to 71%, and about 100% on one wide query) come from five queries in one session, and it reports no repeat runs. This ADR adopts only these two pieces.

### Problem Statement

Give each run a small, fixed MCP tool surface whatever the size of its grant, and let a run with a sandbox call tools from the shell while keeping results out of its context, without changing the grant model or where policy is enforced.

### Goals

- A run's first request carries no per-tool schemas.
- An agent lists, inspects and calls only the tools its run may use.
- An agent in a sandbox calls a tool with `aifx` and keeps the result in a file.
- Human and external MCP clients see no change.

### Non-Goals

- Uber's other cost levers, tool search, per-server `aifx` skills, argument checks at the gateway, a per-agent switch back to per-server entries, and MCP resources and prompts.

---

## Decision Drivers

- The tool gateway is the only MCP enforcement point. A second one could disagree with it.
- No new component may hold the caller's full-power token (gateway ADR, Decision 4).
- Sandbox code can do anything `aifx` can do, so a control must hold for a raw HTTP request.
- Tenants with no reason to open the sandbox keep today's lockdown.
- Agent-readable text uses the product name ([white-labelling-theme](2026-10-12-white-labelling-theme.md), Decision 5).
- Claude Code, Codex and OpenCode all have to work.

---

## Considered Options

### Decision Summary

The first column gives the chosen option. The alternatives lost for the reasons in the last column.

| Decision | Kora practice today | Alternatives | Why this option |
| --- | --- | --- | --- |
| **Catalog** stays the source of truth. The agent pulls tools on demand. | The gateway introspects each `MCPServer` into Postgres and publishes `mcp:<server>:<tool>:use`. | Read upstream `tools/list` live. | Scopes, the policy filter and schemas already read the catalog. Live reads add an upstream call per list. |
| **Permissions:** no new store. | Tools & access, then the agent's grant, the OPA bundle and the gateway's in-process check. | A store the operator checks on each call. | One check point. The operator is setup only. |
| **Omni in the tool gateway at `POST /v1/mcp`** (1A). | One MCP enforcement point. The caller's token goes only to `kora-system` `forward` servers. | 1B: a separate service. 1C: `/v1/mcp/omni`. | Reuses the check and proxy, adds no holder of full-power tokens, and the bare path cannot clash with a server name. |
| **`list_tools`, `get_tool_schema`, `invoke_tool`** (2A). | Each per-server `tools/list` returns full schemas. | 2B: Uber's discover and search tools. 2C: one list with prefixed names. | Names first, one schema on demand. Grants are explicit and small, so search adds nothing. 2C reloads every schema. |
| **Server and tool as separate arguments.** | Plain tool names, one scope path per call. | `<server>__<tool>` names. | Keeps the exact match with `mcp:<server>:<tool>:use`. |
| **Server names in the brief, tools from `list_tools`** (3C). | The brief is fixed at run start. Grants reach the gateway within the bundle poll, about 30 seconds. | 3A: full list in the prompt. 3D: `list_changed` (follow-up). 3E: a workspace file. 3F: a pushed message. 3G: harness tool search. | No live cost, and tools stay current. 3G helps Claude Code only and is blocked on Bedrock. |
| **Every run gets `omni`, plus `aifx` with a sandbox. Per-server entries go** (4A). | One MCP entry per granted server per run. | 4B: a hidden fallback. 4C: a per-agent switch. | Only a default reaches every agent. The comparison before release replaces a fallback. |
| **Direct mesh path to `kora-tool-gateway:8096`** (R1). | The egress gateway strips the platform token, and sandbox egress cannot reach platform services. | R2: through the egress gateway. R3: a relay through the agent pod. | Puts no full-power token anywhere new. R2 and R3 give sandbox code the same reach. |
| **`sandboxAccess` on `MCPServer`, default `deny`** (G1). | Server settings (`callerIdentity`, `auth`) live on the CRD, set by the owner. | G0: none. G2: a per-tool `:cli` scope. G3: G1 and G2. G4: no CLI. | The owner decides once, and the token enforces it against any process. G2 denies every delegated run. |
| **`aifx` speaks MCP JSON-RPC to `/v1/mcp`** (T1). | One stateless MCP surface. | T2: REST routes. | One surface and one check. |
| **`aifx` built into `kora-sandbox-base`** (D1). | `sandbox-exec` ships in the base, and images carry its version label. | D2: an init container. D3: installed at run time. | A proven pattern. The label tells the brief which images have `aifx`. |
| **Output on the sandbox's disk or working folder** (O2). | HOME and TMPDIR are on the sandbox's disk. An agent's runs share its workspace volume. | O1: the shared workspace. O3: standard output. | Per run and bounded. O3 floods the context. |
| **Optional `fields` trimming** (P2). | Results pass through unchanged. | P1: none. P3: a projection field in every schema. | Additive. P3 changes what external clients see. |
| **Unwrap `invoke_tool`, and one run event per sandbox call** (V2). | A run's history is its kora-agents run events. Tool calls are not spine events. | V1: unwrap only. V3: record every call. A spine event through `PublishOnce`. | Only the gateway sees sandbox calls. V3 records Omni calls twice, and the spine feeds triggers. |
| **No argument checks** (AV2). | The gateway authorises the tool, not its arguments. | AV1: check and reject. AV3: check and warn. | Keeps the gateway out of argument semantics and never rejects a valid call over a wrong schema. Cost: Negative 5. |
| **Names: `aifx mcp`, `omni`, `sandboxAccess`.** | Agent-readable text uses the product name, and lint rejects `kora`. | A CLI named `kora` or `omni`. A product-named entry. `cliAccess`. | Brand-neutral and the same in every deployment. |
| **Metrics: first-request prompt tokens, cost per run, guards.** | `inference_usage` records tokens, cost, model and `run_id` per request. | Uber's 52%. Cost per run only. | Measures exactly what changes. Uber's 52% covers its whole programme. |

---

## Decision

**Chosen options:** the first column of the Decision Summary.

### Omni MCP Route

`POST /v1/mcp` is a new route on `MCPController`, behind the same middleware as the per-server route: platform JWT, delegation verification and the `mcp:invoke` route scope, whose `/v1/mcp` prefix already covers it. It is stateless, and its `tools/list` returns three tools whose descriptions use the product name.

| Tool | Arguments | Result |
| --- | --- | --- |
| `list_tools` | `server` (optional) | Server, tool and the description's first sentence (at most 200 characters) for each tool the caller may call |
| `get_tool_schema` | `server`, `tool` | The full description and input schema |
| `invoke_tool` | `server`, `tool`, `arguments`, `fields` (optional) | The upstream `tools/call` result |

- `list_tools` reads the catalog through the same policy query as `tools/list`, with the delegated intersection, and never calls upstream.
- `get_tool_schema` runs the per-tool check first, so it never discloses a schema the caller may not use.
- `invoke_tool` runs the per-tool check, then calls `proxy.CallTool` as `handleToolsCall` does. The `callerIdentity: forward` rule lives in the proxy and applies unchanged.
- A denial returns `-32001` with the OPA reason. An unknown server or tool returns `-32602`. An `isError` result comes back unchanged. An upstream JSON-RPC error comes back with its message, prefixed with the server and tool.
- The tool and argument names are a contract with shipped `aifx` builds, so changes are additive only.

### Run Configuration and Brief

`acpGatewayServers` writes one entry, `omni`, at `<gateway>/run/<run>/v1/mcp`, beside `kora-runtime-mcp`. Tools appear as `mcp__omni__<tool>`. `ENABLE_TOOL_SEARCH` stays `false`.

`renderCapabilitiesBrief` gains an MCP section. It lists each granted server with its `MCPServer` description, says the list was fixed at run start, and points to `list_tools` for the current tools. It mentions `aifx` and the servers it reaches only when at least one granted server is `allow` and the environment's `io.runkora.sandbox.base` label is at or above the first base that ships `aifx`. Descriptions and `sandboxAccess` come from the gateway's `GET /servers`, through a typed client. If that read fails, the brief lists names only.

### aifx

`aifx` (`backend/cmd/aifx`) is installed in `kora-sandbox-base` at `/usr/local/bin/aifx`. It holds no credential, because the sandbox identity-proxy attaches the run's tokens. kora-agents sets `AIFX_GATEWAY_URL` in the sandbox pod spec.

- `aifx mcp list [<server>]`, `aifx mcp schema <server> <tool>` and `aifx mcp call <server> <tool> [--args JSON|-] [--fields PATHS] [--stdout]` call the three tools.
- `call` writes the result to `$TMPDIR/aifx/`, or to `aifx/` in the working folder when `sandboxMount` is on. It prints a receipt with the path, the size and the top-level shape, for example `object{total_count, items[312]}`.
- Non-text content goes to separate files. `--stdout` prints small results instead.
- An error or a denial goes to standard error with no file. The exit code is 1 for a tool or upstream error, 2 for a usage error and 3 for a denial.

`aifx` is a convenience, not a security boundary.

### sandboxAccess and the Network Path

`MCPServerSpec` gains `sandboxAccess`, `deny` (default) or `allow`. A call from a sandbox is one whose token carries a sandbox SVID's `run_id` claim. For such a call, on `/v1/mcp` and on every `/v1/mcp/<server>`, a `deny` server is hidden from lists, and calls and schema reads return `-32001` "server not available from the sandbox". In v1, reconcile rejects `allow` combined with `callerIdentity: forward`, so the global kora MCP server stays `deny`.

The operator adds `kora-system` `app=kora-tool-gateway` TCP 8096 to `sandbox-egress-to-gateway`, and the tool gateway to the sandbox egress Sidecar. It does this only in tenants that can reach at least one `allow` server, and it reconciles when an `MCPServer` changes. The chart already admits tenant namespaces on 8096. The gateway takes the run from the `run_id` claim through `ActingRunID`.

### Results and Recording

- The tool gateway's config gains `omni.maxResultBytes`, default 8 MiB, for `/v1/mcp`. A larger result fails with an error that names the cap.
- `fields` paths join keys with `.`, and `[]` maps over an array: `items[].id`. Trimming keeps the listed paths in their structure. It applies to `structuredContent`, or else to text items that parse as JSON. Anything else passes through.
- The run page's `tool-activity.ts` and the graders' state show `invoke_tool` as its server and tool.
- For each call from a sandbox, the gateway asynchronously appends one run event, `mcp_tool_call`, with the server, tool, decision, duration and size. It goes through the kora-agents route `POST /internal/runs/{id}/tool-calls`, which accepts only the tool gateway's identity. A failed write is logged and counted and never fails the call.
- Gateway spans gain `kora.run.id` and `kora.mcp.origin` (`agent`, `sandbox` or `external`).
- The loop breaker compares name and input, so it covers `invoke_tool` and `aifx` unchanged.

---

## Consequences

### Positive

- A run's MCP surface is three schemas, whatever its grant.
- Large results stay in files, and only the lines the agent reads enter its context.
- One enforcement point serves the per-server routes, Omni and `aifx`.
- Tenants that allow no server keep today's sandbox lockdown.

### Negative

1. **Every existing agent changes on upgrade.** There is no fallback, and rolling back means reverting the release.
2. **Small agents pay extra round trips.** Up to two more turns the first time they use a tool.
3. **Codex and OpenCode are untested with the indirection.** Models may guess arguments, and Uber publishes no quality numbers.
4. **Prompts that name `mcp__<server>__<tool>` break.**
5. **No argument checks before the call.** Badly formed arguments reach upstream servers, error quality varies by server, and the `get_tool_schema` round trip stays.
6. **The run page and graders must unwrap `invoke_tool`.** `aifx` calls appear as Bash, with `mcp_tool_call` beside them.
7. **The forward-identity rule runs through a new route.** It must hold for `invoke_tool` exactly as on the per-server routes.

### Neutral

- Per-server routes stay for human and external clients.
- The bundle poll still bounds how fast grant changes apply.
- Images on an older base have no `aifx` until rebuilt, and the brief omits it for them.

---

## Amends

These texts change when this ADR is accepted, together with each ADR's status and index row.

- **[MCP / Tool Gateway](2026-06-29-mcp-tool-gateway.md), Decision 5 and summary row 5:** "no aggregate endpoint" and "one MCP entry per server" now apply to human and external clients only. Agent runs use `POST /v1/mcp` through one entry, `omni`. The note that multi-server agents connect to the global `kora` server only is superseded. Decisions 1 to 4 stay.
- **[MCP Server Registration & Introspection](2026-06-29-mcp-server-registration-and-introspection.md), `MCPServerSpec`:** gains `sandboxAccess`, which reconcile rejects as `allow` together with `callerIdentity: forward`.
- **[Authenticated Sandbox Exec](2026-09-18-sandbox-exec-trust-boundary.md), Context:** `sandbox-egress-to-gateway` also allows the tool gateway on 8096 in tenants with a reachable `allow` server.
- **[Bundled Sandbox Images](2026-10-07-bundled-sandbox-images.md), Context:** `kora-sandbox-base` also carries `/usr/local/bin/aifx`.

---

## Implementation

### Migration Path

1.  **Gateway and CLI:** `/v1/mcp`, `fields`, the size cap, `sandboxAccess`, the network path, `aifx`, `mcp_tool_call` and the span attributes. Runs keep per-server entries.
2.  **Comparison:** a test build that writes `omni`, compared on every runtime. This is the gate for removing per-server entries.
3.  **Switch:** runs get `omni` only, the brief changes, the run page and graders unwrap, and the release notes list prompts that name `mcp__<server>__`.
4.  **Review:** 30 days after the release.

### Tests

| Area | Test |
| --- | --- |
| Runtimes (the gate) | A fixed task set on Claude Code, Codex and OpenCode, with per-server entries and with `omni` plus `aifx`, repeated. Compare success, turns, tokens and cost. |
| Policy | Lists show only allowed tools. Ungranted calls and schema reads are denied. Server-wide grants expand. Delegated runs get the intersection. Tenants are isolated. |
| Forward identity | Through `invoke_tool`, tokens reach only `kora-system` `forward` servers. |
| Sandbox | Calls carry the run's identity. A `deny` server is refused on every route, with or without `aifx`. Tenants without an `allow` server have no path. Runs without a sandbox work. |
| Grant changes | An added or removed grant applies within the bundle poll. |
| Errors and results | Upstream errors reach the agent. The cap and `fields` behave as specified. `aifx` writes no file on error. Older `aifx` builds still work. |
| Recording | The run page and graders show server and tool. Each sandbox call records one `mcp_tool_call`. A failed write does not fail the call. |

---

## Validation

### Success Metrics

The targets are the [PRD's success metrics](../prd/omni-mcp-and-aifx.md#success-metrics), with the model held fixed:
- First-request prompt tokens fall by at least 70% of the measured schema overhead, for agents whose overhead is at least 5,000 tokens. Omni's three tool schemas take at most 1,000 tokens.
- Cost per run falls by at least 30% for agents with at least 3 servers or 30 tools. Cost is measured as billed, including prompt-cache pricing, so it can fall by less than tokens do.
- Success, grader pass rate, turns and duration stay within their guards.

The comparison in step 2 also replicates Uber's code-mode table, with repeat runs, and is published with this ADR.

### Monitoring

`inference_usage`, the run outcome metrics, gateway spans by `kora.mcp.origin`, and `mcp_tool_call` events.

---

## Related Decisions

- [delegated-agent-identity](2026-07-23-delegated-agent-identity.md) - Run-bound delegation and `run_id` checks
- [acp-agent-harness-protocol](2026-11-07-acp-agent-harness-protocol.md) - Run MCP configuration
- [sandbox-workspace-mount](2026-10-08-sandbox-workspace-mount.md) - The sandbox working folder
- [agent-run-guardrails](2026-09-29-agent-run-guardrails.md) - The loop breaker
- [agent-token-breakdown-and-spend-card](2026-06-23-agent-token-breakdown-and-spend-card.md) - Tokens and cost per run
- [graders](2026-11-19-graders.md) - Proposed. Should include `mcp_tool_call` and unwrap `invoke_tool`

---

## References

- [Uber Engineering: efficient software factory](https://www.uber.com/us/en/blog/efficient-software-factory/) - Tool-schema overhead, the code-mode savings table and Uber's other cost levers
- [Uber Engineering: Designing MCP Gateway](https://www.uber.com/us/en/blog/designing-mcp-gateway/) - Omni MCP and the `aifx` CLI, whose name and `mcp` group this ADR follows
- [Model Context Protocol: tools](https://modelcontextprotocol.io/specification/2025-06-18/server/tools)

---

## Notes

Follow-ups: Option 3D, search for large grants, per-server `aifx` skills, `sandboxAccess` in the catalog UI, and `allow` for the global kora MCP server.

**Last Updated:** 2026-12-02
