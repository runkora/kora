# Create an agent

![Creating an agent in the kora console](https://assets.runkora.io/docs/guides/agent-create.gif)

In runkora, an agent is defined by its identity, its instructions and model, the tools and systems it may reach, and the limits kora enforces while it runs. Each agent gets a verified identity and its own workload in your tenant before it can touch a single tool. Open **Agents** and choose **New agent** to start the builder. The builder saves a draft as you go. Close it at any point and resume the draft from **Drafts** on the agents page.

## Identity

Give the agent a display name and a slug. The slug names the agent's workload in Kubernetes. It uses lowercase letters, digits and hyphens, and is at most 52 characters. The description is optional and shows in the catalogue. It also drives routing. When a [trigger lets kora choose](create-a-trigger.md#choose-the-agent) the agent, a decision model picks between the candidate agents by their descriptions. Describe what the agent is responsible for in a sentence or two. The trigger wizard warns when a candidate's description is under 40 characters.

The [identity model](../concepts/identity.md) you choose here is permanent.

| Model | Acts with | Started by | Scope you need |
| --- | --- | --- | --- |
| `autonomous` | Its own granted access | People, triggers and automated sources | `agents:types:autonomous:write` |
| `delegated` | The access of the person who runs it, and their budget | A person only | `agents:types:delegated:write` |

## Behaviour

Write the system instructions that describe how the agent works, then choose the framework and the model. The framework is the agent harness kora runs: Claude Code, Codex or OpenCode. The model list shows the models your platform team has enabled. kora grants the agent access to the model you pick. Changing the framework or the model later rolls the agent's pods, and runs in progress finish on the old pods.

### Idle timeout

A run's session closes after it has been idle for a while. A run a person or another agent starts takes the install's `agents.idleTimeout.manualSecs` (1200 seconds by default). Set `idleTimeoutSecs` on an agent (1 to 86400 seconds) to give its runs their own timeout, for example 300 seconds on a sub-agent that a parent run starts, so its sandbox is freed sooner. In an `Agent` resource the field is `spec.idleTimeoutSecs`. Through the API it is `idle_timeout_secs`, and sending `0` on an update clears it. The timeout does not apply to a run a trigger starts: that run takes the trigger's `idleTimeoutSecs`, else the install's `agents.idleTimeout.triggerSecs`. A message from a person moves a trigger run to the agent's timeout. A message from another agent leaves a run's timeout unchanged.

## Tools and access

The agent can only reach what you grant here. Every request is checked against these grants before it runs.

- **MCP servers:** grant a whole server or individual tools. Each tool you grant becomes a scope such as `mcp:github-example-org:create_issue:use`.
- **Connections:** grant the actions the agent may take on each connected system. For systems such as GitHub, you can narrow the grant to selected repositories. The agent never sees the connection's credential.
- **Network egress:** choose `None` for platform services only, `Allowlist` for the hosts you list, or `Open` for any host. Credentialed systems are still reached only through connections.
- **Environments:** attach the [environments](../concepts/sandboxes.md) the agent may run its sandboxes in. The first one becomes the default. An agent with none runs on the `kora-base` image at the default size.
- **Skill bundles:** assign up to 50 [skill bundles](register-skill-marketplace.md#bundle-skills) by slug. Through the API the field is `bundles`. Assigning a bundle requires `skills:bundle:<slug>:use` or the covering `skills:bundle:use` scope. A missing use scope returns `403`. A create or update that adds a slug the tenant has no bundle for returns `400`, and `503` when the bundles cannot be read. On an update, leaving `bundles` out keeps the assignment and an empty list clears it. A deleted bundle's slug stays on the agent and is left out of reads, and an update may send it back. `GET /api/v1/agent-types?bundle=<slug>` lists the agents assigned a bundle.

The effective access panel shows what the agent can reach once its environments' hosts and connections are added to its own.

## Guardrails

Every guardrail is optional. Switch on the ones you want kora to enforce.

| Guardrail | What it limits |
| --- | --- |
| Agent budget | Total spend per week or month |
| Run budget | Spend on a single run |
| Capacity | Concurrent runs of the agent across all its pods. The service default is 20. |
| Repeated calls | The same tool call with the same result in a row. kora warns after 4 and pauses the run after 8 unless you set your own. |
| Wait loops | Waits that make no progress. kora warns after 6 and pauses after 12 unless you set your own. |

## Review and create

Review the configuration and choose **Create agent**. kora checks that you hold every scope the agent would hold, then creates the agent. It shows as provisioning while kora sets up its identity and access, then becomes active and ready to run.

You can also create an agent through the API with `POST /api/v1/agent-types`, or with the `agents_create` tool in the kora MCP server.
