# Event spine

The event spine records platform events and delivers them to readers and triggers. Producers write each event in the same transaction as the change it describes. The `kora-events` service copies events into an ordered log, serves the log to the console and the API, and streams it to `kora-triggers`. See [events](../concepts/events.md) for what an event is.

![Event spine](../diagrams/event-spine.svg)

## Recording

A service calls `Publish` from `internal/platform/events` inside the transaction of its change. `Publish` builds the envelope from the caller's platform token and writes it to the `event_outbox` table. A rolled-back change leaves no row.

A producer with no database change to join calls `PublishOnce`. It derives the event id from a key, and a repeated key records nothing. Budget thresholds, sandbox deletion and declared resource failures use it.

## Relay

Every `kora-events` replica runs the relay, and an advisory lock lets one relay at a time. The relay moves outbox rows into the `events` table in order and gives each a `seq`. One writer means `seq` has no gaps. A row that cannot be relayed moves to `event_outbox_dead` with the reason.

The relay runs on each outbox notification and every second.

## Delivery

Each replica listens for new events and fans them out to its open streams.

| Reader | Route |
| --- | --- |
| Console, API and kora MCP server | `GET /v1/events`, `GET /v1/events/{id}` and the `GET /v1/events/stream` server-sent stream. All need `events:read` |
| Any authenticated caller | `GET /v1/events/types`, the type catalog and each type's JSON Schema |
| `kora-triggers`, `kora-agents` | `GET /internal/v1/events/stream`, every tenant's events in `seq` order |

The public stream resumes from `Last-Event-ID`. A stream with no start point opens with a frame that carries only its start position as `id`. The internal stream is open only to the `kora-triggers` and `kora-agents` identities, and `kora-agents` reads only the `agents.run` category for the live runs list.

## Event triggers

`kora-triggers` runs two consumers of the internal stream. Each has its own lock, so one replica at a time runs each, and its own cursor.

- **Event triggers:** reads every category. A restart replays from the cursor, and delivery dedup drops events it already handled.
- **Integration feedback:** reads `agents.run` and sets the state of each run on the items its deliveries came from ([Integration Feedback](../adr/2026-12-05-integration-feedback.md)). A new cursor stores the head of the log before the first event, and a restart replays from the cursor.

For each event, the event trigger consumer matches the tenant's event triggers of that type against the event's fields. A match records one delivery and goes through the same admission, routing and auto-pause as any other trigger. Two guards decide whether a trigger fires:

| Guard | Rule | Delivery outcome |
| --- | --- | --- |
| Own runs | Skip an event whose `koratriggers` holds this trigger, unless `ignore_own_runs` is off | `filtered`, reason `own_run` |
| Chain depth | Skip an event with `korachaindepth` of 5 or more | `filtered`, reason `chain_depth` |

A run started by an event trigger records the event as its cause, with a chain depth one higher than the event's. Every event about the run carries both. When an agent causes an event through the kora MCP server, the tool gateway passes the run id and the event records it as `koraactingrun`. The consumer then reads that run's chain before the guards run.

```mermaid
sequenceDiagram
    autonumber
    participant P as producer
    participant EV as kora-events
    participant TR as kora-triggers
    participant AG as kora-agents
    P->>P: Publish writes event_outbox in the change's transaction
    EV->>EV: relay assigns seq and writes the event to events
    EV-->>TR: event on the internal stream
    TR->>TR: match the tenant's event triggers on type and fields
    TR->>TR: loop guards: own runs, chain depth below 5
    TR->>AG: start the run (chain depth + 1, event as cause)
```

## Retention

An hourly sweep deletes events and dead-letter rows older than the tenant's retention. A tenant sets it with `spec.events.retentionDays` on its `KoraTenant`, and every other tenant uses `koraEvents.retention.defaultDays`, 30 by default.

## ADRs

[event-spine](../adr/2026-11-06-event-spine.md), [runs-list-live-stream](../adr/2026-11-25-runs-list-live-stream.md), [run-activity-events](../adr/2026-09-29-run-activity-events.md).

## See also

- [Events](../concepts/events.md) and [event types](../reference/events.md).
- [Create a trigger](../guides/create-a-trigger.md) for platform event triggers.
- [MCP tool gateway](mcp-tool-gateway.md) for the events tools.
