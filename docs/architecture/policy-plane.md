# Policy plane

runkora authorizes every action against policy before it runs. policy-service compiles the policy into OPA bundles, and the enforcement points evaluate them locally.

![Policy plane](../diagrams/policy-plane.svg)

## Authoring and compilation

policy-service owns policy authoring and compilation. It stores grants, roles, scope vocabulary and route registrations in Postgres, and services renew their route registrations every 30 seconds. It compiles these into per-tenant OPA bundles and one gateway bundle. Every policy-service replica rebuilds all bundles from Postgres every 5 seconds and after each write it takes.

A grant attaches scopes to a principal, a role maps an OIDC role to scopes, and a route declares the scope it requires. Scopes take the form `resource:path:action`. kora-agents provisions an agent's grants when its agent type is created.

## Distribution

Enforcement points pull bundles from policy-service on a poll. By default the edge OPA gateway polls every 15 to 30 seconds (`opaGateway.bundlePolling`), and the OPA sidecar in each tenant pod every 30 to 60 seconds (`operator.injection.opa.bundlePolling`). Nothing is pushed. Replicas attempt a rebuild every 5 seconds. A poll can reload an older bundle from a lagging replica until it rebuilds successfully.

## Enforcement

Every enforcement point evaluates the same compiled bundles, default-deny and fail-closed:

- edge OPA at the Istio ingress gateway, for north-south requests.
- a sidecar OPA in each tenant pod, for east-west calls leaving the pod.
- in-process middleware in control-plane services for dynamic evaluation at runtime.

## ADRs

[policy-gateway-and-authorisation-model](../adr/2026-04-14-policy-gateway-and-authorisation-model.md), [dynamic-route-scope-registration](../adr/2026-04-14-dynamic-route-scope-registration.md), [universal-gateway-policy-enforcement](../adr/2026-03-05-universal-gateway-policy-enforcement.md), [platform-scope-enforcement-middleware](../adr/2026-06-04-platform-scope-enforcement-middleware.md), [gateway-level-opa-enforcement-for-external-traffic](../adr/2026-04-27-gateway-level-opa-enforcement-for-external-traffic.md), [policy-service-replicas-shared-bundle-state](../adr/2026-12-09-policy-service-replicas-shared-bundle-state.md), [merge-policy-gateway-into-policy-service](../adr/2026-12-09-merge-policy-gateway-into-policy-service.md).

## See also

- [Policy](policy.md) for the authorization sequence.
