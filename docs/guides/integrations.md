# Connect GitHub and Slack

An `Integration` connects a tenant to one GitHub organization or one Slack workspace. From one declared resource kora provides the trigger source that receives the system's events, the connection agents use to call it, the MCP server that gives agents its tools, and the link between a person's account there and their kora account.

GitHub and Slack are available only as integrations. A `TriggerSource` with the provider `github` or `slack`, and a `Connection` with the adapter `github_app`, exist only as the children of an `Integration`. The API, the console and the cluster refuse one declared on its own.

The following guide assumes kora is installed and your tenant exists. See [Tenants](tenants.md) to create one.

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
- **`github.webhookSecretRef`:** the App's webhook secret. kora verifies every delivery with it.
- **`github.permissions`:** an optional ceiling on what a token minted for an agent can do.
- **`accountLinking`:** the App's OAuth client. Leave the block out to turn account linking off.
- **`tools.enabled`:** set `false` to provide no MCP server.
- **`displayName`:** the account label the console shows, `github.owner` by default.

Set the App's webhook URL to the path in `status.webhookPath` on the API host. Set its callback URL to `https://<console host>/api/integration-links/callback` for account linking.

The GitHub MCP server is GitHub's hosted server. kora sends it a token minted from the integration's own GitHub App. Set `endpoints.mcp` to use another server, such as one you run for GitHub Enterprise Server.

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

- **`slack.teamId`:** the workspace ID.
- **`slack.signingSecretRef`:** the app's signing secret. kora verifies every request with it.
- **`slack.botTokenRef`:** the app's bot token, required only with `accountLinking.emailMatching`.
- **`accountLinking.emailMatching`:** set `true` to match a Slack sender to the kora user with the same verified email.
- **`endpoints.mcp`:** the MCP server that gives agents Slack tools. A Slack integration provides no MCP server without it. Set its credential under `tools.auth.headers`, in the shape [Register an MCP server](register-mcp-server.md#servers-that-need-a-credential) describes.

The app's Events API request URL and its redirect URL take the same two values as a GitHub App's webhook URL and callback URL.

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

A person links their GitHub or Slack account on their profile in the console, by signing in to that system. A run started by an event from a linked account records that person. The run keeps the integration's access, and the link grants the person nothing.

## Check status

```bash
kubectl get integrations -n kora-tenant-example
kubectl describe integration github-example-org -n kora-tenant-example
```

| Condition   | True when                                                    | Reasons when false                                |
| ----------- | ------------------------------------------------------------ | ------------------------------------------------- |
| `Accepted`  | The spec is valid and the namespace belongs to a tenant      | `Invalid`, `UnknownTenant`                        |
| `Projected` | The trigger source, connection and MCP server exist          | `SecretNotFound`, `NameConflict`, `ChildNotReady` |
| `Ready`     | The trigger source is ready and the MCP server is registered | The reason of the condition that is false         |

`NameConflict` means a `TriggerSource`, `Connection` or `MCPServer` that the integration does not own already has its name. The console's **Integrations** page lists each integration with the triggers and agents that use it and any fault.

Deleting an `Integration` deletes its trigger source, connection, MCP server and account links. Its triggers stay and stop firing.

## Reference

See [Integrations: Contract and Projection](../adr/2026-12-01-integrations-contract-and-projection.md) for how the operator projects an integration, and [Integration Account Links and Run Attribution](../adr/2026-12-01-integration-account-links-and-run-attribution.md) for account links.
