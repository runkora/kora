# Atlassian Integration

**Status:** Accepted  
**Date:** 2026-12-03  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integration providers PRD](../prd/integration-providers.md), Atlassian section. One declared `Integration` connects a tenant to one Atlassian Cloud site and provides its trigger source, its connection and its MCP server.

---

## Context

kora has no Atlassian support. [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) defines the `Definition` contract that GitHub, Slack, Plane and GitLab implement, and [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md) defines account links and the run's sender. The operator refuses an `MCPServer` endpoint with a query string ([MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md), D7). Identity passes the registry's `external_account` to `MemberChecker.IsMember`, and the operator fills it with `Validator.Account`, the console label.

Atlassian facts the decision rests on:

*   **Site:** An Atlassian Cloud site has a host such as `example.atlassian.net` and a cloudId, a UUID. Jira and Confluence on one site share the cloudId, the accounts and the sign-in.
*   **Service account API key:** An org admin creates a service account and issues it an API key with chosen scopes. The key lasts 1 to 365 days and cannot change its scopes. It works as `Authorization: Bearer` only through `https://api.atlassian.com/ex/jira/{cloudId}/...` and `https://api.atlassian.com/ex/confluence/{cloudId}/...`, and it is not bound to one cloudId.
*   **Webhooks:** A Jira admin webhook takes an optional secret and does not expire. With a secret, Jira sends `X-Hub-Signature: <method>=<hex HMAC of the raw body>`, and the documented method is `sha256`. `X-Atlassian-Webhook-Identifier` stays the same across retries. Jira retries up to 5 times on a 408, 409, 425, 429, 5xx or a timeout. Confluence Cloud has no admin webhook.
*   **Payloads:** The body's `webhookEvent` holds the event type (`jira:issue_created`, `jira:issue_updated`, `comment_created`). An issue event carries `user` with `accountId`, `displayName` and `accountType` (`atlassian`, `app` or `customer`), and `issue` with `key` and `self`. A comment event carries `comment` with `author` and `updateAuthor`, and `issue`. Atlassian documents `self` URLs on the site host. A REST answer through `api.atlassian.com` carries `self` URLs under `https://api.atlassian.com/ex/jira/{cloudId}/`. No payload carries the cloudId in a field of its own.
*   **MCP:** The Rovo MCP server at `https://mcp.atlassian.com/v2/mcp` takes a service account API key as `Authorization: Bearer` after an org admin enables API token authentication. It lists the tools the key's scopes allow. The plain endpoint lists a few tools and the meta tools `discover`, `executeRead`, `executeWrite` and `executeDestructive`. A meta tool runs any other tool. `?tools=all` lists every tool flat, and no header or path does the same. Its tools take `cloudId` as an argument.
*   **OAuth 2.0 (3LO):** A 3LO app signs a person in at `https://auth.atlassian.com/authorize` with the fixed parameters `audience=api.atlassian.com` and `prompt=consent`, and exchanges the code at `https://auth.atlassian.com/oauth/token`. With scope `read:me`, `GET https://api.atlassian.com/me` returns `account_id`, `name` and `account_status`. The `account_id` is the `accountId` Jira payloads carry, and it is the same on every site.
*   **Users:** `GET /ex/jira/{cloudId}/rest/api/3/user?accountId=<id>&expand=applicationRoles` returns a user's `active`, `accountType` and the product roles the user holds on the site.

---

## Decision Drivers

*   One credential serves agent calls and tools.
*   Confluence events can join the same `Integration` later with no renamed field.
*   A per-tool grant on an Atlassian tool allows that tool only.
*   No new workload and no new credential adapter.

---

## Considered Options

### Decision 1: The Account Boundary

*   **Option A (chosen):** One `Integration` per Atlassian Cloud site. It serves Jira now and Confluence later.
*   **Option B (rejected):** One `Integration` per product. A Jira and a Confluence integration for one site would each hold the same key, MCP server, sign-in client and account ids.

### Decision 2: Products in the Spec

*   **Option A (chosen):** The spec lists no products. The key's scopes decide which products agents reach, and the event type in the body tells a Jira event from a later Confluence one.
*   **Option B (rejected):** A `products` list such as `[jira, confluence]`. v1 serves only Jira events, and the list would switch nothing.

### Decision 3: The Credential

*   **Option A (chosen):** A service account's API key sits in a Secret, and an admin rotates it. The connection and the MCP server send the same Secret key.
*   **Option B (rejected):** A service account's OAuth client credentials mint 60-minute tokens. It needs a new minting adapter.
*   **Option C (rejected):** A person's scoped API token serves the connection and the MCP server. Every agent action would appear in Atlassian as that person.

### Decision 4: The MCP Endpoint

*   **Option A (chosen):** `https://mcp.atlassian.com/v2/mcp?tools=all`. The operator accepts a query string on an `MCPServer` endpoint only when an `Integration` projects that server at that endpoint.
*   **Option B (rejected):** `https://mcp.atlassian.com/v2/mcp`. A grant on `executeWrite` would allow every write tool.
*   **Option C (rejected):** Every `MCPServer` endpoint may carry a query string. A hand-declared endpoint would put any query value in the `kora-mcp-servers` ConfigMap, against D7 of the static credentials ADR.

### Decision 5: Webhook Verification

*   **Option A (chosen):** The adapter accepts only `X-Hub-Signature: sha256=<hex>` and checks it with `VerifyHexHMACSHA256` in the contract package.
*   **Option B (rejected):** The adapter accepts any method Jira sends. A method kora does not check would pass as unsigned.

### Decision 6: A Delivery From Another Site

*   **Option A (chosen):** The adapter refuses a verified delivery whose `self` URLs name another host, and the source records the reason.
*   **Option B (rejected):** The delivery is stored and matches no trigger. A webhook from another site is a misconfiguration, and a stored delivery hides it from the admin.

### Decision 7: Deliveries Not Caused by a Person

*   **Option A (chosen):** A delivery whose actor is not a person has no event type and matches no trigger. A delivery of an event outside the schema has none either.
*   **Option B (rejected):** The delivery fires triggers without a sender. A comment an agent posts through the service account would start another run.

### Decision 8: Checking the Linked Account's Site

*   **Option A (chosen):** Identity reads the user on the site with the integration's key and links only an active `atlassian` account that holds a product role there.
*   **Option B (rejected):** Identity reads `GET /oauth/token/accessible-resources` with the person's token. A `read:me` grant covers no site, and a product scope would ask each person to consent to product access.

### Decision 9: The Site Id for the Membership Read

*   **Option A (chosen):** An `Accounts` that implements the new optional interface `AccountIdentifier` returns the outside account id identity passes to the reader, and the console keeps `Validator.Account` as its label.
*   **Option B (rejected):** `Validator.Account` returns the cloudId. The console and the MCP server name would show a UUID.
*   **Option C (rejected):** The reader reads the cloudId from `https://<site>/_edge/tenant_info` on each sign-in. Identity would call the site host as well as `api.atlassian.com`.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A, Decision 6 A, Decision 7 A, Decision 8 A, Decision 9 A.

### 1. Spec

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: atlassian-example-org
  namespace: kora-tenant-example
spec:
  provider: atlassian
  atlassian:
    site: example-org.atlassian.net
    cloudId: 0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11
    apiKeyRef: { name: atlassian-example-org, key: api-key }
    webhookSecretRef: { name: atlassian-example-org, key: webhook-secret }
  accountLinking:
    clientId: 0123456789abcdef
    clientSecretRef: { name: atlassian-example-org, key: client-secret }
```

*   `displayName` defaults to `site`.
*   `webhookSecretRef` holds the secret the admin sets on the site's admin webhooks.
*   The validator requires the site (a lower-case DNS host name of at least two labels, at most 253 characters), the cloudId (a lower-case UUID) and both Secret references. It refuses `emailMatching`, applies `ValidateEndpoints`, and refuses `spec.endpoints.api`, `spec.endpoints.oauthAuthorize` and `spec.endpoints.oauthToken`.
*   A CEL rule requires `spec.atlassian` for the `atlassian` provider and refuses it for any other. The provider enum gains `atlassian`.
*   Every referenced Secret carries the label `runkora.io/trigger-source=true`.

### 2. Credential

`atlassian.apiKeyRef` is a service account API key. The Atlassian definition projects a `Connection` with adapter `apikey`, base host `api.atlassian.com` and the Secret key `atlassian.apiKeyRef`. A request carries the default `Authorization: Bearer <key>`. `Tools.MintsFromConnection` is false, and kora does not rotate the key.

### 3. Events

The `atlassian` adapter lives in `backend/internal/platform/integrations/atlassian`. The Atlassian definition implements `SourceConfigurer` and writes `site` and `cloudId` to the projected `TriggerSource` config.

*   **Verify:** The adapter cuts the `sha256=` prefix from `X-Hub-Signature` and calls `VerifyHexHMACSHA256`. A missing header and any other method are refused.
*   **Site:** After the signature check, the adapter reads the `self` URL of each top-level object in the body. A URL passes on the host `site`, compared exactly, or under `https://api.atlassian.com/ex/jira/<cloudId>/`. The adapter returns `integrations.ErrOutsideAccount` for a delivery with no `self` URL or with a URL that does not pass.
*   **Delivery id:** `X-Atlassian-Webhook-Identifier`.
*   **Event type:** The body's `webhookEvent` when it is one of the six schema events. It is "" for any other event. It is also "" for a `jira:issue_*`, `comment_created` or `comment_updated` event whose actor has no `accountId` or an `accountType` other than `atlassian`.
*   **Self URLs:** A `self` URL passes only over `https`, with no port or userinfo and a path that is canonical and unescaped.
*   **Secret:** The adapter implements `IssuedSecret`.
*   **Sender:** The actor is `user` on a `jira:issue_*` event and `comment.updateAuthor` when the payload has one, else `comment.author`, on `comment_created` and `comment_updated`. Any other event, such as `comment_deleted` or a user event, has no sender. The `accountId` is the `ID` and the `ExternalID`, and `displayName` is the `Name`. The sender has no roles.
*   **Schema:** A hand-written schema in `schemas/atlassian.json` covers `jira:issue_created`, `jira:issue_updated`, `jira:issue_deleted`, `comment_created`, `comment_updated` and `comment_deleted`.
*   **Run source link:** A run started from an issue or comment event links `https://<site>/browse/<issue.key>` with the issue key as its label, such as `KORA-12`. `kora-agents` accepts the run source provider `atlassian`, and the console shows the Jira mark for it.

### 4. MCP Server

The default MCP endpoint is `https://mcp.atlassian.com/v2/mcp?tools=all`, and a declared `spec.endpoints.mcp` replaces it. The tool gateway sends `atlassian.apiKeyRef` as `Authorization: Bearer` and no static headers. The server is `Atlassian <display name>` with the description "Jira and Confluence on `<display name>`."

[Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md), section 15, records the query string rule. `ValidateEndpoints` also refuses a declared `spec.endpoints.mcp` with a query string.

### 5. Account Linking

`accountLinking` is optional and takes the tenant's Atlassian 3LO app:

*   The authorize URL is `https://auth.atlassian.com/authorize` with `ExtraParams` `audience=api.atlassian.com` and `prompt=consent`, the token URL is `https://auth.atlassian.com/oauth/token`, the API URL is `https://api.atlassian.com`, and the scope is `read:me`.
*   The reader exchanges the code with `ExchangeAuthorizationCode` and reads `GET /me`. The link key is `account_id`, and the display name is `name`. An account whose `account_status` is not `active` is refused.
*   The Atlassian `Accounts` implements `AccountIdentifier` and returns the cloudId. The operator writes it to the registry entry as `external_account`.
*   The reader implements `MemberChecker`. `IsMember` reads `GET /ex/jira/{cloudId}/rest/api/3/user?accountId=<id>&expand=applicationRoles` with the integration's key. It accepts a user with `active` true, `accountType` `atlassian` and at least one application role. A `404` is not a member.
*   For an integration that declares `accountLinking`, the operator copies `atlassian.apiKeyRef` to the `kora-integration-secrets` key `<namespace>.<name>.bot-token`.
*   The typed client `backend/internal/platform/clients/atlassian` calls Atlassian through `httpclient.Base.CallJSON`.

### 6. Atlassian Only as an Integration

A `TriggerSource` with provider `atlassian` exists only as an `Integration`'s child. Section 10 of the contract ADR applies unchanged: the admission policy `kora-integration-children` lists `atlassian`, `kora-triggers` refuses an API-created `atlassian` source, and the operator refuses a standalone one. The chart registers `auth.atlassian.com` and `api.atlassian.com` in the sign-in ServiceEntry.

---

## Consequences

### Positive

*   An `MCPServer` an `Integration` projects can select a tool list by query string.
*   Confluence events can join the `atlassian` source as more `webhookEvent` types.

### Negative

*   A tenant connects one Atlassian site. The Connection webhook refuses a second `apikey` connection on `api.atlassian.com`, and a second Atlassian `Integration` reports `ChildNotReady`.
*   The connection serves every path on `api.atlassian.com`. A service account with access to several sites lets an agent reach each of them through the connection and through MCP tools. kora does not check the `cloudId` argument of a tool call.
*   The `apikey` read and write split covers the REST API by method only. A read grant sends no `POST`, including `POST /rest/api/3/search/jql`, and an agent with a read grant searches with `GET`.
*   Agent actions through the key appear in Jira as the service account.
*   The key expires within 365 days. An admin issues a new key in Atlassian and updates the Secret.
*   The key is shared by agent calls, tool calls and identity's user reads, against Atlassian's rate limits.
*   Issue and comment changes made by Jira Automation, other apps and Jira Service Management customers start no runs.
*   Worklog, attachment, link and other events outside the schema start no runs.
*   A trigger on `comment_deleted` fires whoever deleted the comment, the service account included.
*   A renamed site refuses deliveries until `atlassian.site` is updated.
*   The Rovo MCP server lists only the tools the key's scopes allow. An org admin enables API token authentication for it.
*   Atlassian's acceptable use policy asks apps to use one distributable 3LO app. Each tenant registers its own.

### Neutral

*   The webhook, the service account, its key and the 3LO app are created by an admin in Atlassian.
*   Data Center and Jira Service Management are out of scope.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the contract, the projection and the rules this decision extends.
*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): account links and the sender on a run.
*   [API Key Connection Adapter](2026-11-11-apikey-connection-adapter.md): the adapter the connection uses.
*   [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md): the endpoint rule section 4 narrows.
*   [GitLab Integration](2026-12-03-gitlab-integration.md): `ErrOutsideAccount`, `SourceConfigurer` and `MemberChecker` on a group token.
