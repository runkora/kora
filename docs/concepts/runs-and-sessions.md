# Runs and sessions

In runkora, a run is a single unit of work performed by an agent. Runs are durable and work in the background. A run can take minutes or hours, preserves its history as a durable log and can be observed by anyone with access while it completes its task. A session is the live agent working on a run. The session only exists while the agent is running, and everything it does is recorded against the run.

Agent runs in kora are started by triggers, from events like a pull request, an alert or a schedule, and can also be started through the API or manually by a user. A new run waits as `pending` until its agent has capacity, then moves through `starting` to `active` once its session is running. Agent runs can queue behind active sessions whilst capacity is freed, with configurable defaults for platform teams to customise this behaviour.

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
| `completed` | The run ended cleanly | |
| `failed` | The run hit an error it could not recover from | |
| `budget_exhausted` | The run reached its budget limit | |
| `terminated` | A person or the platform terminated the run before it ended | |

An `idle` run is healthy. Its session stays alive waiting for the next message until the idle timeout completes the run, after 20 minutes for a run a person started and 5 minutes for a run a trigger started. A person who messages a triggered run moves it onto the 20 minute timeout. A `budget_exhausted` run has not failed, but has used all the budget it was given.

## Cold agents

An agent that has had no run in progress for a while is cold. A cold agent has no pods, and its configuration, identity and run history stay as they are. Its first run after that binds a pod from the tenant's pool of ready pods. The run stays `starting` while this happens, and the run page shows the activity as "Waking the agent". The wake takes a few seconds, and then the run continues as any other.

A cold agent loses the files that finished runs left in its pod's workspace. A run's own work lives in its [sandbox](sandboxes.md), which is separate from the pod. Platform teams set how long an agent idles before it goes cold. See [prepare your cluster](../guides/prepare-your-cluster.md#size-the-agent-pod-pool).

## Working with a run

| Action | When | Who |
| --- | --- | --- |
| Send a message | While the run is `active` or `idle` | Anyone with access to the run. For a [delegated](identity.md) agent, only the person who started it. |
| Interrupt | While the run is `active` | The same people who can send a message |
| Terminate | Any state before the run ends | Anyone with access to the run. For a delegated agent, the person who started it or someone who can read every delegated run. |

A delegated agent acts with the authority of the person who started the run. Messages from anyone else are refused.

Terminating a live run ends it as `terminated`, and a run that already ended keeps its state. A terminated run keeps its events and stays readable by its ID. It is left out of run lists and run statistics.

## Run sources

A run started by a [trigger](../guides/create-a-trigger.md) links back to the event that started it, such as a GitHub pull request, a Slack message or an Alertmanager alert. When the event has them, the links also cover the pull request, repository and branch. When a trigger sends another event to the same run, that event's links are added. A run started by a person or through the API has no links.

Only kora can add links to a run.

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
