# Integration providers - Product Requirements Document

**Status:** Approved  
**Created:** 2026-12-02  
**Last Updated:** 2026-12-02  
**Owner:** Justin Wilkin  
**Stakeholders:** Platform Team, tenant admins, agent authors

---

## Executive Summary

A team declares each system it works in as one Integration, and kora does the rest. Agents start from that system's events, act in it with their own credential, and use its tools. A person links their account once, and every run they start in that system shows them as the sender. Each supported system is added as its own section of this PRD. Plane is the first.

## Problem Statement

A system outside GitHub and Slack takes three separate resources to connect. A Plane workspace today is a generic trigger source with hand-written signature settings, a static API key and an MCP server with two hand-copied headers. Plane's events name people only by id. A run started from Plane shows "Plane" as its sender. Plane retries a webhook with a new delivery id, and every trigger carries a coalescing window to avoid starting a run twice.

## Goals

- An admin declares a supported system once, as one Integration, and gets its events, its credential for agents and its tools.
- A person links their account in that system, and runs they start show them as the sender.
- kora verifies and deduplicates each system's events, without per-trigger workarounds.

## Non-Goals

- Agents acting as the linked person. Linking identifies a person and grants nothing.
- Creating webhooks or apps in the outside system for the admin.

## Plane

### User Stories

- As a platform admin, I declare our Plane workspace as one Integration, and agents read and update its work items through Plane's tools.
- As a platform admin, I start agent runs when a work item is created, changes state or gets a comment, without configuring signatures or deduplication.
- As an engineer, I link my Plane account on my profile, and a run started by my comment or state change shows me as its sender.

### Scope

- Plane Cloud and self-hosted Plane Commercial Edition.
- Events: work item, comment, cycle, module and page events from one workspace.
- Tools: Plane's own MCP server, called with the workspace's credential.
- Account linking through a Plane OAuth app.
- Self-hosted Community Edition has no OAuth apps. It gets events and tools, and no account linking.

### Success

- Plane triggers and tools run through a Plane Integration, with no generic Plane source and no coalescing window that exists only to absorb Plane retries.
- A run started from a Plane comment by a linked person shows that person as its sender.
