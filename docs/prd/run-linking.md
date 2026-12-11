# Run Linking - Product Requirements Document

**Status:** Approved (Amended 2026-12-11)  
**Created:** 2026-12-07  
**Last Updated:** 2026-12-11  
**Owner:** Justin Wilkin  
**Stakeholders:** Platform Team, trigger authors, integration authors

**Amended 2026-12-11:** The chain view non-goal is lifted. US-004 adds a chain view to the run page ([Run Chain View ADR](../adr/2026-12-11-run-chain-view.md)).

---

## Executive Summary

Run linking will connect runs that work on the same outside object, such as a Jira issue, a pull request, a branch or a Slack thread, into one chain. Every run in a chain will carry the sources of the other runs in it. Every trigger will emit its sources as telemetry on the event spine and on spans.

---

## Problem Statement

### Current State

A run records the sources that its own trigger delivery carries, and later deliveries that join the open run add theirs (see the [run sources ADR](../adr/2026-11-07-run-sources.md)). Only webhook and chat triggers compute sources. Event, scheduled and manual fires record none.

Runs started by separate deliveries have no relation. Coalescing and joins work within one trigger and reach only open runs. A source is a URL and a label with no typed identifier such as an issue key, a PR number or a branch name.

kora does not record what a run creates. The egress gateway sees a run push a branch or open a pull request and does not parse the result.

No span attribute and no event-spine event carries a run's sources.

### User Pain Points

*   **Broken history:** A Jira issue starts a spec review run, a status change starts a build run, the build run opens a pull request, and pull request events start review runs. A person looking at any one of these runs cannot see the others or the issue that started the work.
*   **No telemetry:** An operator cannot find the traces or events for a pull request or an issue.

---

## Goals and Objectives

### Primary Goals

1.  Runs that work on the same outside object belong to one chain within a tenant.
2.  Every run in a chain carries the sources of every other run in it.
3.  Every source records how kora obtained it.
4.  Every trigger emits its sources on the event spine and as span attributes.

### Success Metrics

None at this time.

### Non-Goals

*   Passing earlier runs' sources, outcomes or transcripts to the agent as context.
*   Filtering or searching runs by source.
*   Linking runs across tenants.
*   Removing an inferred link or splitting a chain.
*   Calling a provider's API to discover links the payload does not carry, such as the Jira development panel.

---

## User Stories

### US-001: See the whole chain from any run

**As a** tenant member,  
**I want** a run to show the sources of the runs related to it,  
**So that** I can move from a review run to the pull request, the build and the issue that started the work.

**Acceptance Criteria:**

*   [ ] A run started by a delivery that names an object an earlier run recorded joins that run's chain.
*   [ ] A run that creates a branch or opens a pull request records it as a source.
*   [ ] A branch name or pull request title that contains the key of an issue a run in the tenant already holds links the run to that issue's chain.
*   [ ] A new member of a chain gains the chain's sources, and every earlier run gains the new run's sources, including finished runs.
*   [ ] Each source shows whether kora took it from the run's own delivery, inherited it from another run or inferred it.
*   [ ] An inherited source identifies the run it came from.

### US-002: Find telemetry for an outside object

**As an** operator,  
**I want** trigger and run telemetry to carry the sources,  
**So that** I can query traces and audit events by outside object.

**Acceptance Criteria:**

*   [ ] The event-spine events for a run start and a delivery join carry the sources with their typed identifiers.
*   [ ] The trigger dispatch span and the run spans carry the sources as attributes.
*   [ ] Version control attributes follow the OpenTelemetry `vcs.*` conventions where one exists.

### US-003: Add linking to an integration

**As an** integration author,  
**I want** to define how my provider identifies its objects and matches references to them,  
**So that** runs from my provider link into chains without changes to the trigger or run code.

**Acceptance Criteria:**

*   [ ] An integration returns the typed objects a delivery is about.
*   [ ] An integration owns its matching rules for references in text, such as an issue key in a branch name.
*   [ ] An integration that defines no matching still records its exact objects.

### US-004: See a run's chain in the console

**As a** tenant member,  
**I want** the run page to list the other runs of the run's chain,  
**So that** I can open the run that started the work or a run that followed it.

**Acceptance Criteria:**

*   [ ] The run page lists the chain's runs in the order they started and shows the open run in its place.
*   [ ] The list holds only runs the reader can open.
*   [ ] The list shows the label of the object the chain started from.
*   [ ] An inherited source names the agent of the run it came from and links to that run.
*   [ ] A run in no chain shows as before.

---

## Product Decisions

**PD1: Three ways to link:** A run joins a chain through an object its delivery names, an object kora saw the run create through the egress gateway, or a matched issue key. Links from the delivery and the egress gateway are exact, and a matched key is inferred. **Accepted cost:** an inferred link depends on the agent or a person using the key in the branch name or title.

**PD2: Inferred links match known objects only:** An integration accepts a matched key only when a run in the tenant already holds that object. An inferred link never creates a chain from an object no run holds. **Accepted cost:** a pull request that cites an issue no run has touched does not link to it.

**PD3: Inferred links apply automatically:** kora applies an inferred link and marks it as inferred. **Accepted cost:** a wrong match merges two chains until it is corrected.

**PD4: Inherited sources are stored on the run:** kora writes inherited sources into the run's sources with their origin. **Accepted cost:** an inherited label is a snapshot.

**PD5: Sources flow both ways:** Sources reach finished runs in the chain. **Accepted cost:** a finished run's sources change after it ends.

**PD6: Tenant-wide sharing:** Sources are inherited between any runs in the tenant regardless of who can see each run. A person sees the URL and label of a source from a run they cannot open. **Accepted cost:** run visibility rules do not hide a related run's outside links.

**PD7: Integration-owned matching:** Each integration defines its object identifiers and its matching rules. **Accepted cost:** a provider without matching rules links through exact objects only.

**PD8: Event-triggered runs join the emitting run's chain:** A run started by an event-spine trigger joins the chain of the run that emitted the event. **Accepted cost:** a run that emits many events can grow a large chain.

**PD9: Source limit:** A run keeps at most 50 sources, and kora drops any source beyond the limit. **Accepted cost:** a run in a large chain does not show every source in it.

### Decisions delegated to the ADR

The ADR will decide:

*   The tenant-wide key for an outside object and how runs are related to objects and to each other.
*   How the egress gateway records the branches and pull requests a run creates, and which paths it covers (git push, pull request creation, MCP tool calls).
*   The integration interface for typed objects and reference matching.
*   How a source records its origin and the run it came from.
*   How a source added to a chain reaches every run in it.
*   The span attribute keys, the event-spine fields, and which events carry them.
*   How the run sources ADR is amended.

---

## Open Questions

None at this time.

---

## Related Documents

*   [Run sources ADR](../adr/2026-11-07-run-sources.md)
*   [Generic webhook attribution PRD](generic-webhook-attribution.md)
*   [Trigger fire coalescing ADR](../adr/2026-10-13-trigger-fire-coalescing.md)
*   [One trace per run ADR](../adr/2026-10-31-one-trace-per-run.md)
*   [Agent attribution on spans ADR](../adr/2026-11-03-agent-attribution-on-spans.md)
*   [Event spine PRD](event-spine.md)
