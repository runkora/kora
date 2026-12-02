# Plane Integration

**Status:** Accepted  
**Date:** 2026-12-02  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integration providers PRD](../prd/integration-providers.md), Plane section. One declared `Integration` connects a tenant to one Plane workspace and provides its trigger source, its connection and its MCP server.

---

## Context

A Plane workspace reaches kora today through three hand-written resources: a `generic` `TriggerSource` with `verification: {method: hmac_sha256, header: X-Plane-Signature, encoding: hex}`, an MCP server with two Secret-backed headers, and a static API key. The generic adapter's `DeliveryID` is the SHA-256 of the body. Plane writes a new `delivery_id` into the body of each retry. Each retry is then a new delivery, and Plane triggers carry a `coalesce` window to avoid a second run. Plane payloads name people by user id only, and a run started from Plane shows "Plane" as its sender.

`ProviderPlane` exists in `backend/internal/triggers/models.go` only as a metrics label. [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) defines the `Definition` contract that GitHub and Slack implement, and [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md) defines account links and the run's sender.

Plane facts the decision rests on:

*   **Webhooks:** One webhook per workspace receives events from every project. Only workspace Owners and Admins create it, in the Plane UI. Plane generates the secret.
*   **Headers:** Each delivery carries `X-Plane-Delivery` (new on each attempt), `X-Plane-Event` (e.g. `workitem.updated`) and `X-Plane-Signature`, the hex HMAC-SHA256 of the raw body.
*   **Payload v2:** The body holds `version`, `delivery_id`, `event_id`, `entity_id`, `entity_type`, `event`, `webhook_id`, `workspace_id`, `data` and `previous_attributes`. `event_id` is the same on every retry of one event.
*   **Actor:** A v2 payload carries user ids only: `data.created_by_id`, `data.updated_by_id` and, on comment events, `data.comment.actor_id`. An unset id can arrive as the string `"None"`.
*   **API:** Plane Cloud serves the REST API at `https://api.plane.so`, and a self-hosted instance serves it on its own origin. An API token goes in `X-API-Key`.
*   **MCP:** Plane's MCP server takes `Authorization: Bearer <token>` and requires a non-secret `x-workspace-slug` header on every call. Plane Cloud hosts it at `https://mcp.plane.so/http/api-key/mcp`, and a self-hosted Commercial Edition serves it under `/mcp` on the instance origin.
*   **OAuth apps:** A Plane OAuth app signs a person in at `/auth/o/authorize-app/` and `/auth/o/token/` on the API origin. `GET /api/v1/users/me/` with scope `profile:read` returns the person's `id` and `display_name`, and no workspace. Community Edition has no OAuth apps.
*   **Members:** `GET /api/v1/workspaces/{slug}/members/` with a workspace token lists the workspace's members with `id` and `display_name`. Plane documents no verified-email flag on a member.

The contract cannot express Plane's MCP server. `Tools.DefaultCredential` sends one Secret value as `Authorization: Bearer`, and `MCPServer` header values come only from Secrets. Neither can carry the workspace slug.

---

## Decision Drivers

*   No new workload and no new credential adapter.
*   A retry of one Plane event is one delivery.
*   A run started from Plane names the Plane member, and the run of a linked person names that person.
*   A non-secret value is not stored in a Secret, and a credential is not stored in a ConfigMap.

---

## Considered Options

### Decision 1: The Credential

*   **Option A (chosen):** A static workspace API token from `plane.apiTokenRef`, projected as a `Connection` with the existing `apikey` adapter that sends `X-API-Key: <token>`.
*   **Option B (rejected):** A `plane_app` adapter that mints a 24-hour bot token from a Plane OAuth app installation with the `client_credentials` grant. It is a new adapter of the size of `github_app`. Whether Plane's MCP server accepts a bot token is unverified.

### Decision 2: The MCP Workspace Header

*   **Option A (chosen):** A definition returns non-secret static headers built from the spec, and `MCPServer` gains `spec.headers` for literal values. The definition also sets the header name and prefix of its MCP credential.
*   **Option B (rejected):** The admin declares `spec.tools.auth.headers` with the slug in a Secret. Every Plane integration would hand-write a second header and store a non-secret value in a Secret.
*   **Option C (rejected):** kora runs a Plane MCP server that adds the header. It is a new workload to build, ship and patch.

### Decision 3: Events

*   **Option A (chosen):** A dedicated `plane` adapter in the Plane integration package.
*   **Option B (rejected):** The `generic` adapter with a Plane config. Its delivery id is a body hash, and it cannot read a sender per event type.

### Decision 4: The Delivery Id

*   **Option A (chosen):** The body's `event_id`.
*   **Option B (rejected):** `X-Plane-Delivery`. Plane sends a new value on each retry.

### Decision 5: Checking the Linked Account's Workspace

*   **Option A (chosen):** Identity reads the workspace members with the workspace API token and links only a member.
*   **Option B (rejected):** Identity reads `GET /auth/o/app-installation/` with the person's token. It needs a further scope, and its answer for a person in several workspaces is unverified.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A.

### 1. Credential

The Plane definition projects a `Connection` with adapter `apikey`, config `{"headers": [{"name": "X-API-Key"}]}`, the Secret key `plane.apiTokenRef` and the base host `api.plane.so` or the host of `spec.endpoints.api`. The tool gateway mints nothing from this connection, and `Tools.MintsFromConnection` is false.

### 2. MCP Endpoint

The default MCP endpoint is `https://mcp.plane.so/http/api-key/mcp`, and an integration that sets `spec.endpoints.api` gets `<endpoints.api origin>/mcp/http/api-key/mcp`. A declared `spec.endpoints.mcp` replaces either default. The self-hosted default sends the token only to the origin that issued it.

### 3. MCP Credential and Static Headers

The contract changes are recorded in [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md), section 13:

*   `Tools.DefaultCredential` returns an `MCPCredential` with the Secret key, a header name and a prefix. An empty header name means `Authorization` with the prefix `Bearer `.
*   `Tools.StaticHeaders` returns non-secret headers built from the spec. The projected `MCPServer` carries them in `spec.headers`.
*   `MCPServer.spec.headers` is a list of `{name, value}`. The operator refuses `Authorization`, `Cookie`, a reserved header and a name that `spec.auth.headers` also sets.

Plane's MCP server receives `Authorization: Bearer <workspace token>` and `x-workspace-slug: <workspaceSlug>`. The GitHub and Slack projections do not change.

### 4. Events

The `plane` adapter lives in `backend/internal/platform/integrations/plane`:

*   **Verify:** It compares the hex HMAC-SHA256 of the raw body, keyed by the webhook secret, with `X-Plane-Signature` in constant time. Plane signs no timestamp, and replay protection rests on the delivery id.
*   **Delivery id:** The body's `event_id`. A body with no `event_id` is refused by ingest, and so are v1 payloads.
*   **Event type:** The event type is the `X-Plane-Event` header in its dotted form (e.g. `workitem.updated`).
*   **Secret:** The adapter implements `IssuedSecret`. Plane issues the secret, and there is no handshake.
*   **Sender:** The sender is `data.comment.actor_id` for `workitem.comment.created`, `data.created_by_id` for any other `*.created` and `data.updated_by_id` for any other `*.updated`. A comment's `actor_id` is its author, and Plane documents no editor field on a comment payload. A comment update, a comment delete and any other delete have no sender. An empty id and the string `None` give no sender. Ids are compared in lower case, and the sender has no roles.
*   **Schema:** A hand-written schema in `schemas/plane.json` covers the v2 envelope and the work item, comment, cycle, module and page events. It lists the fields triggers read, including `data.project_id`, `data.state_id`, `data.sequence_id`, `data.name`, `data.comment.comment_html` and `previous_attributes.state_id`.
*   **Run source link:** A run started from a work item or comment event links the work item. A v2 payload carries `data.project_id`, `data.id` and `data.sequence_id` and no project identifier or workspace slug. The URL is `<workspace URL>/projects/<project_id>/issues/<id>/`, the route Plane's web app serves from ids. With the new optional interface `SourceConfigurer`, the Plane definition writes `workspace_url` to the projected `TriggerSource` config: `https://app.plane.so/<slug>` on Cloud, and `<endpoints.api origin>/<slug>` on a self-hosted Plane. The adapter reads it per source and refuses a source without it. `kora-agents` accepts the run source provider `plane`.
*   **Work item key:** The label is the work item's key, such as `FAC-161`. `kora-triggers` asks identity for the project's identifier through `POST /identity/internal/integration-links/object-key` at fan-out. Identity reads it from `GET /api/v1/workspaces/{slug}/projects/{project_id}/` with the workspace token and keeps it for an hour, at most 1024 keys. A failed read is not kept. An account reader that reads keys implements `ObjectKeyReader`, and an adapter whose label takes a key implements `keyedLinker` in `kora-triggers`. When identity answers no key or fails, the label is `Plane work item <sequence_id>`.
*   **Where the token is read:** Identity is the one component that reads the project identifier. It already holds the workspace token for sender names, and `kora-triggers` already calls it for every integration delivery. `kora-triggers` and the Plane adapter hold no token, and copying one there would put the workspace credential in a third service. The token reaches identity only for an integration that declares `accountLinking`, and without it the label is `Plane work item <sequence_id>`.

### 5. Sender Names

The Plane `AccountReader` implements `NameReader`. It reads `display_name` from `GET /api/v1/workspaces/{slug}/members/` with the workspace token, and falls back to the first and last name. `NameReader.DisplayName` gains the `organization` argument, and identity passes the integration's external account. For an integration that declares `accountLinking`, the operator copies `plane.apiTokenRef` to the `kora-integration-secrets` key `<namespace>.<name>.bot-token`, and identity reads it as it reads the Slack bot token. The typed client is `backend/internal/platform/clients/plane`.

### 6. Account Linking

`accountLinking` is optional and takes a Plane OAuth app:

*   The authorize URL is `<api origin>/auth/o/authorize-app/` and the token URL is `<api origin>/auth/o/token/`, with scope `profile:read`. `spec.endpoints.oauthAuthorize` and `spec.endpoints.oauthToken` replace them.
*   The reader exchanges the code with the `authorization_code` grant and reads `id` and `display_name` from `GET /api/v1/users/me/`. The stored id is lower case.
*   The contract gains the optional interface `MemberChecker`. Before identity stores a link, it calls `IsMember` with the workspace token, the workspace slug and the user id. A person outside the workspace gets `ErrWrongOrganization`, and a failed read refuses the sign-in.
*   `accountLinking.emailMatching` is refused.

### 7. One Integration per Workspace per Tenant

An `Integration` connects one tenant to one workspace. Two tenants on one workspace declare two `Integration` resources, and the workspace has two webhooks. Trigger `match` rules filter by project.

### 8. Spec

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: plane-example
  namespace: kora-tenant-example
spec:
  provider: plane
  plane:
    workspaceSlug: example
    apiTokenRef: { name: plane-example, key: api-token }
    webhookSecretRef: { name: plane-example, key: webhook-secret }
  endpoints:
    api: https://plane.example.org
  accountLinking:
    clientId: plane-client-id
    clientSecretRef: { name: plane-example, key: client-secret }
```

*   `displayName` defaults to the workspace slug.
*   The validator requires the slug (lower-case letters, digits, `-` and `_`, at most 48 characters) and both Secret references. It refuses `emailMatching`, applies `ValidateEndpoints`, and requires `spec.endpoints.api` to be an origin with no path.
*   A CEL rule requires `spec.plane` for the `plane` provider and refuses it for any other. The provider enum gains `plane`.
*   Every referenced Secret carries the label `runkora.io/trigger-source=true`.

### 9. Plane Only as an Integration

A `TriggerSource` with provider `plane` exists only as an `Integration`'s child. Section 10 of the contract ADR applies to it unchanged: the admission policy `kora-integration-children` lists `plane`, `kora-triggers` refuses an API-created `plane` source, and the operator refuses a standalone one. A projected Plane `Connection` uses the `apikey` adapter, and a standalone `apikey` connection stays allowed. `generic` sources are unaffected.

---

## Consequences

### Positive

*   A Plane retry is deduplicated by `event_id`, and Plane triggers need no `coalesce` window for retries.
*   Any later provider can send a non-secret header to its MCP server with no Secret.

### Negative

*   The workspace token acts as the person who created it. Agent actions through the token appear in Plane as that person.
*   The token is shared by agent calls through the connection, tool calls and identity's member reads, against Plane's limit of 60 requests per minute per key.
*   A name read and a membership check each list every workspace member and find the sender in the list. The client reads at most 1 MiB of members, and a larger member list fails both reads.
*   A sender's name is read only for an integration that declares `accountLinking`. This is the existing rule of `LinkService.Resolve`.
*   A static header value is stored in the `kora-mcp-servers` ConfigMap.
*   Plane v1 payloads have no `event_id` and are refused.
*   Without `accountLinking`, a run source link shows the work item's number without its project identifier, such as `Plane work item 157` for `FAC-157`. A renamed project identifier shows in labels after at most an hour.
*   Community Edition serves no MCP server and has no OAuth apps. A Community Edition integration sets `spec.tools.enabled: false` or declares an MCP server in `spec.endpoints.mcp`, and has no account linking.
*   On a `REGISTRY_ONLY` mesh, the chart registers `api.plane.so`, and a self-hosted host needs its own ServiceEntry.

### Neutral

*   The Plane webhook and the OAuth app are created by an admin in Plane.
*   A standalone `apikey` connection for Plane's API host is still admitted.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the contract, the projection and the rules this decision extends.
*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): account links and the sender on a run.
*   [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md): the Secret-backed headers beside which `spec.headers` is added.
*   [Generic Webhook Source](2026-10-27-generic-webhook-source.md): the adapter Plane sources use before this decision.
