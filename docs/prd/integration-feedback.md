# Integration Feedback - Product Requirements Document

**Status:** Approved  
**Created:** 2026-12-05  
**Last Updated:** 2026-12-05  
**Owner:** Justin Wilkin  
**Stakeholders:** Platform Team, tenant admins, trigger authors, engineers who work in GitHub and Slack

---

## Executive Summary

When an event from an integration starts agent runs, kora will show the state of those runs on the item that caused the event. A pull request will carry one check per agent, a comment or a Slack message will carry a reaction that follows its runs, and a person can stop or re-run an agent's work from the pull request. GitHub and Slack are the first integrations with feedback.

---

## Problem Statement

### Current State

A GitHub event or a Slack mention starts runs that only the kora console shows. The pull request, the comment or the Slack message shows nothing until an agent writes a reply. An agent replies only when its prompt tells it to.

### User Pain Points

*   **No acknowledgement:** A person who mentions the bot or comments on a pull request cannot tell whether kora received the event.
*   **No progress:** A person cannot tell from GitHub or Slack whether an agent is still working, waiting for a reply, done or failed.
*   **No merge signal:** A pull request cannot wait on an agent's review the way it waits on CI.
*   **No control:** A person who sees a run go wrong on a pull request must open the console to stop it or start it again.

---

## Goals and Objectives

### Primary Goals

1.  A person sees in GitHub or Slack that kora picked up their event.
2.  A person sees each run's state on the item that caused it until the run ends.
3.  A pull request can require an agent's check before merge.
4.  A person with the right access stops or re-runs an agent's work from the pull request.
5.  Any integration can add feedback, and GitHub and Slack add it first.

### Factory Value

*   **Agent effectiveness:** Agents spend no prompt or tool calls on acknowledging work.
*   **Repeatability:** Every trigger on an integration gives the same feedback with no setup in the trigger.
*   **Factory management:** The people who send work to the factory see its state where they work, and can stop work that goes wrong.

### Success Metrics

None at this time.

### Non-Goals

*   Feedback on events that started no run, such as an event no trigger matched or one a sender restriction refused.
*   Turning feedback off for one trigger.
*   A check verdict that the agent decides.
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
- [ ] A message that joins a run already working, or that is folded into a newer event, gets the same reactions as that run's own message.
- [ ] A message that starts no run gets no reaction.

### US-002: See when the work is done

**As an** engineer,  
**I want** the reaction to change when the agents finish,  
**So that** I know when to look at the result.

**Acceptance Criteria:**

- [ ] In Slack, a message shows an hourglass while no run is working, no run failed and any run is waiting for a reply.
- [ ] In GitHub, a comment shows a rocket while no run is working, no run failed and any run is waiting for a reply.
- [ ] When every run has ended, a Slack message shows a check mark, and a GitHub comment shows a rocket.
- [ ] When no run is working and any run failed, a Slack message shows a cross mark, and a GitHub comment shows a confused face. A run whose last turn failed counts as failed while it waits for a reply.
- [ ] A run that resumes after waiting moves the message back to "eyes".

### US-003: See an agent's check on a pull request

**As a** pull request author,  
**I want** one check per agent on my pull request,  
**So that** I can see each agent's progress and result beside CI.

**Acceptance Criteria:**

- [ ] Each agent that a pull request event starts gets its own check, named after the product and the agent (e.g., `kora / code-reviewer`).
- [ ] The check's details link opens the run page.
- [ ] The check shows queued, then in progress, then a result.
- [ ] A run that finishes its work or waits for a reply passes the check, unless its last turn failed or the loop guard paused it.
- [ ] A run that fails fails the check.
- [ ] A run that ran out of budget or was paused by the loop guard asks for action and links to the run.
- [ ] A run that was stopped shows the check as cancelled.
- [ ] The check's summary carries the run's summary, its cost and the link to the run.
- [ ] A branch protection rule can require the check.

### US-004: Follow the latest push

**As a** pull request author,  
**I want** the agent's check to follow my latest push,  
**So that** an old commit's check does not stand for the new one.

**Acceptance Criteria:**

- [ ] A new push that starts a run for the same agent marks the older commit's working check as skipped, superseded by the new commit.
- [ ] Pushes that arrive close together and start one run put the check on the latest commit only.

### US-005: Stop or re-run from the pull request

**As an** engineer with access to an agent's runs,  
**I want** to stop or re-run the agent from its check,  
**So that** I can act without opening the console.

**Acceptance Criteria:**

- [ ] A working check offers a "Stop run" button that stops the run and shows the check as cancelled.
- [ ] GitHub's re-run action on a check starts the agent again on the same event.
- [ ] Only a person who has linked their GitHub account to kora can use the buttons.
- [ ] The linked person needs kora access to run that agent.
- [ ] A re-run also needs access to every agent the trigger starts, and the person must be one the trigger accepts events from.
- [ ] A person who has not signed in to kora recently cannot use the buttons.
- [ ] A press from a person without a link or without access changes nothing.

### US-006: Get the run link in Slack

**As a** Slack user who mentioned the bot,  
**I want** a private message in the thread with the link to my runs,  
**So that** I can follow the work in the console.

**Acceptance Criteria:**

- [ ] The sender gets a private message in the thread with the link to each run the message started.
- [ ] A thread gets one link per run: a reply that joins a run whose link the thread already has gets no new message.

### US-007: Control feedback for an integration

**As a** tenant admin,  
**I want** to turn feedback off for an integration,  
**So that** kora writes nothing back to a system where the team does not want it.

**Acceptance Criteria:**

- [ ] Feedback is a setting on each declared integration.
- [ ] Feedback is on until the admin turns it off.
- [ ] With feedback off, kora writes no checks, no reactions and no messages for that integration.

### US-008: Know when feedback fails

**As a** tenant admin,  
**I want** to see when kora could not write feedback,  
**So that** I can fix the integration's permissions.

**Acceptance Criteria:**

- [ ] Each feedback write appears in the event log with the integration, and a failed write also shows the reason.
- [ ] A failed feedback write never changes the run.

---

## Proposed Solution

### User Experience

#### GitHub

1.  A trigger on a GitHub integration starts runs from a pull request event.
2.  Each agent's check appears on the pull request's latest commit as queued, then in progress.
3.  The check links to the run page and offers "Stop run" while it works.
4.  The check completes with the run's result, summary and cost.
5.  A run started from a comment, an issue or a review comment shows its state as a reaction on that item.

#### Slack

1.  A person mentions the bot or sends it a direct message.
2.  The message gets an "eyes" reaction, and the sender gets a private message in the thread with the run links.
3.  The reaction moves to an hourglass while the agent waits for a reply, back to "eyes" when it resumes, and to a check mark or a cross mark when the runs end.

### Setup

*   An admin gives the GitHub App permission to write checks and subscribes it to check run events.
*   An admin gives the Slack app permission to add reactions and post messages.
*   Feedback starts with no change to any trigger.

---

## Scope

### In Scope

*   Checks per agent on pull request events, including the Stop and Re-run buttons.
*   Reactions on GitHub comments, issues and review comments.
*   Reactions on Slack messages, including the waiting state.
*   The private run link message in Slack.
*   The feedback setting on each integration.
*   An event for each failed feedback write.

### Out of Scope

*   Everything listed under Non-Goals.

### Future Considerations

*   **Agent verdict:** An agent can set its own check result, such as failing a review that found a problem.
*   **Status comment:** A pull request can carry one comment that kora edits as runs change.
*   **More integrations:** GitLab, Plane and Atlassian can add feedback in the same way.

---

## Product Decisions

**PD1:** Feedback is part of the integration. Every trigger on the integration gets it, and an admin turns it off for the whole integration only. **Accepted cost:** a team that wants feedback from some triggers and not others cannot have it.

**PD2:** Feedback is on by default. **Accepted cost:** a tenant that declares an integration gets writes in GitHub and Slack before it asks for them.

**PD3:** An event that starts no run gets no feedback. **Accepted cost:** a person whose event no trigger matched sees nothing and cannot tell it from an event kora never received.

**PD4:** A waiting run counts as a pass. **Accepted cost:** a pull request can merge while the agent waits for an answer.

**PD5:** The buttons act as the presser's linked kora account and need that account's access to the agent's runs. **Accepted cost:** a person must link their GitHub account before the buttons work for them.

**PD6:** Feedback is a side effect of a run. **Accepted cost:** a run can finish while its check or reaction shows an older state.

---

## Open Questions

None at this time.

---

## Related Documents

*   [Integration Feedback ADR](../adr/2026-12-05-integration-feedback.md)
*   [Integrations PRD](integrations.md)
*   [Chat Command Triggers PRD](chat-command-triggers.md)
