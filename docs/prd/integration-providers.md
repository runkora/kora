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
