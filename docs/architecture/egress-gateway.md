# Egress gateway

The egress-gateway brokers a sandbox's outbound calls to external systems and injects a just-in-time credential for the destination. The agent never handles the credential.

![Egress gateway](../diagrams/egress-gateway.svg)

## Two-layer authorization

An outbound call is authorized twice. The sandbox's `opa` sidecar authorizes the destination at `egress:<host>:connect` before the call leaves the pod, and Envoy forces it through the gateway as a CONNECT tunnel. The egress-gateway then authorizes `connection:<name>:<action>` against the matched tenant connection before opening it.

## Credential brokering

Once authorized, the gateway mints a scoped, short-lived credential or static secret for the destination and injects it on the outbound leg: a GitHub App installation token, a Kubernetes bearer token, or an API key. It strips the platform token first. The agent never sees the injected credential, and the upstream system stays the authority on what it permits. A host with no matching connection falls through to passthrough and gets no credential. Reachability was already gated at `egress:<host>:connect`.

## Connections

An external system is a tenant-namespaced `Connection` custom resource naming an adapter, a host, and a secret. The operator aggregates every connection and its secret across tenants into a ConfigMap and Secret the gateway mounts and hot-reloads. Adapters are the credential mechanisms: `github_app`, `kubernetes`, `apikey` and `slack_bot`. A `github_app` connection exists only as the child of a GitHub `Integration`, and a `slack_bot` connection only as the child of a Slack `Integration`. The aggregator leaves either with no `Integration` owner out of the registry. The `apikey` adapter injects a static secret for exactly the Connection's declared host, in one to eight configurable headers (`config.headers`, each a name and optional prefix, with `Authorization: Bearer <secret>` by default). The gateway deletes and then sets each header. It replaces a placeholder the agent sent and adds the header when the request has none. Authorization is coarse read or write by HTTP method. On a connection with `config.gitBasicUser`, a git fetch is read, a git push is write, and git requests carry the secret as HTTP Basic. Hosts without an `apikey` Connection stay on passthrough. Passthrough is not a registrable adapter. The gateway holds it itself, and the registry refuses a connection that names it. There is no database, and connections are GitOps resources.

## Minted tokens for kora components

The admin listener serves `POST /api/v1/internal/connections/{name}/token` to the tool-gateway and kora-triggers alone. It mints a token from the connection of an `Integration`. The tool-gateway sends it to the MCP server that the same `Integration` projects, and kora-triggers uses it to write feedback to the item that started a run. The `kora-egress-gateway-mint` AuthorizationPolicy admits only those two identities, and the edge does not route the path.

- The endpoint returns 404 for a connection the tenant does not have and 403 for a connection no `Integration` owns.
- A request may name `permissions`, such as `{"statuses": "write"}`. The GitHub App adapter asks GitHub for those permissions alone.
- Each caller mints only what it uses, and the endpoint refuses anything else with 403. The tool-gateway mints `github_app` connections with their whole ceiling. kora-triggers mints `slack_bot` connections, and `github_app` connections only with a non-empty `permissions` drawn from `statuses`, `issues` and `pull_requests` at `write`.
- It returns 409 when the adapter cannot mint a standalone token, a requested permission is above the connection's `permissions` ceiling, or the upstream refuses the permissions.
- The GitHub App adapter caches each token until one minute before it expires. The egress path never returns that token.
- The `slack_bot` adapter returns the bot token with no expiry. It serves no host and refuses every agent request.
- Agent calls to slack.com never reach a `slack_bot` connection.
- The gateway logs the caller, the tenant, the connection, the integration and the expiry of each mint, and never the token.

## ADRs

[jit-credential-brokering-egress-gateway](../adr/2026-06-06-jit-credential-brokering-egress-gateway.md), [connection-scope-qualifiers](../adr/2026-07-22-connection-scope-qualifiers.md), [credential-aware-outbound-gateway](../adr/2026-03-05-credential-aware-outbound-gateway.md), [envoy-ext-proc-sidecar-token-injection](../adr/2026-03-21-envoy-ext-proc-sidecar-token-injection.md), [integrations-contract-and-projection](../adr/2026-12-01-integrations-contract-and-projection.md), [integration-feedback](../adr/2026-12-05-integration-feedback.md).

## See also

- [Connectivity](connectivity.md) for the connector call sequence.
