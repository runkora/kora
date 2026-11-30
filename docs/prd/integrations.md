# Integrations - Product Requirements Document

**Status:** In Review  
**Created:** 2026-12-01  
**Last Updated:** 2026-12-01  
**Owner:** Justin Wilkin  
**Stakeholders:** Platform Team, tenant admins, agent authors

---

## Executive Summary

An integration will be the one thing an admin declares to connect kora to an outside system such as GitHub or Slack. One integration will carry the events that system sends, the credentials agents use to call it, the MCP server that gives agents its tools, and the link between a person's account there and their kora account. GitHub and Slack will move onto integrations first, and every later system will ship as one more integration.

---

## Problem Statement

### Current State

kora reaches an outside system through three separate resources. A trigger source receives its webhooks, a connection holds the credentials for calls to it, and an MCP server gives agents its tools. An admin who connects GitHub or Slack declares each one on its own with its own credentials, and nothing records that the three belong to the same system. An agent author attaches connections and MCP tools to an agent in two separate lists.

A webhook or a chat message carries the outside system's id for the person who caused it. kora checks that id against a trigger's sender restriction and does not record it. Every run a trigger starts is recorded as started by the source.

### User Pain Points

*   **Three setups for one system:** Connecting Slack means a chat source with a signing secret and a separately registered Slack MCP server with a bot token.
*   **No single view:** An admin cannot see in one place the outside systems kora is connected to and what uses each.
*   **Unknown people:** A run started from a Slack mention or a GitHub comment does not show which kora user asked for it.
*   **Slow to add systems:** Supporting a new system means separate work in triggers, connections and MCP registration, and each piece ships on its own.

---

## Goals and Objectives

### Primary Goals

1.  An admin connects an outside system with one declared integration that provides its events, its credentials and its agent tools.
2.  An agent author can see which connection and which MCP tools belong to an integration.
3.  A person links their account in an outside system to their kora account.
4.  A run started by an event from a linked person shows that person as who started it.
5.  GitHub and Slack work as integrations with the trigger and agent behavior they have today.
6.  A new system ships as one integration that adds its events, credentials, tools and account linking together.

### Factory Value

*   **Agent effectiveness:** An agent author finds a system's credentials and tools under one name and can give an agent both.
*   **Repeatability:** Every system is connected the same way and declared the same way. A factory that works with one GitHub organization or Slack workspace is set up for the next one by declaring one more integration.
*   **Factory management:** One page shows every system the factory is connected to, the triggers and agents that use each, and any fault. Runs show the person who asked for the work.

### Success Metrics

None at this time.

### Non-Goals

*   Runs that act as the person who caused the event.
*   Agent calls that use a person's own account in the outside system.
*   Limiting a trigger to kora users or kora roles.
*   Integrations shared between tenants.
*   Integrations written outside the kora codebase.
*   New systems beyond GitHub and Slack in this release.
*   Charging a matched person's budget for a run they started.
*   Automatic conversion of the GitHub and Slack sources and GitHub connections a tenant already has.
*   Adding or editing an integration in the console.
*   A prompt in the chat reply that asks an unlinked person to link their account.
*   One integration picker in the agent editor or the trigger wizard.
*   An integration filter on the Agents page.
*   Approval levels for individual tools.
*   Event, delivery and call figures on the integration pages. The Triggers and Runs pages show them.

---

## User Stories

### US-001: Declare an integration

**As a** tenant admin,  
**I want** to declare an integration for a system my team uses,  
**So that** agents can hear from that system and work in it after one setup.

**Acceptance Criteria:**

- [ ] An integration is declared as a Kubernetes resource in the configuration repository.
- [ ] The resource states once what the system needs, such as the app's ids and the secrets that hold its credentials.
- [ ] A declared integration provides its trigger source, its connection and its MCP server without a separate resource for each.
- [ ] A tenant can declare the same integration more than once (e.g., two Slack workspaces).
- [ ] An Integrations page lists the tenant's integrations and is read-only.
- [ ] Each row shows the account, the number of triggers and agents that use the integration, and the number of people who have linked an account.
- [ ] An integration's page shows the triggers and agents that use it as counts that link to the Triggers and Agents pages, and the people who have linked an account.
- [ ] An integration that needs action shows one fault with its cause: it needs setup, its resource is invalid, it is out of sync, or it is failing.
- [ ] Removing an integration removes its trigger source, connection, MCP server and account links together.

### US-002: Give an agent an integration's access

**As an** agent author,  
**I want** to give an agent an integration's connection and MCP tools,  
**So that** the agent can work in that system.

**Acceptance Criteria:**

- [ ] The agent editor's connection list includes each integration's connection.
- [ ] The agent editor's MCP tool list includes each integration's MCP server.
- [ ] Each is marked as belonging to its integration.
- [ ] The author chooses the actions and the tools as they do today.
- [ ] Connections and MCP servers that do not belong to an integration are added to an agent as they are today.

### US-003: Start work from an integration's events

**As a** trigger author,  
**I want** to write triggers on an integration's events,  
**So that** agents start work when something happens in that system.

**Acceptance Criteria:**

- [ ] A trigger is its own resource and states the integration as its source.
- [ ] A trigger that is already declared on a source keeps working without a change.
- [ ] The trigger wizard's source list includes each integration and marks it as an integration.
- [ ] GitHub and Slack triggers offer the events, fields, filters and sender restrictions they offer today.
- [ ] Alertmanager and generic webhook sources keep their current setup and need no integration.

### US-004: Link an account

**As a** kora user,  
**I want** to link my account in an outside system to my kora account,  
**So that** work I start from that system is recorded as mine.

**Acceptance Criteria:**

- [ ] The user's profile lists each integration that supports linking. Each row is in one of three states: linked, matched by email, or not linked.
- [ ] A linked row shows the user's name in the outside system and an action to unlink.
- [ ] A row that is not linked offers an action to link the account.
- [ ] A row that is matched by email shows the matched name and offers the action to link.
- [ ] The user links an account by signing in to the outside system.
- [ ] An account in an outside system links to one kora user in an integration at a time.
- [ ] Only the user can link their own account. An admin cannot link an account for another user.
- [ ] An admin sees on the integration's page which tenant members have linked an account.

### US-005: Match people by email

**As a** tenant admin,  
**I want** to turn on matching by email for an integration,  
**So that** people who have not linked an account are still recognized.

**Acceptance Criteria:**

- [ ] Email matching is a setting on each declared integration and is off until the admin turns it on.
- [ ] With the setting on, a sender without a link is matched to the kora user whose email equals the email the outside system has verified for the sender.
- [ ] A link takes priority over an email match.
- [ ] The setting is offered only for integrations whose system reports a verified email. In this release that is Slack.

### US-006: See who started a run

**As a** person who runs the factory,  
**I want** each run started by an integration's event to show the person behind it,  
**So that** I know who asked for the work.

**Acceptance Criteria:**

- [ ] A run started by an event from a matched sender shows the kora user as who started it.
- [ ] The run and the delivery show whether the person was matched by a link or by email.
- [ ] An event from a sender who is not matched still starts a run.
- [ ] That run and its delivery show the outside system's id for the sender and that the sender was not matched.
- [ ] The run list can be filtered by the matched person.
- [ ] Usage reports show the matched person for the run's usage.
- [ ] The delivery history shows the matched person next to the outside system's id.

---

## Proposed Solution

### Declaring

1.  The admin creates the app in the outside system and stores its credentials as secrets.
2.  The admin declares an integration resource in the configuration repository with the app's ids and the secrets.
3.  kora creates the integration's trigger source, connection and MCP server.
4.  The integration appears on the Integrations page. A fault appears there with its cause.

### Using

*   A trigger author writes a trigger that states the integration as its source.
*   An agent author gives an agent the integration's connection and MCP tools in the agent editor.
*   A person links their account on their profile.

### What Each First Integration Provides

*   **GitHub:** Events from GitHub webhooks, credentials for GitHub calls and git, GitHub tools for agents, and account linking.
*   **Slack:** Mention and direct message events, account linking and email matching. Slack tools for agents need an MCP server that the admin runs and states in the integration.

---

## Scope

### In Scope

*   The integration as a resource an admin declares.
*   The read-only Integrations page and integration page.
*   The linked accounts section of the profile page.
*   The integration mark on connections, MCP servers and sources in the agent editor and the trigger wizard.
*   GitHub and Slack as integrations.
*   Account links and email matching.
*   The matched person on runs, deliveries and usage reports.

### Out of Scope

*   Everything listed under Non-Goals.

### Future Considerations

*   **Impersonation:** A later feature will let a run act as the matched person and use that person's own account in the outside system. It will cover runs that act as a person and the handling of a person's credentials.
*   **Policy on people:** A later change will let a trigger be limited to kora users and roles.
*   **Link prompt in chat:** A reply to an unlinked person in Slack can ask them to link their account.
*   **One integration picker:** The agent editor and the trigger wizard can offer an integration as one choice that brings its connection, tools and source.
*   **Integration filter on the Agents page:** The agent count on an integration's page can open the Agents page filtered to that integration.
*   **Approval levels for tools:** An integration can state which of its tools need approval before an agent calls them.

---

## Product Decisions

**PD1:** The integration is the parent of the three parts it provides. They are created, changed and removed only through the integration. Triggers are not parts of an integration and are written separately. **Accepted cost:** an admin cannot change one of the three parts on its own.

**PD2:** A system that needs only one part stays a standalone resource. Alertmanager and generic webhook sources, API key and Kubernetes connections, and custom MCP servers are created without an integration, and later systems of this kind can be added the same way.

**PD3:** A matched person changes what a run and its usage record and nothing else. The run keeps the integration's access, and budgets are charged as they are today. **Accepted cost:** every person who can fire a trigger gets the same access for that run, whatever their own access is.

**PD4:** Linking is self-service only. **Accepted cost:** each user takes one step for each integration before their work is recorded as theirs.

**PD5:** Email matching is off until an admin turns it on, and a run records how its person was matched. **Accepted cost:** an email match depends on the same email being in both systems, and it is weaker proof than a link.

**PD6:** An integration belongs to one tenant.

**PD7:** kora ships every integration. A tenant cannot add an integration kora does not offer.

**PD8:** GitHub and Slack are available only as integrations. Standalone GitHub and Slack sources and standalone GitHub connections are removed, and kora does not convert them. **Accepted cost:** GitHub and Slack triggers and agent access stop working after the upgrade until an admin declares the integration.

**PD9:** Integrations are declared only. The console lists them and does not add or edit them. **Accepted cost:** an admin without access to the configuration repository cannot connect a system.

**PD10:** Removing an integration removes its account links. An integration that is declared again starts with no links. **Accepted cost:** every person links again after an integration is removed and declared again.

**PD11:** A sender does not need a kora account or a link to fire a trigger. **Accepted cost:** a run from a sender kora cannot match shows no person.

**PD12:** The console surfaces are the Integrations page, the integration page and the linked accounts section of the profile.

**PD13:** The agent editor and the trigger wizard keep their existing lists. An integration's connection, MCP server and source appear in those lists with a mark that states the integration.

**PD14:** The Slack integration provides no agent tools of its own in this release. **Accepted cost:** an admin who wants Slack tools runs a Slack MCP server and states it in the integration.

---

## Open Questions

None at this time.

---

## Related Documents

*   [Integrations: Contract and Projection ADR](../adr/2026-12-01-integrations-contract-and-projection.md)
*   [Integration Account Links and Run Attribution ADR](../adr/2026-12-01-integration-account-links-and-run-attribution.md)
*   [Agent Webhook Triggers PRD](agent-webhook-triggers.md)
*   [Chat Command Triggers PRD](chat-command-triggers.md)
*   [Credential Broker & Outbound Connections PRD](credential-broker-and-outbound-connections.md)
*   [MCP / Tool Gateway PRD](mcp-tool-gateway.md)
*   [Delegated Agent Identity PRD](delegated-agent-identity.md)
*   [Declarative Resources PRD](declarative-resources.md)
