# Integration Feedback - Product Requirements Document

**Status:** Approved  
**Created:** 2026-12-05  
**Last Updated:** 2026-12-07  
**Owner:** Justin Wilkin  
**Stakeholders:** Platform Team, tenant admins, trigger authors, engineers who work in GitHub and Slack

---

## Executive Summary

When an event from an integration starts agent runs, kora will show the state of those runs on the item that caused the event. A pull request will carry one status per agent that links to the run, and a comment or a Slack message will carry a reaction that follows its runs. GitHub and Slack are the first integrations with feedback.

---

## Problem Statement

### Current State

A GitHub event or a Slack mention starts runs that only the kora console shows. The pull request, the comment or the Slack message shows nothing until an agent writes a reply. An agent replies only when its prompt tells it to.

### User Pain Points

*   **No acknowledgement:** A person who mentions the bot or comments on a pull request cannot tell whether kora received the event.
*   **No progress:** A person cannot tell from GitHub or Slack whether an agent is still working, waiting for a reply, done or failed.
*   **No merge signal:** A pull request cannot wait on an agent's review the way it waits on CI.

---

## Goals and Objectives

### Primary Goals

1.  A person sees in GitHub or Slack that kora picked up their event.
2.  A person sees each run's state on the item that caused it until the run ends.
3.  A pull request can require an agent's status before merge.
4.  Any integration can add feedback, and GitHub and Slack add it first.

### Factory Value

*   **Agent effectiveness:** Agents spend no prompt or tool calls on acknowledging work.
*   **Repeatability:** Every trigger on an integration gives the same feedback with no setup in the trigger.
*   **Factory management:** The people who send work to the factory see its state where they work, and reach each run in one click.

### Success Metrics

None at this time.

### Non-Goals

*   Feedback on events that started no run, such as an event no trigger matched or one a sender restriction refused.
*   Turning feedback off for one trigger.
*   A status verdict that the agent decides.
*   Buttons on the pull request that stop or re-run an agent. A person stops a run on its run page.
*   A status comment on the pull request.
*   Feedback for integrations other than GitHub and Slack in this release.

---

## User Stories

### US-001: See that kora picked up my event

**As an** engineer who comments on an issue or mentions the bot in Slack,  
**I want** the comment or message to show that kora is working on it,  
**So that** I know my request arrived.

**Acceptance Criteria:**

- [ ] A comment, an issue, a pull request review comment or a Slack message that starts runs gets an "eyes" reaction while any of its runs is working.
- [ ] One message carries one set of reactions for all the runs it started.
- [ ] A message that joins a run already working gets the same reactions as that run's own message.
- [ ] A message that a newer event replaced before its run started gets no reaction.
- [ ] A message that starts no run gets no reaction.

### US-002: See when the work is done

**As an** engineer,  
**I want** the reaction to change when the agents finish,  
**So that** I know when to look at the result.

**Acceptance Criteria:**

- [ ] In Slack, a message shows an hourglass while no run is working, no run failed and any run is waiting for a reply.
- [ ] In GitHub, a comment keeps "eyes" while no run failed and any run is waiting for a reply.
- [ ] When every run has ended, a Slack message shows a check mark, and a GitHub comment shows a rocket.
- [ ] When no run is working and any run failed, a Slack message shows a cross mark, and a GitHub comment shows a confused face. A run whose last turn failed counts as failed while it waits for a reply.
- [ ] A run that resumes after waiting moves the message back to "eyes".

### US-003: See an agent's status on a pull request

**As a** pull request author,  
**I want** one status per agent on my pull request,  
**So that** I can see each agent's progress and result beside CI.

**Acceptance Criteria:**

- [ ] Each agent that a pull request event starts gets its own status, named after the product and the agent (e.g., `kora / code-reviewer`).
- [ ] The status links straight to the run page.
- [ ] The status is pending while the run is queued, works or waits for a reply, and says which.
- [ ] The status passes only when the run ends with success.
- [ ] A run that fails, or ends after a failed turn, fails the status.
- [ ] A run that ran out of budget, was paused by the loop guard or was stopped shows an error.
- [ ] A review that joins a run another event started adds no second status. A push that joins it sets the status on the new commit.
- [ ] A branch protection rule can require the status.

### US-004: Follow the latest push

**As a** pull request author,  
**I want** the agent's status to follow my latest push,  
**So that** an old commit's status does not stand for the new one.

**Acceptance Criteria:**

- [ ] A new push that starts runs marks the pending statuses of the older commits as passed, superseded by a newer commit.
- [ ] Pushes that arrive close together and start one run put the status on the latest commit only.

### US-005: Get the run link in Slack

**As a** Slack user who mentioned the bot,  
**I want** a private message in the thread with the link to my runs,  
**So that** I can follow the work in the console.

**Acceptance Criteria:**

- [ ] The sender gets a private message in the thread with the link to each run the message started.
- [ ] A thread gets one link per run: a reply that joins a run whose link the thread already has gets no new message.

### US-006: Control feedback for an integration

**As a** tenant admin,  
**I want** to turn feedback off for an integration,  
**So that** kora writes nothing back to a system where the team does not want it.

**Acceptance Criteria:**

- [ ] Feedback is a setting on each declared integration.
- [ ] Feedback is on until the admin turns it off.
- [ ] With feedback off, kora writes no statuses, no reactions and no messages for that integration.

### US-007: Know when feedback fails

**As a** tenant admin,  
**I want** to see when kora could not write feedback,  
**So that** I can fix the integration's permissions.

**Acceptance Criteria:**

- [ ] Each failed feedback write appears in the event log with the integration and the reason.
- [ ] A failed feedback write never changes the run.

---

## Proposed Solution

### User Experience

#### GitHub

1.  A trigger on a GitHub integration starts runs from a pull request event.
2.  Each agent's status appears on the pull request's latest commit as pending, and opens the run page.
3.  The status stays pending while the run waits for a reply, and completes with the run's result when the run ends.
4.  A run started from a comment, an issue or a review comment shows its state as a reaction on that item.

#### Slack

1.  A person mentions the bot or sends it a direct message.
2.  The message gets an "eyes" reaction, and the sender gets a private message in the thread with the run links.
3.  The reaction moves to an hourglass while the agent waits for a reply, back to "eyes" when it resumes, and to a check mark or a cross mark when the runs end.

### Setup

*   An admin gives the GitHub App permission to write commit statuses.
*   An admin gives the Slack app permission to add reactions and post messages.
*   Feedback starts with no change to any trigger.

---

## Scope

### In Scope

*   Statuses per agent on pull request events.
*   Reactions on GitHub comments, issues and review comments.
*   Reactions on Slack messages, including the waiting state.
*   The private run link message in Slack.
*   The feedback setting on each integration.
*   An event for each failed feedback write.

### Out of Scope

*   Everything listed under Non-Goals.

### Future Considerations

*   **Agent verdict:** An agent can set its own status result, such as failing a review that found a problem.
*   **Status comment:** A pull request can carry one comment that kora edits as runs change.
*   **More integrations:** GitLab, Plane and Atlassian can add feedback in the same way.

---

## Product Decisions

**PD1:** Feedback is part of the integration. Every trigger on the integration gets it, and an admin turns it off for the whole integration only. **Accepted cost:** a team that wants feedback from some triggers and not others cannot have it.

**PD2:** Feedback is on by default. **Accepted cost:** a tenant that declares an integration gets writes in GitHub and Slack before it asks for them.

**PD3:** An event that starts no run gets no feedback. **Accepted cost:** a person whose event no trigger matched sees nothing and cannot tell it from an event kora never received.

**PD4:** A waiting run keeps its status pending until the run ends. **Accepted cost:** a branch protection rule that requires the status blocks the merge until the run's idle timeout ends it or a person stops it.

**PD5:** A pull request shows a status that links to the run, with no buttons. **Accepted cost:** a person opens the run page to stop a run.

**PD6:** Feedback is a side effect of a run. **Accepted cost:** a run can finish while its status or reaction shows an older state.

---

## Open Questions

None at this time.

---

## Related Documents

*   [Integration Feedback ADR](../adr/2026-12-05-integration-feedback.md)
*   [Integrations PRD](integrations.md)
*   [Chat Command Triggers PRD](chat-command-triggers.md)
