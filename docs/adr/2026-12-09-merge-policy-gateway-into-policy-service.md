# Merge policy-gateway into the policy-service Binary

**Status:** Accepted
**Date:** 2026-12-09
**Deciders:** Engineering Team
**Technical Story:** FAC-190, part of the Istio removal work. Amends [Multi-Service Backend Deployment Structure](2026-03-19-multi-service-backend-deployment-structure.md) and the PDP/PAP and PEP split in [Policy Gateway and Authorisation Model](2026-04-14-policy-gateway-and-authorisation-model.md).

---

## Context

`policy-gateway` is a thin HTTP transport over the `platform/policy` evaluator. It serves `/policy/check`, `/policy/query`, `/policy/scopes`, `/policy/scopes/explain` and `/policy/check/simulate` for the frontend BFF and other non-Go callers. It holds no state and owns no tables. It polls the bundle that `policy-service` serves, so every check already depends on `policy-service`.

It costs a binary, an image, a Deployment, a Service, a ServiceAccount, a DestinationRule and an in-mesh hop. `policy-service` already runs an in-process evaluator over the same bundle, a token verifier and a Redis client.

### Non-Goals

Changing the policy-service bundle cache, the Istio resources, go-spiffe or any other service.

---

## Options

1. **Keep `policy-gateway` as its own binary.** No change, but the extra binary, Deployment and in-mesh hop stay.
2. **Mount the routes on the existing `policy-service` listener (8083).** Simplest, but the tenant network policy admits 8083, so tenant and sandbox pods could reach the authorization API.
3. **Serve the routes from `policy-service` on a second port.** One binary fewer, and the network policy can keep tenants off the new port. Chosen.

---

## Decision

The `policy-service` binary serves the policy-gateway routes. `cmd/policy-gateway` is deleted.

**D1. A second port.** `policy-service` mounts `policygw.Controller` on a second listener (`server.gatewayPort`, 8084, base path `/v1`). The first listener (8083) is unchanged. The tenant network policy keeps allowing 8083 only, so tenant and sandbox pods cannot reach the new port. The operator's `tenant_netpol.go` is unchanged. The controller reuses the policy-service evaluator, token verifier and JTI blocklist.

**D2. Paths unchanged.** The routes keep their paths. The frontend changes its base URL only: `POLICY_GATEWAY_URL` now points at `kora-policy-service` on port 8084.

**Replicas.** `policy-service` runs two replicas that build their bundles from shared Postgres state ([Run policy-service at Two Replicas with Shared Bundle State](2026-12-09-policy-service-replicas-shared-bundle-state.md)).

**Chart.** The `policy-gateway` templates and the `policyGateway` values are removed. The `opa-policy-ext-authz` EnvoyFilter configures the OPA sidecars of tenant pods, not the gateway, so it stays, in `templates/platform/opa-policy-envoyfilter.yaml`. The `kora-policy-service` Deployment and Service gain the 8084 port. The stale 9090 "policy-gateway ext_authz" entry is removed from the system network policies.

---

## Consequences

- One binary, image and Deployment fewer, and one in-mesh hop fewer for every check.
- A check outage and a policy API outage now share one pod. Checks already depended on the bundle this pod serves.
- A helm upgrade removes the `kora-policy-gateway` Deployment, Service, ServiceAccount and DestinationRule. The frontend ConfigMap changes in the same release, so the BFF rolls onto the new URL.
- The SPIFFE ID `system/policy-gateway` is no longer issued.
