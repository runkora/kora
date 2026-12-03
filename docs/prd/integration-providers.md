# Integration providers - Product Requirements Document

**Status:** Approved  
**Created:** 2026-12-02  
**Last Updated:** 2026-12-02  
**Owner:** Justin Wilkin  
**Stakeholders:** Platform Team, tenant admins, agent authors

---

## Executive Summary

A team declares each system it works in as one Integration, and kora does the rest. Agents start from that system's events, act in it with their own credential, and use its tools. A person links their account once, and every run they start in that system shows them as the sender. Each supported system is added as its own section of this PRD, with its own ADR.

## Problem Statement

A team's agents need the systems the team already works in: where work is tracked, discussed and reviewed. Connecting one means wiring its events, a credential for agents and its tools as separate pieces that an admin writes and keeps in step by hand. Outside systems name people by their own account ids, so a run started by a person's action does not show who that person is in kora. An outside system can send the same event more than once, and each repeat can start another run.

## Goals

- An admin declares a supported system once, as one Integration, and gets its events, its credential for agents and its tools.
- A person links their account in that system, and runs they start show them as the sender.
- kora verifies each event and starts one run for it, however often the system sends it.

## Non-Goals

- Agents acting as the linked person. Linking identifies a person and grants nothing.
- Creating webhooks or apps in the outside system for the admin.

## Plane

### Value

Teams plan and track their work in Plane. With a Plane Integration, agents pick up work items as they are created, move or get comments, read and update them with Plane's own tools, and a run shows the work item it came from and the person who acted on it.

### User Stories

- As a platform admin, I declare our Plane workspace as one Integration, and agents read and update its work items through Plane's tools.
- As a platform admin, I start agent runs when a work item is created, changes state or gets a comment.
- As an engineer, I link my Plane account on my profile, and a run started by my comment or state change shows me as its sender.
- As an engineer, a run started from a work item shows that work item's key, such as FAC-161, and opens it in Plane.

### Scope

- Plane Cloud and self-hosted Plane Commercial Edition.
- Events: work item, comment, cycle, module and page events from one workspace.
- Tools: Plane's own tools, called with the workspace's credential.
- Account linking through a Plane OAuth app.
- Self-hosted Community Edition gets events only. It has no Plane tools server and no OAuth apps.

### Success

- An admin connects a Plane workspace with one Integration, and its triggers and tools work without extra setup.
- A run started from a Plane comment by a linked person shows that person as its sender and the work item's key.

## GitLab

### Value

Teams keep their code, merge requests and issues in GitLab. With a GitLab Integration, agents pick up issues, merge requests and comments as they happen, clone and push to the group's repositories, and work in GitLab with its own tools. A run shows the issue or merge request it came from and the person who acted on it.

### User Stories

- As a platform admin, I declare one GitLab group as one Integration, and agents read and update its projects, issues and merge requests through GitLab's tools.
- As a platform admin, I start agent runs when an issue or merge request is opened, updated or gets a comment in the group's projects.
- As a platform admin, I let an agent clone the group's repositories with a read grant, and push only with a write grant.
- As an engineer, I link my GitLab account on my profile, and a run started by my comment shows me as its sender.
- As an engineer, a run started from a merge request or an issue shows its reference, such as `example-org/platform!12`, and opens it in GitLab.

### Scope

- GitLab.com and self-managed GitLab on a public address, version 19.5 or later.
- Events: issue, merge request, comment and push events from the projects of one group.
- Groups on every tier. A Premium or Ultimate group sends its events through one signed group webhook. A Free group sends them through a signed webhook on each project.
- Git: clone and push over HTTPS with the group's credential.
- Tools: GitLab's own tools, called with the group's credential.
- Account linking through a GitLab OAuth application. Only members of the group can link.
- Self-managed GitLab on a private network is out of scope.

### Success

- An admin connects a GitLab group with one Integration, and its triggers, repositories and tools work without extra setup.
- A run started from a GitLab comment by a linked person shows that person as its sender and the issue or merge request reference.

## Atlassian

### Value

Teams track work in Jira and write it up in Confluence. With an Atlassian Integration, agents pick up Jira issues as they are created, change or get comments, and read and update Jira issues and Confluence pages with Atlassian's own tools. A run shows the issue it came from and the person who acted on it.

### User Stories

- As a platform admin, I declare our Atlassian Cloud site as one Integration, and agents read and update its Jira issues and Confluence pages through Atlassian's tools.
- As a platform admin, I start agent runs when a Jira issue is created or updated or gets a comment.
- As a platform admin, I let an agent read Jira issues with a read grant, and comment on them only with a write grant.
- As an engineer, I link my Atlassian account on my profile, and a run started by my comment shows me as its sender.
- As an engineer, a run started from a Jira issue shows its key, such as `KORA-12`, and opens it in Jira.

### Scope

- One Atlassian Cloud site per tenant.
- Events: Jira issue and comment events from one site. Changes made by apps start no runs.
- Tools: Atlassian's own Jira and Confluence tools, called with the site's service account.
- Account linking through the team's Atlassian OAuth app. Only people with product access on the site can link.
- Confluence events, Data Center and Jira Service Management are out of scope.

### Success

- An admin connects an Atlassian site with one Integration, and its triggers and tools work without extra setup.
- A run started from a Jira comment by a linked person shows that person as its sender and the issue key.
