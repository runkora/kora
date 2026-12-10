# Skill Bundles - Product Requirements Document

**Status:** Approved  
**Created:** 2026-11-22  
**Last Updated:** 2026-12-09  
**Owner:** Justin Wilkin  
**Stakeholders:** Tenant Members, Agent Owners, Tenant Administrators, Platform Operations, Security Reviewers

## Executive Summary

Kora will let tenant members group skills from any Marketplace into named skill bundles and assign bundles to agents. Every run of an agent will start with the skills in its assigned bundles.

## Problem Statement

### Current State

The Skills page lists the skills in a tenant's Marketplaces, and users can read them. Nothing gives a skill to a Kora agent. An agent learns a team procedure only through the system instructions its owner writes and maintains by hand.

### User Pain Points

*   Agent owners cannot give an agent the skills they find on the Skills page.
*   Agents that need the same procedures each carry their own copy in their system instructions.
*   A related set of skills, such as a code review procedure and its debugging and testing skills, has to be chosen again for every agent.
*   Nobody can see which skills an agent or a run has.

### Business Impact

*   Teams maintain the same procedure in many agents' instructions, and the copies drift apart.
*   Long system instructions cost tokens on every turn of every run.

## Goals and Objectives

### Primary Goals

1.  Let a team define a related set of skills once and reuse it across agents.
2.  Let agent owners assign one or more bundles to an agent.
3.  Make the skills an agent runs with part of the agent's configuration.
4.  Show which bundles and skills an agent has, and which skills a run started with.

### Success Metrics

None at this time.

### Non-Goals

This release will not:

*   Assign a single skill to an agent outside a bundle.
*   Pin a skill to a commit.
*   Version bundles or keep a history of bundle changes.
*   Grant a skill permissions of its own.
*   Evaluate or compare agents with and without a skill.
*   Install bundles into a local client such as Claude Code.

## User Stories

### Primary User Stories

**As a** tenant member,  
**I want to** group skills from any of my tenant's Marketplaces into a named bundle,  
**So that** agents can get a related set of skills in one step.

**Acceptance Criteria:**

*   [ ] I can create a bundle with a name, a slug and an optional description in the dashboard.
*   [ ] I can search every Marketplace of my tenant and add skills from several Marketplaces to one bundle.
*   [ ] I can remove a skill from a bundle and delete a bundle.
*   [ ] I can add a skill to an existing or a new bundle from the skill's page.
*   [ ] Each bundle shows its skills, the Marketplace of each skill and the agents it is assigned to.
*   [ ] Each bundle shows the agents it is assigned to.

**As an** agent owner,  
**I want to** assign bundles to my agent when I create it and when I configure it,  
**So that** its runs start with the skills it needs.

**Acceptance Criteria:**

*   [ ] The Agent Builder has a Skills step and the Configure modal has a Skills section, each after Behaviour.
*   [ ] I can assign several bundles to one agent and expand each bundle to see its skills.
*   [ ] I can see how many bundles and distinct skills the agent has.
*   [ ] A change applies to runs that start after I save it. Runs that already started keep their skills.
*   [ ] Without edit access to the agent, I see its assigned bundles read-only.

**As a** tenant administrator,  
**I want to** declare bundles and an agent's bundles through GitOps,  
**So that** my repository review covers the skills my agents run with.

**Acceptance Criteria:**

*   [ ] I can declare a bundle in my tenant's GitOps repository, with its skills listed by Marketplace and folder.
*   [ ] A bundle declared in git is read-only in the dashboard and links to its repository.
*   [ ] An agent declared in git lists its bundles in its declaration.

**As a** tenant member reviewing a run,  
**I want to** see which bundles and skills the run started with,  
**So that** I can trace the run's behavior to the instructions it had.

**Acceptance Criteria:**

*   [ ] The run page lists the run's bundles and, under each, its skills with their Marketplace and commit.
*   [ ] The run page marks a skill that could not be delivered.

## Proposed Solution

### High-Level Approach

A skill bundle lists skills by Marketplace and folder. An agent lists the bundles assigned to it. Each run starts with every skill in its agent's bundles at its Marketplace's current commit, and the run page shows that commit.

### User Experience

The Skills page gets Catalog and Bundles tabs. The Catalog tab is today's Skills page.

#### User Flow

1.  **Create a bundle:**
    1.  The user opens Skills, then the Bundles tab, and selects New bundle.
    2.  The user enters the bundle's details, then searches the catalog for skills to add.
    3.  The user reviews the bundle, creates it and lands on its page.
2.  **Assign bundles to an agent:**
    1.  The user opens the agent's Skills step or Skills section.
    2.  The user selects one or more bundles and saves.
3.  **Review a run:**
    1.  The user opens a run.
    2.  The run's side panel lists its bundles and their skills with the commit of each.

### Key Components

*   **Bundles tab:** One row per bundle with its name, description, skill names, skill and agent counts, and a badge for a bundle declared in git.
*   **Bundle page:** The bundle's skills, a catalog search to add skills, the agents it is assigned to, and its source.
*   **New bundle wizard:** Details (name, slug and description), then Skills (a catalog search), then Review and create.
*   **Skill page Bundles card:** The bundles that hold the skill, the number of agents they reach, and Add to bundle.
*   **Agent Skills step and section:** Bundles as selectable cards that expand to show their skills.
*   **Run page Skills section:** The run's bundles and skills with commits.

## Scope

### In Scope

*   Bundles of skills from any Marketplace of the tenant.
*   Bundle management in the dashboard and through GitOps.
*   Bundle assignment in the Agent Builder, the Configure modal and agent declarations.
*   Delivery of skills to runs on every framework Kora supports.
*   Skills in repositories the agent clones during a run.

### Out of Scope

*   Everything in the Non-Goals.

### Future Considerations

*   Pinning a skill to a commit.
*   Bundle versions and change history.
*   Evaluating an agent with and without a bundle.

## Requirements

### Functional Requirements

**Must Have (P0):**

*   [ ] Identify each skill in a bundle by its Marketplace and folder path.
*   [ ] Resolve each skill at its Marketplace's current commit when a run starts, and record that commit on the run. When the catalog cannot be read, start the run with the skills its agent last received and record them as stale.
*   [ ] Deliver a skill that appears in more than one assigned bundle to a run once.
*   [ ] Make the skills in a repository the agent clones during a run available to the agent from the moment of the clone.
*   [ ] Drop a skill from every bundle without notice when its Marketplace no longer serves it or the Marketplace is removed.
*   [ ] Stop delivering a deleted bundle to the agents it was assigned to.
*   [ ] Refuse a dashboard change to a bundle declared in git.
*   [ ] Record the creation, change and deletion of a bundle and each change to an agent's bundles in the event log.
*   [ ] Show clear states for no bundles, no bundles assigned, no search matches and a catalog that fails to load.

### Non-Functional Requirements

**Security:**

*   **Who is this agent?** A skill runs as the agent it is delivered to. Assigning a bundle does not change the agent's identity.
*   **What can it access?** A skill grants no permission. Any action a skill takes goes through the agent's own policy, scopes and sandbox. A bundle can hold only skills from its own tenant's Marketplaces.
*   **How does it connect?** The agent never holds a Marketplace credential and never contacts a Marketplace.
*   **Skill integrity:** The agent cannot change a skill delivered from a bundle. Skills in a cloned repository belong to that repository, and the agent can edit them like any other file.

**Reliability:**

*   A Marketplace that cannot be read must not stop runs of agents whose bundles do not use it.

**Observability:**

*   Operators must be able to see why a skill was not delivered to a run.

## Dependencies

### Internal Dependencies

*   **Agent Skills:** Provides Marketplaces and the skill catalog.
*   **Agent Builder and Configure modal:** Hosts the Skills step and section.
*   **Declarative resources:** Provides the GitOps path for bundles and agents.
*   **Run page:** Hosts the run's Skills section.
*   **Event spine:** Records bundle and assignment changes.

### External Dependencies

*   **GitHub:** Hosts the Marketplace repositories.

## Risks and Mitigations

None at this time.

## Alternatives Considered

### Alternative 1: One Bundle per Agent

**Description:** Each agent takes a single bundle.

**Why not chosen:**

*   Two agents that share most of their skills would need two near-duplicate bundles.

### Alternative 2: Bundles and Loose Skills

**Description:** Agents take bundles and also individual skills.

**Why not chosen:**

*   It gives a skill two paths to an agent, and both have to be shown and explained.

### Alternative 3: Pin Each Skill to a Commit

**Description:** Each skill in a bundle records a commit, and moving to a newer commit is an explicit update.

**Why not chosen:**

*   A change merged to a Marketplace would reach agents only after someone updates every bundle that holds the skill.

### Alternative 4: Bundles in Their Own Navigation Entry

**Description:** A separate Skill bundles item in the sidebar.

**Why not chosen:**

*   Bundles are made from the catalog and belong with it on the Skills page.

### Alternative 5: Bundles Managed Only in the Agent Configure Modal

**Description:** Agent owners create and choose bundles inside an agent's configuration, and no bundle pages exist.

**Why not chosen:**

*   A bundle is shared by several agents and needs a page of its own.

## Open Questions

1.  **Missing skills at run start:** Should a run start without a skill its Marketplace no longer serves, or refuse to start?
    *   **Status:** Resolved. The skill drops out of its bundles, and the run starts without it.
    *   **Owner:** Justin Wilkin
2.  **Permission to manage bundles:** Which built-in roles may create, change and delete bundles?
    *   **Status:** Resolved. A new permission covers creating, changing and deleting bundles, and the builder role and the roles above it hold it. Reading bundles needs only the permission to read skills.
    *   **Owner:** Justin Wilkin

## Timeline and Milestones

None at this time.

## Appendix

### Related Documents

*   **[Agent Skills](agent-skills.md):** The Skills page and Marketplaces.
*   **[Agent Skills ADR](../adr/2026-08-17-agent-skills.md):** Architecture decision record for Marketplaces.
*   **[Agent Builder](agent-builder.md):** The agent creation flow.
*   **[Declarative Resources ADR](../adr/2026-10-24-declarative-resources.md):** Resources declared through GitOps.

### Glossary

*   **Skill bundle:** A named set of skills from one or more of a tenant's Marketplaces. Agents are assigned bundles.
*   **Skill:** A folder with a `SKILL.md` file of instructions and optional supporting files, served by a Marketplace.
*   **Marketplace:** A GitHub repository of skills connected to a tenant through GitOps. It follows a branch or pins a commit.
*   **Repository skill:** A skill kept in a `.claude/skills` or `.agents/skills` folder at the root of a code repository.
*   **Agent owner:** A person with edit access to an agent.
