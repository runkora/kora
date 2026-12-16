# MCP tool gateway

The tool-gateway authorizes each MCP tool call against a per-tool scope, then proxies it to the registered MCP server. The agent holds no credential and can invoke only the tools it is granted.

![MCP tool gateway](../diagrams/mcp-tool-gateway.svg)

## Two-layer authorization

An MCP call is authorized twice. The pod's `opa` sidecar authorizes the route at the coarse scope `mcp:invoke`, and a deny stops the call in the pod. The tool-gateway then authorizes the specific tool at `mcp:<server>:<tool>:use` before forwarding. Default-deny is structural: a tool outside the caller's grants is absent from `tools/list` and denied on call.

The proxy evaluates policy locally against OPA bundles polled from policy-service. Authorization makes no per-call hop.

## Two modes

The tool-gateway is one image in two modes.

- **Proxy.** The per-tool PEP and MCP proxy. It authorizes each `tools/call`, serves a filtered `tools/list`, and forwards allowed calls to the backing server.
- **Publisher.** The introspection role. It introspects each backend (`initialize` plus `tools/list`) at start, on each registry reload and every `reintrospectIntervalSeconds` when the server sets it. The publisher upserts the discovered tools to the `mcp_tools` catalog in Postgres, and registers the route and tool scopes with policy-service.

## Backends

Backends are MCP servers declared as `MCPServer` custom resources. The operator aggregates every `MCPServer` across namespaces into the `servers.json` registry the gateway mounts and hot-reloads. `kora-mcp` is the platform MCP server, registered globally, providing agent access to manage and set up the runkora platform. Each tenant MCP server is declared in the tenant's namespace, and the tool-gateway governs any custom or open source MCP with the same authorisation and scope registration. The proxy reaches an in-cluster backend over streamable-http on the spire-mTLS mesh, and an external one over HTTPS through an operator-rendered ServiceEntry. The caller identity (platform JWT of the user) is forwarded to a backend only when that server opts in for `callerIdentity: forward` and is registered globally. A forwarded token lets the backend act on behalf of the user by impersonation. For a delegated run the run's delegation token is forwarded with it. A server that declares `spec.auth` receives static credential headers instead, read from the operator-rendered `kora-mcp-server-secrets` Secret on every introspection and tool call ([static credentials ADR](../adr/2026-10-22-mcp-server-static-credentials.md)). A GitHub `Integration` projects its MCP server with `spec.auth.connection` instead. For that server the proxy and the publisher ask the egress gateway for a token minted from the integration's connection, through `POST /api/v1/internal/connections/{name}/token` on the egress gateway's admin listener, and send it as `Authorization: Bearer <token>` ([integrations ADR](../adr/2026-12-01-integrations-contract-and-projection.md), section 8). Every backend receives the run an agent calls from in the `X-Kora-Run-Id` header ([event spine ADR](../adr/2026-11-06-event-spine.md), section 7). The gateway follows no redirects from a backend.

`kora-mcp` reads the caller's tenant's events from `kora-events`:

- `events.list` lists events with the same filters as `GET /v1/events` and needs `events:read`.
- `events.get` returns one event and needs `events:read`.
- `events.types` lists the event types, or returns the schema of one type.

`kora-mcp` reads integrations and the people behind trigger-started runs:

- `integrations.list` and `integrations.get` read the tenant's integrations from `kora-agents` and need `platform:integrations:read`.
- `analytics.started_by` reads the model usage of trigger-started runs for each linked person from the inference gateway and needs `platform:analytics:read`.
- The `mine` argument of `runs.list` keeps runs the caller created or an integration started for the caller.
- The `started_by_user` argument of `runs.list` keeps runs started from an integration by a user id, or by the caller for `me`.
- The `sender_user` argument of `triggers.deliveries.list` keeps deliveries from a user id, or from the caller for `me`.

`kora-mcp` reads skill Marketplaces and skills from `skills-service`, and manages skill bundles there:

- Every skills tool forwards the caller's token, and `skills-service` checks the scope: the read tools need `skills:read`.
- `skills.marketplaces.list` lists the tenant's Marketplaces.
- `skills.list` lists skills across Marketplaces, filtered by `marketplace` or `search` and paged with `offset` and `limit` (default 10, at most 20, below the 100 `skills-service` allows so a page stays under the response cap).
- `skills.get` returns one skill's metadata, its SKILL.md and the list of its supporting files. It refuses empty, `.` and `..` path segments.
- `skills.bundles.list` lists bundle summaries (slug, name, source, skill count) with the total. `kora-mcp` fetches all bundles and pages them itself, unlike `skills.list`: `limit` defaults to 20 and is at most 100, and `offset` defaults to 0. `skills.bundles.get` returns one bundle with its skills.
- `skills.bundles.create`, `skills.bundles.update` and `skills.bundles.delete` write bundles and need `skills:bundles:write`. A bundle holds at least one skill, so `create` and a `skills` replacement refuse an empty list. `skills-service` refuses changes to a bundle declared by a `SkillBundle` resource, and the tool returns that error.

## ADRs

[mcp-tool-gateway](../adr/2026-06-29-mcp-tool-gateway.md), [scope-gated-tool-exposure-via-mcp](../adr/2026-03-05-scope-gated-tool-exposure-via-mcp.md), [integrations-contract-and-projection](../adr/2026-12-01-integrations-contract-and-projection.md).

## See also

- [Connectivity](connectivity.md) for the MCP call sequence.
- [Event spine](event-spine.md) for the event log behind the events tools.
