# Tenant Limits and Fair Scheduling - Product Requirements Document

**Status:** Approved  
**Created:** 2026-12-07  
**Last Updated:** 2026-12-07  
**Owner:** Justin Wilkin  
**Stakeholders:** Install operators, tenant admins  

---

## Executive Summary

An install operator can set per-tenant limits, placement and a scheduling weight on a `KoraTenant`. kora enforces the limits where agents, triggers, roles, runs and sandboxes are created or run, and reports usage of the count, run and sandbox limits in the tenant status. Run claiming shares capacity across tenants by weight, and the inference gateway applies a per-tenant request rate limit.

---

## Problem Statement

Several tenants can share one install, but the install treats them as one pool.

### User Pain Points

*   One tenant can use shared capacity until other tenants wait or fail.
*   An install operator cannot put a tenant's agent and sandbox workloads on dedicated nodes.
*   A tenant admin cannot see how close the tenant is to a ceiling on agents, triggers, roles, runs or sandboxes.

---

## Goals and Objectives

### Primary Goals

1. **Tenant limits:** an install operator sets raw-number ceilings on a `KoraTenant`. kora refuses an action that would exceed one.
2. **Per-tenant placement:** an install operator sets node placement, pool size and warming for a tenant.
3. **Weighted fair claiming:** pending runs are claimed across tenants in proportion to each tenant's weight.
4. **Request rate limit:** the inference gateway limits a tenant's requests per minute.
5. **Visible usage:** the tenant status reports usage against the agent, trigger, role, concurrent run and concurrent sandbox limits, and events fire as that usage crosses thresholds. Neither the request rate nor the sandbox size cap has usage or threshold events.

### Success Metrics

*   A tenant with no limit set behaves as it does today, except that run claiming shares capacity by weight whenever several tenants have pending runs.
*   With equal weights, a tenant with many pending runs does not delay another tenant beyond an equal share of claim slots.
*   A refused action returns `LIMIT_EXCEEDED` and states which limit applies.
*   Threshold events fire at 50, 80 and 100 percent of the agent, trigger, role, concurrent run and concurrent sandbox limits.

### Non-Goals

*   A write API or console form for limits, weight or placement. The `KoraTenant` CRD is the only way to set them.
*   Soft limits and overage. Every limit is a hard refusal in this change.
*   Token-per-minute limits (budgets already bound spend).
*   Rate limits per agent or per principal.
*   Priority classes beyond the per-tenant weight.
*   Period quotas: a ceiling on total runs or total compute time per period, for example per month. Soft limits and overage are the later companion to period quotas.
*   Connectivity or harness allow-lists.

---

## User Stories

*   **US-001:** As an install operator, I want to set ceilings on a tenant's agents, triggers, roles, concurrent runs, concurrent sandboxes and sandbox size, so that one tenant cannot exhaust shared capacity.
*   **US-002:** As an install operator, I want to place a tenant's agent and sandbox workloads on chosen nodes and size its pool and warming, so that the tenant has its own capacity.
*   **US-003:** As an install operator, I want to give a tenant a scheduling weight, so that the tenant receives a proportional share of run claims.
*   **US-004:** As an install operator, I want to set a tenant's request rate limit on the inference gateway.
*   **US-005:** As a tenant admin, I want to see usage against the agent, trigger, role, concurrent run and concurrent sandbox limits, and the configured request rate and sandbox size cap, so that I know when the tenant nears a ceiling and what the others are.
*   **US-006:** As a tenant admin, I want a clear refusal that states the limit, so that I know what to change or whom to ask.

---

## Proposed Solution

### Limits and placement on `KoraTenant`

`KoraTenantSpec` gains `limits`, `placement` and `scheduling` blocks. A field left unset applies no limit and keeps today's install-wide value. kora-agents reads the set fields from the tenant registry and applies placement and pool size to the tenant's pool and sandbox pods.

The operator renders the per-tenant sandbox image warmers on the tenant placement. Warming is the placement of those warmers, and an `enabled` switch removes them.

The blocks are additive. A later field joins `limits` or the status usage without a breaking change.

### Enforcement

*   kora-agents enforces agent, run and sandbox limits.
*   kora-triggers enforces the trigger limit.
*   The policy service enforces the role limit.
*   The inference gateway enforces the request rate limit and returns 429.
*   Refusals follow the budget pattern and return `LIMIT_EXCEEDED` with the limit that applies.

### Fair claiming

Run claiming uses weighted fair queuing across tenants with pending runs. Each tenant keeps a counter, its virtual time. It advances by a stride of `1 / weight` for each claimed run, and the claimer takes the runs of the tenant with the lowest virtual time:

*   A tenant with weight 3 receives three claims for each claim of a tenant with weight 1. The default weight is 1 and the weight is an integer from 1 to 1000.
*   A tenant at its concurrent run limit is skipped. Its runs stay queued and start when a run ends. The run is not refused and the refusal code does not apply.
*   Runs inside a tenant stay in `created_at` order.

### Usage and events

`KoraTenantStatus` reports usage against the agent, trigger, role, concurrent run and concurrent sandbox limits, and the console shows it read-only. Threshold events follow the budget event pattern for those limits. Their configured values appear in the usage API and the console.

---

## Scope

### In Scope

*   The `limits`, `placement` and `scheduling` fields and the regenerated CRD.
*   Per-tenant placement, pool size and warmer placement.
*   Limit enforcement in kora-agents, kora-triggers and the policy service.
*   Weight-proportional run claiming.
*   Inference gateway rate limiting.
*   Tenant status usage for the count, run and sandbox limits, threshold events for them, a read-only console view that also shows the configured request rate and sandbox size cap, and docs.
*   Replacing "platform administrators" with "install operators" in `docs/guides/tenants.md`.

### Out of Scope

*   Everything listed under Non-Goals.

---

## Decisions on Earlier Open Questions

*   A namespace `ResourceQuota` is not part of the first cut.
*   The sandbox size cap covers `cpu`, `memory` and `disk`.
*   kora-agents applies per-tenant placement from the registry. The manifest patch mechanism cannot carry it and the operator does not render pool Deployments.

---

## References

*   [Hierarchical Budget Enforcement](../adr/2026-06-10-hierarchical-budget-enforcement.md)
*   [First-Class Workload Placement](../adr/2026-09-16-first-class-workload-placement.md)
*   [Run Scheduling](../adr/2026-10-12-run-scheduling.md)
*   [Agent Cold Tier](../adr/2026-11-22-agent-cold-tier.md)
