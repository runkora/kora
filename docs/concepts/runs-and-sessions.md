# Runs and sessions

In runkora, a run is a single unit of work performed by an agent. Runs are durable and work in the background. A run can take minutes or hours, preserves its history as a durable log and can be observed by anyone with access while it completes its task. A session is the live agent working on a run. The session only exists while the agent is running, and everything it does is recorded against the run.

Agent runs in kora are started by triggers, from events like a pull request, an alert or a schedule, and can also be started through the API or by a person from the console's chat page. A new run waits as `pending` until its agent has capacity, then moves through `starting` to `active` once its session is running. Agent runs can queue behind active sessions whilst capacity is freed, with configurable defaults for platform teams to customise this behaviour.

Every run is completed by an agent harness, such as Claude Code, Codex, or OpenCode. kora starts the run with the agent's model, tools, environments and identity, orchestrating the agent harness for the lifetime of the session.

## States

```mermaid
stateDiagram-v2
    direction LR
    [*] --> pending
    pending --> starting
    starting --> active
    active --> idle
    idle --> active
    idle --> completed
    active --> completed
    active --> completing
    completing --> completed
    pending --> failed
    starting --> failed
    active --> failed
    idle --> failed
    active --> budget_exhausted
    pending --> terminated
    starting --> terminated
    active --> terminated
    idle --> terminated
```

| State | Meaning | Moves to |
| --- | --- | --- |
| `pending` | Waiting for the agent to have capacity | `starting` when capacity frees, `failed` after 180 seconds with no agent pod Ready or coming up, or `terminated` |
| `starting` | Starting its session | `active`, `failed` if it never finishes starting, or `terminated` |
| `active` | The agent is working | `idle` when the agent finishes its turn, `completed` when it exits cleanly, `failed` on an error, `budget_exhausted`, or `terminated` |
| `idle` | The agent is waiting for the next message | `active` on a new message, `completed` after the idle timeout, `failed` if the agent exits unexpectedly, or `terminated` |
| `completing` | The agent exited cleanly and kora is saving the session | `completed` |
| `completed` | The run ended cleanly | |
| `failed` | The run hit an error it could not recover from | |
| `budget_exhausted` | The run reached its budget limit | |
| `terminated` | A person or the platform terminated the run before it ended | |

An `idle` run is healthy. Its session stays alive waiting for the next message until the idle timeout completes the run, after 20 minutes for a run a person or another agent started and 5 minutes for a run a trigger started. An agent can set its own timeout for the runs a person or another agent starts, and a trigger can set one for the runs it starts. A person who messages a triggered run moves it onto the agent's timeout, else the 20 minute one. A message from another agent leaves the timeout unchanged. A `budget_exhausted` run has not failed, but has used all the budget it was given.

## Idle agents

When your agent has been idle for 30 minutes, kora releases its pods. Your agent keeps its configuration, identity and run history. Its next run takes longer to start while kora gives it a new pod, and the run page shows "Waking the agent" until the run starts. Files that earlier runs left in the agent's workspace are removed with the old pod. Your platform team can change the 30 minutes with `agents.scheduling.coldAfterSecs`. See [prepare your cluster](../guides/prepare-your-cluster.md#size-the-agent-pod-pool).

## Working with a run

| Action | When | Who |
| --- | --- | --- |
| Send a message | While the run is `active` or `idle` | Anyone with access to the run. For a [delegated](identity.md) agent, only the person who started it. |
| Interrupt | While the run is `active` | The same people who can send a message |
| Terminate | Any state before the run ends | Anyone with access to the run. For a delegated agent, the person who started it or someone who can read every delegated run. |

A delegated agent acts with the authority of the person who started the run. Messages from anyone else are refused.

Terminating a live run ends it as `terminated`, and a run that already ended keeps its state. A terminated run keeps its events and stays readable by its ID. It is left out of run lists and run statistics.

## Run sources

A run started by a [trigger](../guides/create-a-trigger.md) links back to the event that started it, such as a GitHub pull request, a Slack message or an Alertmanager alert. When the event has them, the links also cover the pull request, repository and branch. When a trigger sends another event to the same run, that event's links are added.

A run also gains links from what it does. A branch or pull request the run creates is recorded as `observed`, and a Jira or Plane key in a branch name or title that another run already holds is recorded as `inferred`. Runs that share an outside object form a chain, and each run in it shows the other runs' links as `inherited`, with the run each came from. A run started by a person or through the API has only the links it gains this way.

The run page lists the chain's runs that the reader can open, oldest first, and names the run each inherited link came from.

Only kora can add links to a run.

## Who started a run

A run a person starts records that person. A run a trigger starts records the trigger and the delivery that started it. When the trigger listens on an [integration](../guides/integrations.md)'s source, the run also records the sender: the GitHub, Slack, Plane, GitLab or Atlassian account that caused the event, the kora user it was matched to, and the match method (`link`, `email` or `none`). A later event that joins the run records its own sender on its message, and the run keeps the sender it started with.

The match is a record. The run's creator stays the trigger, and the matched person gains no access to the run and is charged no budget.

The agent reads the sender in the header kora puts before each trigger message:

```text
[kora: from trigger pr-review (id 3f9c2a71), delivery 7b21e0d4, sent by Dana Lee (linked account)]
[kora: from trigger slack-mentions (id 51ad9e02), delivery 0e4f6c13, sent by Slack account dana (not linked to a person)]
```

A linked sender appears as the person's display name and how the account was linked. An unmatched sender, and a matched person whose display name kora fills from their subject, appear as the provider and the name of the outside account. The sender chooses that name. A Slack sender's name comes from the integration's bot token, and with no `slack.botTokenRef` an unmatched Slack sender adds nothing to the header. The header carries no outside user id and no kora user id.

`GET /api/v1/runs` and `GET /api/v1/runs/stream` take `mine=true`, and keep the runs the caller created or whose sender was matched to the caller; the Runs tab's Mine chip sends it. They also take `started_by_user`, a user id or `me`, and keep the runs the caller can already read whose sender was matched to that person. Their `q` search also matches the sender's name and the matched person's display name. `GET /v1/analytics/started-by` totals the model usage of trigger-started runs for each matched person and needs `platform:analytics:read`. In the kora MCP server, `runs.list` takes the same `mine` and `started_by_user` arguments and `analytics.started_by` reads the same usage.

## Grades

A run of an agent that has [Graders](graders.md) is graded when it ends. Each Grader gives the run a verdict of `pass`, `fail` or `uncertain`, or a status such as `not_applicable` when it does not apply. A run that has not ended has no grade. The run page shows the grades in its rail, and the agent's Runs tab can filter runs by grade.

## When a run ends

When a run ends, its [sandbox](sandboxes.md) and anything installed or cached inside it are deleted. If the agent stops unexpectedly, kora marks the run as `failed`.

## Related decisions

- [Run and session lifecycle](../adr/2026-05-11-run-and-session-lifecycle.md)
- [Run scheduling](../adr/2026-10-12-run-scheduling.md)
- [Run sources](../adr/2026-11-07-run-sources.md)
- [Graders](../adr/2026-11-19-graders.md)
- [Agent cold tier](../adr/2026-11-22-agent-cold-tier.md)
- [Message sender header](../adr/2026-11-27-message-sender-header.md)
- [Integration account links and run attribution](../adr/2026-12-01-integration-account-links-and-run-attribution.md)
