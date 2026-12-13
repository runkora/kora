# Run policy-service at Two Replicas with Shared Bundle State

**Status:** Accepted  
**Date:** 2026-12-09  
**Deciders:** Engineering Team  
**Technical Story:** Amends [Merge policy-gateway into the policy-service Binary](2026-12-09-merge-policy-gateway-into-policy-service.md) and the route store of [Dynamic Route-Scope Registration](2026-04-14-dynamic-route-scope-registration.md).

---

## Context

`policy-service` compiles each tenant bundle and the gateway bundle in the pod and caches them in memory (`backend/internal/policyservice/bundle/compiler.go`). A pod rebuilds a bundle at startup, on the first request for a tenant with no bundle, and after a write that pod handled (`scheduleRecompile` and `scheduleGatewayRecompile` in `backend/internal/policyservice/api/service.go`). No other pod learns of the write. A second replica serves the bundle it last built for as long as it runs.

Route registrations live in a per-pod map keyed by service and tenant (`backend/internal/policyservice/routes/store.go`). Each service re-registers every 30 seconds through the Service, and the call reaches one pod (`backend/internal/platform/clients/routescopes/keepregistered.go`). A pod that has not received a service's registration denies that service's scoped requests.

The bundle revision carries the compile time (`buildBundle` and `buildGatewayBundle` in `compiler.go`). The manifest carries a `compiled_at` time and every tar entry carries its write time. Two pods with the same inputs serve different bytes and different revisions. Enforcement points poll every 3 to 60 seconds and load a bundle whose bytes changed. An enforcement point that alternates between pods reloads on every poll.

### Non-Goals

*   Changing other services, the Istio resources, go-spiffe or the enforcement point poll intervals.

---

## Considered Options

### Propagating a Write to Every Pod

*   **Option 1 (chosen):** Every pod rebuilds every bundle from Postgres on a timer.
*   **Option 2 (rejected):** The writing pod sends a Postgres `NOTIFY` and every pod rebuilds on `LISTEN`. Each pod needs a dedicated listener connection and reconnect handling. A notification lost during a reconnect leaves a pod stale until the next write.

### Storing Route Registrations

*   **Option A (chosen):** Route registrations persist in a Postgres table that `policy-service` owns.
*   **Option B (rejected):** Route registrations persist in Redis. Redis is a fail-open cache in kora. Postgres survives a rolling upgrade and writes a registration in a transaction.

---

## Decision

`policy-service` runs two replicas that build byte-identical bundles from Postgres.

**Rebuild Loop (D1):** Each pod runs one rebuild loop in one goroutine, and only the loop stores bundles. The loop rebuilds every 5 seconds and when a grant, role, budget or route write kicks it. A kick during a rebuild queues one more rebuild, and further kicks coalesce into it. Each rebuild reads every tenant's grants, roles, budget and role memberships once and builds all tenant bundles and the gateway bundle from that read. A failed read of the route table, the tenant list or the vocabulary compiles no tenant bundle from fresh rows. Each pod publishes the route snapshot only after all shared reads succeed. A request for a tenant with no bundle gets 503 until the pod's first rebuild has read the shared tables, and 404 after it. An evaluator keeps its cached bundle on a 503. The interval is `bundle.rebuildIntervalSecs` in `backend/cmd/policy-service/config/base.yaml`.

**Route Registrations in Postgres (D2):** The `policy_route_registrations` table holds one row per service and tenant with the routes, the scope declarations and `last_seen_at`. A registration upserts its row, replaces the stored routes and scopes, and sets `last_seen_at`. A registration whose routes and scopes match the stored row changes no bundle input and triggers no rebuild. The vocabulary upsert and the prune-on-publish of a global registration are unchanged. Each pod loads the table before every rebuild and builds the routes documents from it. The rebuild deletes rows with a `last_seen_at` more than 5 minutes behind the newest `last_seen_at`. Publishers renew every 30 seconds. The tool gateway renews independently of discovery. After startup or a registry outage, each pod waits two renewal intervals after it sees recent activity before deleting stale registrations. A cached tenant absent from the registry, grants and route registrations leaves the rebuild set once a successful read confirms it has no grants. A 404 tells evaluators to discard the bundle.

**Deterministic Revisions (D3):** A bundle's revision is the first 128 bits of a SHA-256 over its files, each framed by its name and length, in hex: `<tenant_id>-<hash>` for a tenant bundle and `gateway-<hash>` for the gateway bundle. The manifest drops `compiled_at`, every tar entry carries a fixed modification time, and routes load in service and tenant order. Pods with the same inputs serve one set of bytes under one revision.

**Per-Tenant Isolation, Fail Closed After a Limit (D4):** A tenant whose read or compile fails keeps its last compiled bundle, and every other tenant still compiles and stores. The gateway bundle uses each tenant's last successfully read rows, and a successful read updates them even when the tenant's bundle compile fails. Once a tenant's last successful compile is older than `bundle.failClosedAfterSecs` (5 minutes by default), its bundle is a deny-all bundle and the gateway bundle denies it. The deny-all bundle keeps the policy files and routes, holds no grants, role mappings, memberships or budgets, and gets a content-hash revision like any other bundle. The tenant bundle and the tenant's gateway entry carry a denied flag, and the deny covers every route, including routes registered without a scope and requests from delegation-required agents. The edge, the OPA sidecar and the in-process scope enforcement each refuse such a request with the reason `deny:tenant_denied`. Only a successful compile resets the limit. Every tick checks it, and a tick whose shared read fails builds the deny-all bundles from the last good tenant list, vocabulary and routes. Each rebuild stops reading at `bundle.rebuildTimeoutSecs` (30 seconds by default). The rebuild reads up to four tenants at once. A hung tenant read holds one of the four until the deadline and fails its own tenant, and the other tenants compile. A tenant whose read has not started by the deadline fails too, whether reads hang or are slow. The next rebuild starts with the first queued tenant whose read the deadline interrupted or prevented. Each rebuild checks the failure limit after the reads finish. The service refuses to start unless the timeout is below the limit. The next successful rebuild restores the normal bundle. The pod logs an error once when a tenant's rebuilds start failing and once when it crosses the limit. It logs once more when the tenant recovers. The policy stats endpoint reports each tenant as `current`, `failing` while it serves its last good bundle inside the limit, or `denied`, with the time of its last successful compile. The grace period protects only a bundle that compiled on this pod. A tenant with no successful compile on the pod serves the deny-all bundle and is denied in the gateway bundle at once, until its first successful compile.

**Chart (D5):** `policyService.replicas` defaults to 2. A PodDisruptionBudget with `policyService.podDisruptionBudget.minAvailable: 1` keeps one pod available during a drain and follows the operator's budget. A topology spread constraint on `kubernetes.io/hostname` with `maxSkew: 1` and `ScheduleAnyway` places the pods on different nodes when the cluster has the capacity. Readiness on port 8083 returns 503 until the published gateway bundle contains the policy service’s own global routes. Liveness on port 8084 stays independent of publication. Other services need a ready endpoint to register. On an empty registry, requests for their routes can be denied until registration, rebuild and polling complete.

---

## Consequences

### Positive

*   An enforcement point reloads a bundle only when its content changes, whichever pod serves the poll.
*   A restarted pod serves every live registration from its first rebuild. A service does not need to re-register first.
*   A node drain or a pod failure leaves one pod serving bundles, checks and the policy API.

### Negative

*   Each pod reads every tenant's grants, roles, budgets, role memberships and the vocabulary every 5 seconds. The database load grows with tenants and replicas. At 500m CPU and 128 MiB, 20 warm runs of `BenchmarkRebuild` with 100 tenants and 100 grants per tenant averaged 441 ms per rebuild and peaked at 39.1 MiB of container memory. The benchmark uses in-memory repositories and excludes concurrent traffic. Measure database latency and workload size before sizing a deployment.
*   The five-minute expiry threshold is relative to the newest renewal. Cleanup pauses during a registry outage and recovery.
*   A poll can reload an older grant from a lagging replica after a revocation. Each replica picks up the change on its next successful rebuild. Enforcement points see it on their next successful poll of an updated replica. The five-second interval sets the rebuild cadence, not a deadline.
*   A tenant whose reads or compile keep failing while Postgres serves other tenants is denied every request once the configured limit passes, until its rebuild succeeds.
*   Each pod reads the tenant registry from its own ConfigMap volume. After a registry change the pods can serve different gateway bundles until the kubelet updates both volumes.

### Neutral

*   The `Last-Modified` header and the stats endpoint's compile time remain per pod. Neither is part of the bundle bytes.
