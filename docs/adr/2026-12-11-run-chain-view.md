# Run Chain View

**Status:** Accepted  
**Date:** 2026-12-11  
**Deciders:** Justin Wilkin  
**Technical Story:** [Run Linking PRD](../prd/run-linking.md), US-004. The run page shows the runs of the open run's link chain.

---

## Context

[Run Linking](2026-12-07-run-linking.md) stores each run's link chain in `runs.link_chain_id`. The console has no read of a chain's runs. The run page reads one run through `GET /api/v1/runs/{id}` and the agent's other runs through `GET /api/v1/runs`.

The code the decision rests on:

*   **Run read check:** `RunService.GetRun` in `backend/internal/agents/run_service.go` returns `ErrNotFound` for a run the caller may not read.
*   **Run list scope:** `readableRunScope` builds a `RunScope` from the agent types the caller may read, the caller's own runs and the delegated-run rule. `appendScope` in `backend/internal/agents/run_page.go` applies it in SQL.
*   **Run list order:** `GET /api/v1/runs` returns runs newest first in cursor pages.
*   **Chain label:** A run's `sources` list each source's origin and its object's `linkable` flag. Every run of a chain carries the sources of the others (PD5, PD6).
*   **Naming:** `GET /internal/runs/{id}/chain` already serves the event chain of `runs.caused_by`.

### The Three Questions

*   **Who is this agent?** The read changes no identity.
*   **What can it access?** The read lists only runs the caller may read under the run list's scope. A run the caller cannot read is omitted and not counted. The chain label is a source label, and sources are already tenant-wide (PD6).
*   **How does it connect?** The read changes no credential or outbound path.

### Goals

*   Serve the runs of a run's link chain to the run page in one read.
*   Apply the run list's visibility rules to every run in the chain.
*   Return the label of the object the chain started from.

### Non-Goals

*   Paging through a chain of more than 100 runs.
*   Showing that a chain holds runs the caller cannot read.

---

## Decision Drivers

*   The read must not reveal a run the caller cannot open.
*   The run page needs the chain and its label in one request that lists the oldest run first.

---

## Considered Options

### R1: Chain Read

*   **R1-A (chosen):** `kora-agents` serves `GET /api/v1/runs/{id}/link-chain`. It checks the open run with the read check of `GET /api/v1/runs/{id}` and reads the chain's runs under `readableRunScope`.
*   **R1-B (rejected):** Add a `link_chain` filter to `GET /api/v1/runs`. The list is newest first in cursor pages and carries no chain label. The page would need a second read for the open run's chain id.

### R2: Runs the Caller Cannot Read

*   **R2-A (chosen):** Omit them. The response holds no count of them.
*   **R2-B (rejected):** Count them or show a placeholder. A count reveals runs that the run read check reports as not found.

---

## Decision

**Chosen Options:** R1-A and R2-A.

### Route

`GET /api/v1/runs/{id}/link-chain` returns `{"runs": [...], "linked_by": "CON-355"}`:

*   A run the caller cannot read returns 404.
*   `runs` holds the chain's runs in the caller's tenant that the caller may read and that are not deleted. They are ordered by `created_at` and then `id`, oldest first, and capped at 100.
*   `runs` always holds the open run. A run in no chain returns only the open run.
*   Each run has the shape of a `GET /api/v1/runs` row.
*   `linked_by` is the label of the first source of the chain's earliest run that is direct and has a linkable object. It is null when that run has no such source or the run is in no chain.

The chain's earliest run is read across the whole chain, including runs the caller cannot read. The label it returns is already an inherited source on every run of the chain.

The path uses `link-chain` to keep it apart from the internal event chain route.

### BFF

The console serves `GET /api/agents/runs/{runId}/chain` with `withAuth`. It forwards the caller's token to `kora-agents` and passes an error status through. The run page reads it once per run. The left pane and the rail draw the chain from it.

### Rationale

The read reuses the run list's scope to keep one visibility rule for every run read. A second rule could drift from the list and show a run the list hides.

The cap bounds the rows one read returns and the rows the left pane draws. The open run stays past the cap so the page can always place it.

---

## Consequences

### Positive

*   The run page shows a chain without a new scope or a new authorization rule.

### Negative

*   A chain of more than 100 runs shows its 100 oldest runs and the open run.
*   A reader with a narrow scope sees a shorter chain than an admin and is not told that runs are missing.

### Neutral

*   The response adds one query for the label to each read of a run in a chain.

---

## Related Decisions

*   [Run Linking](2026-12-07-run-linking.md)
*   [Run Sources](2026-11-07-run-sources.md)
*   [Delegated Agent Identity](2026-07-23-delegated-agent-identity.md)

## References

*   [Run Linking PRD](../prd/run-linking.md)
