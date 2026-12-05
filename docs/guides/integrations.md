# Connect GitHub, Slack, Plane, GitLab and Atlassian

An `Integration` connects a tenant to one GitHub organization, one Slack workspace, one Plane workspace, one GitLab group or one Atlassian Cloud site. From one declared resource kora projects the children the outside system supports and links a person's account there to their kora account. A GitHub integration projects a trigger source that receives the organization's events, a connection agents use to call GitHub, and an MCP server that gives agents GitHub's tools. A Slack integration projects a trigger source and, with a bot token, a connection that holds the bot token and an MCP server that gives agents Slack tools. A Plane integration projects a trigger source, a connection agents use to call the Plane API, and an MCP server that gives agents Plane's tools. A GitLab integration projects a trigger source, a connection agents use to call the GitLab API and git, and an MCP server that gives agents GitLab's tools. An Atlassian integration projects a trigger source for Jira events, a connection agents use to call Jira and Confluence, and an MCP server that gives agents Atlassian's tools.

GitHub, Slack, Plane, GitLab and Atlassian are available only as integrations. A `TriggerSource` with the provider `github`, `slack`, `plane`, `gitlab` or `atlassian`, and a `Connection` with the adapter `github_app` or `slack_bot`, exist only as the children of an `Integration`. The API, the console and the cluster refuse one declared on its own.

The following guide assumes kora is installed and your tenant exists. See [Tenants](tenants.md) to create one.

## Name an integration

The projected trigger source, connection and MCP server take the integration's name. Agent grants and tool scopes use that name, such as `connection:<name>:contents:read` and `mcp:<name>:<tool>:use`. Name a GitHub integration after its organization, such as `github-example-org`, a Slack integration after its workspace, such as `slack-engineering`, a Plane integration after its workspace, such as `plane-example`, a GitLab integration after its group, such as `gitlab-example-org`, and an Atlassian integration after its site, such as `atlassian-example-org`.

## Declare a GitHub integration

Create a GitHub App in your organization and install it. Keep its private key, webhook secret and OAuth client secret in one Secret in the tenant's namespace. The Secret needs the label `runkora.io/trigger-source=true`. Keep the values out of Git and create the Secret with a tool such as External Secrets Operator.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: github-example-org
  namespace: kora-tenant-example
spec:
  provider: github
  github:
    appId: "123456"
    installationId: 7890123
    owner: example-org
    privateKeyRef: { name: github-example-org, key: private-key.pem }
    webhookSecretRef: { name: github-example-org, key: webhook-secret }
    permissions:
      contents: write
      pull_requests: write
  accountLinking:
    clientId: Iv1.0123456789abcdef
    clientSecretRef: { name: github-example-org, key: client-secret }
```

- **`github.appId`:** the App's ID, as a string.
- **`github.installationId`:** the installation on your organization.
- **`github.owner`:** the organization or user the App is installed on. kora rejects requests addressed to any other owner.
- **`github.privateKeyRef`:** the App's private key in PEM.
- **`github.webhookSecretRef`:** the App's webhook secret that kora verifies every delivery with.
- **`github.permissions`:** an optional ceiling on what a token minted for an agent can do.
- **`accountLinking`:** the App's OAuth client. Leave the block out to turn account linking off.
- **`tools.enabled`:** set `false` to provide no MCP server.
- **`feedback.enabled`:** set `false` to write no run state back to GitHub. See [Show run state on GitHub](#show-run-state-on-github).
- **`displayName`:** the account label the console shows, `github.owner` by default.

Set the App's webhook URL to the path in `status.webhookPath` on the API host. Set its callback URL to `https://<console host>/api/integration-links/callback` for account linking. The chart builds this URL from `frontend.config.nextPublicAppUrl`, or from `https://<frontendHost>` when that value is empty. Set the chart value `identity.config.integrationLinksCallbackURL` to replace the whole URL.

The GitHub MCP server is GitHub's hosted server at `https://api.githubcopilot.com/mcp/x/all`. It lists every toolset, and an agent calls only the tools it is granted. kora sends it a token minted from the integration's own GitHub App. The token carries no user, and tools that act for a user do not work under it. Set `endpoints.mcp` to use another server, such as one you run for GitHub Enterprise Server.

A tenant can declare one GitHub integration for each organization. A request to GitHub uses the connection of the integration whose `owner` the request names. A second GitHub integration with the same `owner` reports `ChildNotReady`.

## Declare a Slack integration

Create a Slack app in your workspace and subscribe it to the `app_mention` and `message.im` events. Keep its signing secret, bot token and OAuth client secret in a Secret with the label `runkora.io/trigger-source=true`.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: slack-engineering
  namespace: kora-tenant-example
spec:
  provider: slack
  displayName: Engineering
  slack:
    teamId: T04E8R1LP
    signingSecretRef: { name: slack-engineering, key: signing-secret }
    botTokenRef: { name: slack-engineering, key: bot-token }
  accountLinking:
    clientId: "4012345678.5012345678"
    clientSecretRef: { name: slack-engineering, key: client-secret }
    emailMatching: true
```

- **`displayName`:** the workspace name the console shows. A Slack integration requires it.
- **`slack.teamId`:** the workspace ID.
- **`slack.signingSecretRef`:** the app's signing secret that kora verifies every request with.
- **`slack.botTokenRef`:** the app's bot token. The projected connection holds it, agents call Slack tools with it, kora reads the name of an unmatched Slack sender with it, and `accountLinking.emailMatching` requires it.
- **`accountLinking`:** the app's OAuth client. Add `users:read` under the app's user token scopes. A person who links grants it, and kora reads their Slack name with it and then discards the token.
- **`accountLinking.emailMatching`:** set `true` to match a Slack sender to the kora user with the same verified email.
- **`endpoints.mcp`:** another MCP server for Slack tools. Set its credential under `tools.auth.headers`, in the shape [Register an MCP server](register-mcp-server.md#servers-that-need-a-credential) describes.
- **`feedback.enabled`:** set `false` to write no run state back to Slack. See [Show run state on Slack](#show-run-state-on-slack).

The app's Events API request URL and its redirect URL take the same two values as a GitHub App's webhook URL and callback URL.

The Slack MCP server is kora's own server in the kora system namespace. The tool gateway sends it the integration's bot token on each call, and the server stores no token. It runs `slackMcp.replicas` pods (default 1) while at least one Slack integration with a bot token uses it, and runs no pod otherwise. Above 1 the chart adds a PodDisruptionBudget that keeps one pod during a node drain. The chart value `slackMcp.enabled: false` leaves the server out, and Slack integrations then project no MCP server without `endpoints.mcp`. It serves six tools: `conversations_add_message`, `conversations_replies`, `conversations_history`, `reactions_add`, `users_search` and `channels_list`.

- Give the bot token these scopes for all six tools: `chat:write`, `channels:history`, `groups:history`, `im:history`, `mpim:history`, `reactions:write`, `users:read`, `users:read.email`, `channels:read`, `groups:read`, `im:read` and `mpim:read`.
- The bot reads and posts only in the channels it is a member of.
- A tool takes a channel ID such as `C0123456789`. `channels_list` finds the ID of a channel by its name.

## Declare a Plane integration

Create a workspace API token in Plane and a workspace webhook under **Workspace settings > Webhooks**. Keep the token, the webhook's secret and, for account linking, the OAuth app's client secret in a Secret with the label `runkora.io/trigger-source=true`.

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
  accountLinking:
    clientId: plane-client-id
    clientSecretRef: { name: plane-example, key: client-secret }
```

- **`plane.workspaceSlug`:** the workspace's slug in its Plane URLs.
- **`plane.apiTokenRef`:** the workspace API token. Agents call the Plane API with it as `X-API-Key`, the tool gateway sends it to Plane's MCP server, and kora reads workspace members with it.
- **`plane.webhookSecretRef`:** the secret Plane shows for the workspace webhook. kora verifies every delivery with it.
- **`accountLinking`:** the client of a Plane OAuth app that has the scope `profile:read`. Plane does not offer `emailMatching`.
- **`endpoints.api`:** the origin of a self-hosted Plane with no path (e.g. `https://plane.example.org`).
- **`displayName`:** defaults to `plane.workspaceSlug`.

Set the Plane webhook's URL and the OAuth app's redirect URI as for a GitHub App.

The Plane MCP server is Plane's hosted server at `https://mcp.plane.so/http/api-key/mcp`, or `<endpoints.api>/mcp/http/api-key/mcp` on a self-hosted Commercial Edition. The tool gateway sends it the token as `Authorization: Bearer` and the slug as `x-workspace-slug`. Community Edition has no MCP server and no OAuth apps: set `tools.enabled: false` and leave out `accountLinking`.

- kora deduplicates a delivery by the body's `event_id`. A Plane retry starts no second run.
- A run started from a work item or comment event links the work item by its key, such as `FAC-161`. kora reads the project identifier with the workspace token when the integration declares `accountLinking`, and labels the link `Plane work item <number>` otherwise.
- kora reads the sender of a work item event from `data.created_by_id` or `data.updated_by_id`, and of a new comment from `data.comment.actor_id`. A comment update or delete has no sender. With `accountLinking`, it reads an unmatched sender's name from the workspace members.
- The workspace token acts as the Plane user who created it. Changes an agent makes through it appear in Plane under that user.
- Declare one integration for each tenant that uses a workspace. Each integration needs its own Plane webhook.

## Declare a GitLab integration

A GitLab integration connects one group on GitLab.com or a self-managed GitLab 19.5 or later. Create a service account in the group and give it a role such as Developer. Then create a personal access token for it of one of two kinds:

- **Legacy token:** the scopes `api`, `read_repository`, `write_repository` and `mcp`. GitLab.com offers only this kind for a group service account, and its token form does not show `mcp`. A group Owner creates the token through the API:

  ```bash
  curl -X POST -H "PRIVATE-TOKEN: <owner token>" \
    "https://gitlab.com/api/v4/groups/<group id>/service_accounts/<user id>/personal_access_tokens" \
    --data "name=kora" --data "expires_at=2027-12-01" \
    --data "scopes[]=api" --data "scopes[]=read_repository" --data "scopes[]=write_repository" --data "scopes[]=mcp"
  ```

- **Fine-grained token:** the MCP tool Execute permission, Member Read, and the repository, merge request and work item permissions agents need. On self-managed GitLab an administrator creates it through `POST /api/v4/users/:id/personal_access_tokens` with `granular_scopes`.

Store the token, the webhook signing token and the OAuth application's secret in a Secret with the label `runkora.io/trigger-source=true`.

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
  accountLinking:
    clientId: gitlab-application-id
    clientSecretRef: { name: gitlab-example-org, key: client-secret }
```

- **`gitlab.group`:** the group's full path. Events from projects in the group and its subgroups start runs.
- **`gitlab.tokenRef`:** the service account's token. Agents call the GitLab API and git with it, the tool gateway sends it to GitLab's MCP server, and kora checks group membership with it.
- **`gitlab.webhookSecretRef`:** the `whsec_` signing token that kora verifies every delivery's Standard Webhooks signature with.
- **`gitlab.mcpToolsets`:** the MCP toolsets agents get. The default is `core`, `merge_requests`, `work_items`, `repository` and `ci`.
- **`accountLinking`:** the client of a GitLab OAuth application with the scope `read_user`. GitLab does not offer `emailMatching`.
- **`endpoints.api`:** the origin of a self-managed GitLab with no path (e.g. `https://gitlab.example.org`).
- **`displayName`:** defaults to `gitlab.group`.

Point each webhook at the trigger source's URL, set the `whsec_` signing token on it, and enable issue, merge request, comment and push events. A Premium or Ultimate group uses one group webhook. A Free group, and GitLab CE, set the same signing token on a webhook in each project, in the webhook form or through the API. kora refuses a delivery that carries only a secret token.

The OAuth application's redirect URI is the one a GitHub App uses. The tool gateway sends the token as `Authorization: Bearer` to the GitLab MCP server at `<endpoints.api origin>/api/v4/mcp` or `https://gitlab.com/api/v4/mcp`.

- A GitLab retry carries the same `webhook-id` or `Idempotency-Key` and starts no second run.
- kora refuses a delivery whose project or group path is outside the group, and the source records the reason. A group webhook's member events name no full path and are accepted under their `event_name`, such as `user_add_to_group`. Any other payload without a path is refused.
- A trigger listens for `issue`, `merge_request`, `note` or `push`. A confidential issue arrives as `confidential_issue` and a comment on one as `confidential_note`.
- A run started from an issue, a merge request or a comment on either links it by its reference, such as `example-org/platform!12` or `example-org/platform#7`.
- The sender is the GitLab user in the payload. Its name is the username.
- An agent clones and fetches with a `read` grant on the connection and pushes with `write`. Git requests carry the token as HTTP Basic.
- Changes an agent makes through the token appear in GitLab under the service account.
- The token expires on the date set in GitLab. Rotate it in GitLab and update the Secret.

## Declare an Atlassian integration

An Atlassian integration connects one Atlassian Cloud site, and a tenant connects at most one site. Set it up in Atlassian:

1.  Create a service account under **Directory > Service accounts** in Atlassian Administration and give it access to Jira and Confluence on the site. Create an API key for it with these scopes:
    - `read:jira-work` and `write:jira-work` for agent calls to the Jira REST API.
    - `read:jira:agent-interface`, `search:jira:agent-interface`, `write:jira:agent-interface`, `read:confluence:agent-interface`, `search:confluence:agent-interface`, `write:confluence:agent-interface` and `search:rovo:agent-interface` for the MCP tools.
    - `read:jira-user` for account linking. Account linking also needs the Jira global permission **Browse users and groups** for the service account.
2.  In Atlassian Administration, open **Connectors > Atlassian MCP server**, and on the **Authentication** tab turn on **Allow API token authentication**. Without it, the MCP server lists its tools and refuses every tool call.
3.  Create a Jira webhook with a secret for issue and comment events under **Jira settings > System > WebHooks**.
4.  For account linking, create an OAuth 2.0 (3LO) app in the Atlassian developer console with the User Identity API scope `read:me`, and turn on sharing under **Distribution**.

Find the site's cloud id at `https://<site>/_edge/tenant_info`. Store the API key, the webhook secret and the app's secret in a Secret with the label `runkora.io/trigger-source=true`.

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
    clientId: atlassian-client-id
    clientSecretRef: { name: atlassian-example-org, key: client-secret }
```

- **`atlassian.site`:** the site's host.
- **`atlassian.cloudId`:** the site's cloud id.
- **`atlassian.apiKeyRef`:** the service account's API key. Agents call `api.atlassian.com` with it, the tool gateway sends it to the Rovo MCP server, and kora checks a linked person's site access with it.
- **`atlassian.webhookSecretRef`:** the secret set on the Jira webhook. kora verifies every delivery's `X-Hub-Signature` with it.
- **`accountLinking`:** the client of the 3LO app. An Atlassian integration refuses `emailMatching`.
- **`endpoints.mcp`:** the one endpoint an Atlassian integration lets you override.
- **`displayName`:** defaults to `atlassian.site`.

Point the webhook at the trigger source's URL. The 3LO app's callback URL is the one a GitHub App uses. The tool gateway sends the key as `Authorization: Bearer` to `https://mcp.atlassian.com/v2/mcp?tools=all`. That endpoint lists every tool the key's scopes allow.

- A Jira retry carries the same `X-Atlassian-Webhook-Identifier` and starts no second run.
- kora refuses a delivery whose `self` URLs name another site, and the source records the reason.
- A trigger listens for `jira:issue_created`, `jira:issue_updated`, `jira:issue_deleted`, `comment_created`, `comment_updated` or `comment_deleted`.
- An issue or comment change made by an app, such as Automation for Jira or the service account, or by a service desk customer starts no run. A `comment_deleted` event names no actor and starts runs whoever deleted the comment.
- Events outside these six, such as worklog events, start no run.
- A run started from an issue or comment event links the issue by its key, such as `KORA-12`.
- The sender is the Atlassian account in the payload: the actor of an issue event and the editor or author of a comment.
- Agents call Jira at `https://api.atlassian.com/ex/jira/<cloudId>/rest/api/3/...`, where a `read` grant allows `GET` and `HEAD`. Search with `GET /rest/api/3/search/jql`.
- Changes an agent makes through the key appear in Atlassian under the service account.
- kora does not check the `cloudId` an agent sends. A service account with access to several sites lets agents reach each of them.
- The key expires on the date set in Atlassian. Rotate it in Atlassian and update the Secret.

## Override endpoints

`spec.endpoints` points an integration at a self-hosted, enterprise or data-residency system. Every field is optional:

- **`endpoints.api`:** the base URL of the system's API. kora mints installation tokens and reads a person's account there. The defaults are `https://api.github.com`, `https://slack.com/api`, `https://api.plane.so` and `https://gitlab.com`.
- **`endpoints.oauthAuthorize`:** the sign-in page a person is sent to when they link an account. The defaults are `https://github.com/login/oauth/authorize`, `https://slack.com/oauth/v2/authorize`, `<Plane API origin>/auth/o/authorize-app/` and `<GitLab origin>/oauth/authorize`.
- **`endpoints.oauthToken`:** the endpoint that exchanges the sign-in code. The defaults are `https://github.com/login/oauth/access_token`, `https://slack.com/api/oauth.v2.access`, `<Plane API origin>/auth/o/token/` and `<GitLab origin>/oauth/token`.
- **`endpoints.mcp`:** the MCP server endpoint. A GitHub or Slack integration that sets `endpoints.api` and no `endpoints.mcp` projects no MCP server. A Plane integration uses `<endpoints.api origin>/mcp/http/api-key/mcp`, and a GitLab integration `<endpoints.api origin>/api/v4/mcp`. A declared `endpoints.mcp` has no query string.

A value is an `https` URL to a public host name, or a URL to a Service in the integration's own namespace, such as `http://slack-mcp.kora-tenant-example.svc:8080/mcp`. The operator accepts the Service only when it is a `ClusterIP` Service with a selector. `endpoints.mcp` always accepts a Service. `api`, `oauthAuthorize` and `oauthToken` accept one only when the install sets the chart value `integrations.allowInNamespaceProviderEndpoints`. The value is off by default and is meant for development and test clusters that run a stand-in provider.

On a mesh with `istio.outboundTrafficPolicy: REGISTRY_ONLY`, the chart registers `api.github.com`, `github.com`, `slack.com`, `api.plane.so`, `gitlab.com`, `auth.atlassian.com` and `api.atlassian.com`, and the operator registers each MCP endpoint host. Add your own `ServiceEntry` in the kora system namespace for an `api`, `oauthAuthorize` or `oauthToken` host you declare.

## Start runs from its events

A `Trigger` names the integration in `spec.integration`:

```yaml
apiVersion: runkora.io/v1alpha1
kind: Trigger
metadata:
  name: review-on-pr
  namespace: kora-tenant-example
spec:
  integration: github-example-org
  eventType: pull_request
  match:
    action: [opened, synchronize]
  agent: code-reviewer
  promptTemplate: "Review {{ pull_request.html_url }}"
```

A webhook trigger sets exactly one of `integration` and `source`. A trigger on a Slack integration listens for the `mention` and `direct_message` events. A trigger on a Plane integration listens for an event such as `workitem.updated` or `workitem.comment.created`. A trigger on a GitLab integration listens for an event such as `note` or `merge_request`, and one on an Atlassian integration for an event such as `comment_created`. In the console, the trigger wizard lists the integration's source beside the other sources. See [Create a trigger](create-a-trigger.md) for filters, prompts and routing.

## Show run state on GitHub

A delivery from a GitHub integration that starts or joins runs shows their state on the item it came from. Every trigger on the integration does this with no setup.

- **Pull requests:** each agent gets one check run on the head commit, named `kora / <agent>`. It moves from queued to in progress to completed with the run's conclusion, and its details link opens the run. A run that waits for a reply completes the check. A new push completes the older commit's check run as `skipped`.
- **Issues and comments:** one reaction shows all the runs. The first rule that matches sets it: `eyes` while any run is queued or works, `confused` when a run failed or needs attention, including a run that waits for a reply after a failed turn, `rocket` while any run waits for a reply, and `rocket` when every run succeeded or was cancelled.
- **Stop and Re-run:** a working check run carries a **Stop run** button, and GitHub's **Re-run** on a check run starts its agent again on the same event. A press acts as the presser's linked kora account and needs that account's `agents:runs:<agent>:write` scope. A Re-run also needs that scope for every agent the trigger starts now, and the presser must pass the trigger's sender restriction. The presser needs a live kora session in the tenant: a person who has not signed in within the refresh token lifetime, or whose sessions were revoked, is refused. A press from an unlinked account, or from one without the scope, changes nothing. Each press records a `triggers.feedback.action.v1` event.

The GitHub App needs the `checks: write`, `issues: write` and `pull_requests: write` permissions and the `check_run` event, and a `github.permissions` ceiling must include them. A failed write records a `triggers.feedback.write.v1` event and changes no run. A `check_run` or `check_suite` trigger does not fire for kora's own check runs. Set `feedback.enabled: false` to write nothing back.

## Show run state on Slack

A mention or a direct message that starts or joins runs shows their state on that message. A reply in a thread shows the state of the runs it joined on the reply itself.

- **Reaction:** one reaction shows all the runs: `eyes` while a run works, `x` when a run failed or ran out of budget, including a run that waits for a reply after a failed turn, `hourglass_flowing_sand` while a run waits for a reply, and `white_check_mark` when every run succeeded. A reply that resumes a waiting run moves the reaction back to `eyes`.
- **Run link:** when a run of the message starts working, the sender gets an ephemeral message in the thread with a link to the run. A thread gets one link per run: a reply that joins a run the thread already has a link for gets none, and a reply that starts a new run gets that run's link.

The bot token needs the `reactions:write` and `chat:write` scopes, and the bot must be a member of the channel. An integration without `slack.botTokenRef` writes nothing back. A failed write records a `triggers.feedback.write.v1` event and changes no run. Set `feedback.enabled: false` to write nothing back.

## Give agents access

The integration's connection and MCP server have the integration's name. An agent or an environment grants them as it grants any other connection or MCP server:

```yaml
connectors:
  - connection: github-example-org
    actions: [read, write]
mcpTools:
  - server: github-example-org
    tools: [create_issue]
```

An integration grants nothing by existing. An agent reaches GitHub only with a scope on the connection, and calls a tool only with a scope on the MCP server. See [Policy and roles](policy-and-roles.md).

## Link accounts

A person links their GitHub, Slack, Plane, GitLab or Atlassian account on their profile in the console by signing in to that system. kora reads the account and then discards the token of that sign-in. A Slack sign-in must be to the integration's workspace, a Plane account must be a member of the integration's workspace, a GitLab account must be an active member of the integration's group and not a bot, an Atlassian account must be an active person with product access on the integration's site, and kora refuses an account that another person has already linked.

- Each person holds one account in each integration. Linking a second account replaces the first.
- **Unlink** on the profile removes the person's link.
- With `emailMatching`, a Slack sender with no link is matched to the kora user whose identity provider email equals the sender's confirmed Slack email. The bot token needs the `users:read` and `users:read.email` scopes. kora stores the match at the sender's first event, and the profile then shows the account as linked by email. A link replaces the match. Turning `emailMatching` off stops kora from using stored matches.
- The page of an integration with `accountLinking` lists every member of the tenant and whether they have linked an account. The list needs `identity:users:read`.
- Deleting the `Integration` removes its links. An integration declared again under the same name starts with no links.

A delivery from a linked or matched account records the person, and so does the run it starts. Events sent before a person links stay unmatched. The run keeps the trigger as its creator and the integration's access, and the link grants the person nothing. See [Runs and sessions](../concepts/runs-and-sessions.md#who-started-a-run) for where the person appears.

## Check status

```bash
kubectl get integrations -n kora-tenant-example
kubectl describe integration github-example-org -n kora-tenant-example
```

An integration reports three conditions:

- **`Accepted`:** the spec is valid and the namespace belongs to a tenant. The reasons when false are `Invalid` and `UnknownTenant`.
- **`Projected`:** the children the integration projects exist with the current spec. The reasons when false are `SecretNotFound`, `NameConflict` and `ChildNotReady`.
- **`Ready`:** the trigger source is ready and any MCP server is registered. When false, the reason is that of the condition that is false.

`NameConflict` means a `TriggerSource`, `Connection` or `MCPServer` that the integration does not own already has its name.

The console's **Integrations** page has three tabs. **Integrations** lists each integration with the triggers and agents that use it and any fault with its cause. **Connections** (`/integrations?tab=connections`) and **MCP servers** (`/integrations?tab=mcp-servers`) list the tenant's connections and MCP servers, including those an integration projects. Reading the integrations needs `platform:integrations:read`. `GET /api/v1/integrations` and the `integrations.list` and `integrations.get` tools in the kora MCP server return the same list.

Deleting an `Integration` deletes the children it projects and its account links. Its triggers stay and stop firing.

## Reference

See [Integrations: Contract and Projection](../adr/2026-12-01-integrations-contract-and-projection.md) for how the operator projects an integration, and [Integration Account Links and Run Attribution](../adr/2026-12-01-integration-account-links-and-run-attribution.md) for account links.
