# Events

An event records something that happened in a tenant, such as a run failing, an agent being created or a person signing in. Each event says what changed and who caused it. Events show on the **Events** page, and [platform event triggers](../guides/create-a-trigger.md#set-up-the-event) can start runs from them.

Events are CloudEvents 1.0 documents. Each type is named `<domain>.<entity>.<event>.v<N>`, such as `agents.run.failed.v1`, and `<domain>.<entity>` is its category. See [event types](../reference/events.md) for every type and attribute, and [event spine](../architecture/event-spine.md) for how events are recorded and delivered.

## What is recorded

kora records an event in the same transaction as the change it describes. A change that rolls back has no event, and a committed change always has one.

Events cover runs, sandboxes, agents, environments, Graders, triggers, webhook sources, failed or denied trigger deliveries, budgets, sign-ins, personal access tokens, delegations, tenant switches, grants, roles, the tenant budget and declared resources that failed to apply. Tool calls and model calls are not events. They stay in the run's history and the inference usage log.

An event's payload holds the resource after the change, and the fields an update changed. It never holds a secret.

## Reading events

| Surface | What it gives |
| --- | --- |
| **Events** page | A live feed with history, category tabs, filters and a detail view |
| `GET /v1/events` | A page of events, newest first, with filters |
| `GET /v1/events/{id}` | One event |
| `GET /v1/events/stream` | A live stream of new events |
| `events.list`, `events.get` | The same list and read through the kora MCP server |

Reading events needs `events:read`, held by the `kora-operator` and `platform-admin` roles. A caller sees only its own tenant's events.

## Retention

Events are deleted after 30 days by default. The chart value `koraEvents.retention.defaultDays` changes it for the install, and `spec.events.retentionDays` on a `KoraTenant` changes it for one tenant. See [tenants](../guides/tenants.md).

## Triggers and loops

A platform event trigger starts a run when an event of its type matches its filters. That run can cause events of its own, and two guards stop a trigger from starting itself in a loop:

- A trigger ignores events about runs it started or messaged, unless **Ignore its own runs** is turned off.
- No trigger fires on an event five or more steps down a chain of trigger-caused events.

The guards only stop the trigger. The event is still recorded.

## Related decisions

- [Event spine](../adr/2026-11-06-event-spine.md)
- [Run activity events](../adr/2026-09-29-run-activity-events.md)
- [Runs list live stream](../adr/2026-11-25-runs-list-live-stream.md)
