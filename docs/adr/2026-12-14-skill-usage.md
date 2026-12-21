# Skill and Bundle Usage

**Status:** Accepted  
**Date:** 2026-12-14  
**Deciders:** Justin Wilkin  
**Technical Story:** [Skill and Bundle Usage](../prd/skill-usage.md)

## Context

[Skill Bundles](2026-11-26-skill-bundles.md) records the winning session's bundle membership and delivered revisions in `runs.skills`. A bundle can change between runs. Several bundles can supply the same skill to a run.

The [ACP harness protocol](2026-11-07-acp-agent-harness-protocol.md) delivers tool calls in updates. The adapters expose different evidence of a skill load. The generic command view can discard the file location before the service stores the event. A session load can replay earlier updates.

Usage introduces a read of run data from the Skills page. The [agents authorisation model](2026-06-04-orbit-agents-authorization-model.md) determines which runs the caller can read. The change keeps the run's principal, delegation, credential handling and skill delivery permissions intact.

## Options Considered

1.  Count bundle resolution and blob downloads in the skills service. Resolution establishes availability. A cache hit can fulfil a run without a download. Neither operation records a skill invocation.
2.  Reconstruct usage from tool transcripts at read time. The query would read every candidate run's events. Historical events can lack the adapter fields needed to identify a skill.
3.  Capture structured evidence during tool translation and index confirmed loads alongside run attachments. This adds writes to the agents database. The dashboard can query a period without retrieving transcripts.

## Decision

Use option 3. Session manager will recognise a successful load while the adapter fields are available. The agents service will verify attribution against the run snapshot and own the usage queries.

### Evidence

*   Claude Code will supply the native `Skill` call and its `skill` input.
*   OpenCode will supply the native `skill` call and its `name` input. The reported skill directory must identify the delivered skill.
*   Codex can report a read of a specific `SKILL.md` under the run's skill root. A structured location identifies the file, but a successful command can return just one line. A command string or a reference to a different directory cannot establish a load.

The translator will retain the call identity across updates. It will attach the name, harness and evidence kind to the successful `tool_result`. Native loads and manifest reads will retain separate evidence kinds. Failed, incomplete and replayed calls produce no new usage. The translator will omit prompts, commands, file contents and raw adapter output from the usage metadata.

### Amendment 1. Complete manifest reads across harnesses

A shell can return a skill without reporting a file location. A file location alone can describe a partial read. Session manager compares the returned content with the Git blob ID of the delivered `SKILL.md` before the event store truncates the tool result. It uses the session's verified file metadata and keeps the contents out of usage metadata.

Claude Code, Codex and OpenCode each contribute at most one load per successful tool call. Native skill calls retain `native` evidence. An explicit file read requires the exact delivered path and complete matching content for `manifest_read`. A shell result that matches one unique delivered manifest records `manifest_content`. The comparison accounts for a final newline omitted by the adapter.

Command text, partial output, ambiguous matches and silent preloads contribute no invocation. A content match shows that the tool returned the instructions. It cannot establish how the agent used them.

The run still supplies the agent identity. Skill delivery and run visibility still require the existing policy decisions. Matching uses no new credentials or connections.

### Storage

The agents service will index the recorded attachment when it saves the winning session configuration. The index will retain bundle slugs and skill identities by Marketplace and path. Empty bundles and unavailable skills still contribute to the relevant attachment counts.

The service will accept a load only when the name identifies one delivered skill in the run snapshot. It will store one invocation for the run, parent tool call and tool call ID. A root call has an empty parent. A repeated delivery of that identity will leave one invocation. The event and its projection will commit together.

The invocation will retain its event time, call lineage, harness, evidence kind and reference to the delivered revision. Membership comes from the run snapshot. A shared skill can contribute to each attached bundle. A query for that skill will count each call once across those bundles.

The records follow the run's lifetime. Earlier runs without tracking data remain untracked. The service will not infer historical loads from current bundle definitions or transcript text.

### Reads and access

The agents service will expose `GET /api/v1/runs/skill-usage`. The route will require `skills:read` at the edge and in the service. The caller will select one bundle slug or one Marketplace and skill path.

The service will use `RunService.readableRunScope` and the run list's SQL visibility predicate. Every query will restrict the tenant and exclude deleted runs before grouping, counting, filtering or paging. The same rule applies to option lists. The existing run detail read will expose per-skill counts under its run access check.

The period will select runs by start time in UTC. The query will count distinct attached runs and runs with at least one confirmed invocation. It will return the period totals, time buckets, breakdowns and a page of matching runs. History filters will affect only the matching count and the history page. Sorting will use a stable run identifier to resolve ties.

The dashboard will forward the caller's identity through the existing backend client. The two Usage tabs will load their data on demand. Run links will open the existing run page. Storybook will supply fixtures through the same component contracts.

## Consequences

*   An indexed attachment can contribute to the denominator without any recorded calls.
*   Silent preloads remain invisible to usage reporting. A manifest read does not establish how the model used the contents of a skill.
*   Each adapter change can affect measurement. Replay tests will cover completed calls, partial updates, failure, repeated delivery and unrelated reads.
*   The agents database will store membership and invocation rows in addition to the run record. PostgreSQL tests will cover visibility, shared skills, aggregate counts and paging.
