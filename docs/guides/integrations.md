# Connect GitHub and Slack

An `Integration` connects a tenant to one GitHub organization or one Slack workspace. From one declared resource kora projects the children the outside system supports and links a person's account there to their kora account. A GitHub integration projects a trigger source that receives the organization's events, a connection agents use to call GitHub, and an MCP server that gives agents GitHub's tools. A Slack integration projects a trigger source and, with a bot token, an MCP server that gives agents Slack tools.

GitHub and Slack are available only as integrations. A `TriggerSource` with the provider `github` or `slack`, and a `Connection` with the adapter `github_app`, exist only as the children of an `Integration`. The API, the console and the cluster refuse one declared on its own.

The following guide assumes kora is installed and your tenant exists. See [Tenants](tenants.md) to create one.

## Name an integration

The projected trigger source, connection and MCP server take the integration's name. Agent grants and tool scopes use that name, such as `connection:<name>:contents:read` and `mcp:<name>:<tool>:use`. Name a GitHub integration after its organization, such as `github-example-org`, and a Slack integration after its workspace, such as `slack-engineering`.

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
- **`slack.botTokenRef`:** the app's bot token. Agents call Slack tools with it, kora reads the name of an unmatched Slack sender with it, and `accountLinking.emailMatching` requires it.
- **`accountLinking`:** the app's OAuth client. Add `users:read` under the app's user token scopes. A person who links grants it, and kora reads their Slack name with it and then discards the token.
- **`accountLinking.emailMatching`:** set `true` to match a Slack sender to the kora user with the same verified email.
- **`endpoints.mcp`:** another MCP server for Slack tools. Set its credential under `tools.auth.headers`, in the shape [Register an MCP server](register-mcp-server.md#servers-that-need-a-credential) describes.

The app's Events API request URL and its redirect URL take the same two values as a GitHub App's webhook URL and callback URL.

The Slack MCP server is kora's own server in the kora system namespace. The tool gateway sends it the integration's bot token on each call, and the server stores no token. It runs `slackMcp.replicas` pods (default 1) while at least one Slack integration with a bot token uses it, and runs no pod otherwise. Above 1 the chart adds a PodDisruptionBudget that keeps one pod during a node drain. The chart value `slackMcp.enabled: false` leaves the server out, and Slack integrations then project no MCP server without `endpoints.mcp`. It serves six tools: `conversations_add_message`, `conversations_replies`, `conversations_history`, `reactions_add`, `users_search` and `channels_list`.

- Give the bot token these scopes for all six tools: `chat:write`, `channels:history`, `groups:history`, `im:history`, `mpim:history`, `reactions:write`, `users:read`, `users:read.email`, `channels:read`, `groups:read`, `im:read` and `mpim:read`.
- The bot reads and posts only in the channels it is a member of.
- A tool takes a channel ID such as `C0123456789`. `channels_list` finds the ID of a channel by its name.

## Override endpoints

`spec.endpoints` points an integration at a self-hosted, enterprise or data-residency system. Every field is optional:

- **`endpoints.api`:** the base URL of the system's API. kora mints installation tokens and reads a person's account there. The defaults are `https://api.github.com` and `https://slack.com/api`.
- **`endpoints.oauthAuthorize`:** the sign-in page a person is sent to when they link an account. The defaults are `https://github.com/login/oauth/authorize` and `https://slack.com/oauth/v2/authorize`.
- **`endpoints.oauthToken`:** the endpoint that exchanges the sign-in code. The defaults are `https://github.com/login/oauth/access_token` and `https://slack.com/api/oauth.v2.access`.
- **`endpoints.mcp`:** the MCP server endpoint. An integration that sets `endpoints.api` and no `endpoints.mcp` projects no MCP server.

A value is an `https` URL to a public host name, or a URL to a Service in the integration's own namespace, such as `http://slack-mcp.kora-tenant-example.svc:8080/mcp`. The operator accepts the Service only when it is a `ClusterIP` Service with a selector. `endpoints.mcp` always accepts a Service. `api`, `oauthAuthorize` and `oauthToken` accept one only when the install sets the chart value `integrations.allowInNamespaceProviderEndpoints`. The value is off by default and is meant for development and test clusters that run a stand-in provider.

On a mesh with `istio.outboundTrafficPolicy: REGISTRY_ONLY`, the chart registers `api.github.com`, `github.com` and `slack.com`, and the operator registers each MCP endpoint host. Add your own `ServiceEntry` in the kora system namespace for an `api`, `oauthAuthorize` or `oauthToken` host you declare.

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

A webhook trigger sets exactly one of `integration` and `source`. A trigger on a Slack integration listens for the `mention` and `direct_message` events. In the console, the trigger wizard lists the integration's source beside the other sources. See [Create a trigger](create-a-trigger.md) for filters, prompts and routing.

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

A person links their GitHub or Slack account on their profile in the console by signing in to that system. kora reads the account and then discards the token of that sign-in. A Slack sign-in must be to the integration's workspace, and kora refuses an account that another person has already linked.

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
