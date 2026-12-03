# GitLab Integration

**Status:** Accepted  
**Date:** 2026-12-03  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integration providers PRD](../prd/integration-providers.md), GitLab section. One declared `Integration` connects a tenant to one GitLab group and provides its trigger source, its connection and its MCP server.

---

## Context

kora has no GitLab support. [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) defines the `Definition` contract that GitHub, Slack and Plane implement, and [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md) defines account links and the run's sender. The `apikey` connection adapter ([API Key Connection Adapter](2026-11-11-apikey-connection-adapter.md)) classifies a `GET` and a `HEAD` as `read` and every `POST` as `write`. A git fetch sends `POST .../git-upload-pack`, and an agent with a read grant cannot clone through an `apikey` connection.

GitLab facts the decision rests on:

*   **Webhooks:** A project webhook exists on every tier. A group webhook exists on Premium and Ultimate and fires for every project in the group and its subgroups. GitLab sends a hook's secret token in plain text as `X-Gitlab-Token`, and from 19.0 a hook can also hold a signing token. With a signing token GitLab signs each delivery with Standard Webhooks (`webhook-id`, `webhook-timestamp`, `webhook-signature`). An admin can set a project webhook's signing token to a chosen `whsec_` value on CE 19.6.2.
*   **Delivery headers:** `Idempotency-Key` (17.4) and `webhook-id` (19.0) carry the same value, and a retry reuses it.
*   **Payloads:** The body's `object_kind` names the event (`issue`, `merge_request`, `note`, `push`). A comment on a confidential issue carries `event_type: confidential_note`, and a confidential issue carries `event_type: confidential_issue`. Most events carry a `user` object with `id` and `username`, and a push carries `user_id` and `user_username`. The numeric user id is stable across renames. A project event carries `project.path_with_namespace`. A group-level event on a group webhook carries no `project`: a subgroup event names its full path in `full_path`, a project event names `path_with_namespace` at the top level, a group token event names `group.full_path`, and a member event names only the group's last path segment in `group_path`. No payload carries a group id or a role for its actor.
*   **Tokens:** A fine-grained personal access token (GA in 19.2, every tier) is scoped to selected groups and projects and to per-resource permissions. It serves the REST API, git over HTTPS and the MCP server. A legacy personal access token with the scopes `api`, `read_repository`, `write_repository` and `mcp` serves the same three. A group service account takes no seat and holds personal access tokens. On GitLab.com a group service account's token takes only legacy scopes, and the token form hides `mcp` while the API accepts it. A personal access token expires within 365 days by default. Group and project access tokens get `403` from the MCP server.
*   **Git over HTTPS:** GitLab CE 19.6.2 answers `401` to a git smart-HTTP request that sends the token as `Authorization: Bearer` or `PRIVATE-TOKEN`, and accepts it as the password of HTTP Basic with any user name. The REST API and the MCP server refuse the token as HTTP Basic.
*   **MCP:** GitLab serves an MCP server at `/api/v4/mcp` on the instance origin (GA in 19.5, every tier). It takes `Authorization: Bearer`, and the request header `X-Gitlab-Enabled-Mcp-Server-Toolsets` selects toolsets. Its default toolsets are `core`, `merge_requests`, `work_items`, `repository`, `ci` and `duo_agent_platform`. `wikis` and `code_security` serve Ultimate features, and `orbit` is opt-in.
*   **OAuth applications:** An OAuth application signs a person in at `/oauth/authorize` and `/oauth/token` on the instance origin. With scope `read_user`, `GET /api/v4/user` returns the person's `id`, `username`, `state` and `bot`. The authorize request takes no group, and any GitLab user can complete a sign-in.
*   **Members:** `GET /api/v4/groups/:id/members/all/:user_id` returns a member of the group with its `state`, including an inherited member, and `404` for anyone else. `:id` takes the group's URL-encoded full path. A fine-grained token needs the `read_member` permission for it.

---

## Decision Drivers

*   One credential serves agent calls, git and tools.
*   A Free group and a Premium group can both connect.
*   A retry of one GitLab delivery is one delivery.
*   No new workload and no new credential adapter.

---

## Considered Options

### Decision 1: The Credential

*   **Option A (chosen):** A group service account's personal access token sits in a Secret, and an admin rotates it. A fine-grained or a legacy personal access token serves, with the permissions or scopes in section 2. The connection and the MCP server send the same Secret key.
*   **Option B (rejected):** kora holds an OAuth refresh token and mints 2-hour access tokens. The token acts as the person who granted it. GitLab rotates the refresh token on every use, and the egress gateway would need persistent state for it.
*   **Option C (rejected):** A group access token. The MCP server refuses it, and tools would need a second credential.

### Decision 2: Webhook Verification

*   **Option A (chosen):** Every delivery carries a Standard Webhooks signature made with one `whsec_` secret. A Premium or Ultimate group sets it on one group webhook. On a Free group and on GitLab CE the admin sets the same `whsec_` secret on every project webhook through the webhook form or the API.
*   **Option B (rejected):** A second mode compares `X-Gitlab-Token` with a secret token the admin sets on every project webhook. The token is sent in plain text, signs nothing and has no replay window.

### Decision 3: The Account Boundary

*   **Option A (chosen):** One `Integration` per GitLab group.
*   **Option B (rejected):** One `Integration` per project. An admin would declare an integration for each project, and the service account, the tools and account linking would still be the group's.
*   **Option C (rejected):** One `Integration` per self-managed instance with a system hook. A system hook carries no issue, comment or merge request events, and GitLab.com has no system hooks.

### Decision 4: How the Group Is Identified

*   **Option A (chosen):** The group's full path, such as `example-org/platform`.
*   **Option B (rejected):** The group's numeric id. A payload carries the project's path and no group id, and filtering deliveries by id would need an API read per delivery.

### Decision 5: A Delivery From Outside the Group

*   **Option A (chosen):** The adapter refuses a verified delivery whose project or group path is outside the group, and the source records the reason. A member event names no full path and is accepted. Any other delivery without a full path is refused.
*   **Option B (rejected):** The delivery is stored and matches no trigger. A hook outside the group is a misconfiguration, and a stored delivery hides it from the admin.

### Decision 6: Git Over HTTPS

*   **Option A (chosen):** The `apikey` config key `gitBasicUser`. A git smart-HTTP request on a connection that sets it carries the secret as HTTP Basic, and every other request carries the configured headers.
*   **Option B (rejected):** The connection sends `Authorization: Bearer` on every request, and git requests fail with `401`.
*   **Option C (rejected):** The connection sends HTTP Basic on every request, and REST and MCP calls fail.

### Decision 7: Classifying Git Requests

*   **Option A (rejected):** The `apikey` adapter classifies the git smart-HTTP requests of every `apikey` connection: a fetch is `read` and a push is `write`. A classification that turns a `POST` into `read` must not apply to an upstream that is not a git host, where a route ending in `/git-upload-pack` can write.
*   **Option B (chosen):** Git classification applies only to a connection that sets `gitBasicUser`. Every other `apikey` connection keeps the method rule.
*   **Option C (rejected):** A `gitlab_token` adapter with route categories and a project qualifier. It is a new adapter of the size of `github_app`.

### Decision 8: The MCP Server

*   **Option A (chosen):** GitLab's own MCP server at `<api origin>/api/v4/mcp`.
*   **Option B (rejected):** The community server `zereight/gitlab-mcp` in the tenant namespace. It is a third-party workload that kora would pin and patch.

### Decision 9: MCP Toolsets

*   **Option A (chosen):** The projected `MCPServer` sends `X-Gitlab-Enabled-Mcp-Server-Toolsets: core,merge_requests,work_items,repository,ci` as a static header. `gitlab.mcpToolsets` replaces the list.
*   **Option B (rejected):** The server sends no header and gets GitLab's default toolsets. The default includes `duo_agent_platform`, whose tools start GitLab Duo agent sessions under the service account.
*   **Option C (rejected):** `all`. It adds the opt-in `orbit` toolset and the Ultimate-only toolsets.

### Decision 10: Checking the Linked Account's Group

*   **Option A (chosen):** Identity reads `GET /api/v4/groups/:group/members/all/:user_id` with the integration's token and links only an active member.
*   **Option B (rejected):** Identity reads the person's groups with the person's token. It needs the `read_api` scope on the person's token.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A, Decision 5 A, Decision 6 A, Decision 7 B, Decision 8 A, Decision 9 A, Decision 10 A.

### 1. Spec

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: gitlab-example-org
  namespace: kora-tenant-example
spec:
  provider: gitlab
  gitlab:
    group: example-org/platform
    tokenRef: { name: gitlab-example-org, key: token }
    webhookSecretRef: { name: gitlab-example-org, key: webhook-secret }
  endpoints:
    api: https://gitlab.example.org
  accountLinking:
    clientId: 0123456789abcdef
    clientSecretRef: { name: gitlab-example-org, key: client-secret }
```

*   `displayName` defaults to `group`.
*   `mcpToolsets` is an optional list of GitLab toolset names, each lower-case letters and underscores.
*   The validator requires the group path (segments of letters, digits, `_`, `-` and `.`, separated by `/`, at most 255 characters) and both Secret references. It refuses `emailMatching`, applies `ValidateEndpoints`, and requires `spec.endpoints.api` to be an origin with no path.
*   A CEL rule requires `spec.gitlab` for the `gitlab` provider and refuses it for any other. The provider enum gains `gitlab`.
*   Every referenced Secret carries the label `runkora.io/trigger-source=true`.

### 2. Credential

`gitlab.tokenRef` is a group service account's personal access token of one of two kinds:

*   A fine-grained token with the MCP tool Execute permission, `read_member`, and the repository, merge request and work item permissions agents need.
*   A legacy token with the scopes `api`, `read_repository`, `write_repository` and `mcp`. GitLab.com issues only this kind to a group service account.

The GitLab definition projects a `Connection` with adapter `apikey` and the Secret key `gitlab.tokenRef`. Its base host is `gitlab.com` or the host of `spec.endpoints.api`. A REST request carries the default `Authorization: Bearer <token>`. `Tools.MintsFromConnection` is false, and kora does not rotate the token.

### 3. Git

The projected connection's config is `{"gitBasicUser": "git"}`. A git smart-HTTP request through it carries `Authorization: Basic` with the user `git` and the token as the password.

On a connection that sets `gitBasicUser`, the `apikey` adapter classifies git smart-HTTP requests before the method rule:

*   `GET .../info/refs?service=git-upload-pack` is `read`, and so is `POST .../git-upload-pack` with `Content-Type: application/x-git-upload-pack-request` and no query.
*   `GET .../info/refs?service=git-receive-pack` and `POST .../git-receive-pack` are `write`.
*   Only a canonical escaped path with no percent-encoding is git, and a path under `/api/` is not.
*   A path needs no `.git` suffix. GitLab CE 19.6.2 redirects `info/refs` on a path without `.git` to the `.git` path.
*   The classification marks the request as git, and the broker passes the mark to `Mint` in `CallerIdentity`.

### 4. Events

The `gitlab` adapter lives in `backend/internal/platform/integrations/gitlab`. The GitLab definition implements `SourceConfigurer` and writes `group` to the projected `TriggerSource` config.

*   **Verify:** The adapter verifies the Standard Webhooks signature with the `whsec_` secret and the 5-minute timestamp window. Both adapters call `VerifyStandardWebhooks` in the contract package. A delivery that carries only `X-Gitlab-Token` is refused.
*   **Group:** After the signature check, the adapter reads the first full path the payload names: `project.path_with_namespace`, `path_with_namespace`, `full_path` or `group.full_path`. It refuses a delivery whose path is neither the group nor under `<group>/`, compared in lower case. A delivery with no full path is accepted only when it is a member event (`event_name` such as `user_add_to_group`, no `object_kind`). It returns `integrations.ErrOutsideAccount`, and `kora-triggers` records "delivery from outside the integration's account" on the source and answers as for an invalid signature.
*   **Delivery id:** `webhook-id`, else `Idempotency-Key`.
*   **Event type:** The body's `event_type` when it is `confidential_issue` or `confidential_note`, else the body's `object_kind`, else its `event_name`. A trigger on `note` does not receive a confidential comment.
*   **Secret:** The adapter implements `IssuedSecret`. A source refuses a secret that is not a Standard Webhooks key when it is applied.
*   **Sender:** `user.id`, else `user_id`, is the `ExternalID`. `user.username`, else `user_username`, is the `ID` and the `Name`. Usernames are compared in lower case, and the sender has no roles.
*   **Schema:** A hand-written schema in `schemas/gitlab.json` covers the issue, merge request, note and push events and their confidential variants.
*   **Run source link:** A run started from an issue, a merge request or a comment on either links the issue or merge request with its URL from the payload. The label is its reference: `example-org/platform!12` for a merge request and `example-org/platform#12` for an issue. A push links nothing. `kora-agents` accepts the run source provider `gitlab`.

### 5. MCP Server

The default MCP endpoint is `<endpoints.api origin>/api/v4/mcp`, and `https://gitlab.com/api/v4/mcp` without `spec.endpoints.api`. A declared `spec.endpoints.mcp` replaces it. The credential is `gitlab.tokenRef`, sent as `Authorization: Bearer`. `Tools.StaticHeaders` returns `X-Gitlab-Enabled-Mcp-Server-Toolsets` with `gitlab.mcpToolsets` joined by commas, or `core,merge_requests,work_items,repository,ci`.

### 6. Account Linking

`accountLinking` is optional and takes a GitLab OAuth application:

*   The authorize URL is `<api origin>/oauth/authorize` and the token URL is `<api origin>/oauth/token`, with scope `read_user`. `spec.endpoints.oauthAuthorize` and `spec.endpoints.oauthToken` replace them.
*   The reader exchanges the code with the `authorization_code` grant and reads `GET /api/v4/user`. The link key is the numeric `id`, and the display name is the `username`. A `bot` account and an account whose `state` is not `active` are refused.
*   The reader implements `MemberChecker`. `IsMember` reads the group membership with the integration's token and accepts a member whose `state` is `active` and whose `membership_state` is empty or `active`. A person outside the group gets `ErrWrongOrganization`. A legacy token reads members with `api` or `read_api`, and a fine-grained one with `read_member`.
*   For an integration that declares `accountLinking`, the operator copies `gitlab.tokenRef` to the `kora-integration-secrets` key `<namespace>.<name>.bot-token`.
*   The typed client is `backend/internal/platform/clients/gitlab`.

### 7. GitLab Only as an Integration

A `TriggerSource` with provider `gitlab` exists only as an `Integration`'s child. Section 10 of the contract ADR applies unchanged: the admission policy `kora-integration-children` lists `gitlab`, `kora-triggers` refuses an API-created `gitlab` source, and the operator refuses a standalone one. The chart registers `gitlab.com` in the sign-in ServiceEntry.

---

## Consequences

### Positive

*   An agent with a read grant on an `apikey` connection that sets `gitBasicUser` can clone over git smart-HTTP and cannot push.
*   A Free group and a Premium group connect with the same resource.

### Negative

*   Agent actions through the token appear in GitLab as the service account.
*   The token expires within GitLab's maximum lifetime. An admin rotates it in GitLab and updates the Secret.
*   The token is shared by agent calls, git, tool calls and identity's membership reads, against GitLab's per-user rate limits.
*   A renamed or moved group refuses deliveries until `gitlab.group` is updated.
*   A Free group needs a webhook on each project, and a new project sends no events until an admin adds its webhook.
*   Agent traffic through the connection reaches only the API host. A self-managed instance that serves git on another host is not served.
*   A member event from another group's webhook that reuses the secret is accepted. It names no full path to compare.
*   Git LFS requests are not git smart-HTTP. A read grant cannot download LFS objects, and an LFS request carries the bearer token.
*   The `apikey` read and write split covers the REST API by method only. A read grant cannot narrow REST calls to a project.
*   On a `REGISTRY_ONLY` mesh a self-managed host needs its own ServiceEntry.

### Neutral

*   The webhooks, the service account, its token and the OAuth application are created by an admin in GitLab.
*   Self-managed GitLab on a private network is refused by the endpoint rules of the contract ADR.

---

## Related Decisions

*   [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md): the contract, the projection and the rules this decision extends.
*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): account links and the sender on a run.
*   [API Key Connection Adapter](2026-11-11-apikey-connection-adapter.md): the adapter the connection uses and the git classification this decision adds.
*   [Plane Integration](2026-12-02-plane-integration.md): static MCP headers, `SourceConfigurer` and `MemberChecker`.
*   [Generic Webhook Source](2026-10-27-generic-webhook-source.md): the Standard Webhooks check the GitLab adapter shares.
