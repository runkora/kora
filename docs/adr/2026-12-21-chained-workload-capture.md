# Chained workload traffic capture

*   **Status** Accepted
*   **Date** 2026-12-21
*   **Deciders** kora Core Team
*   **Technical Story** [Standalone workload identity and enforcement](../prd/standalone-workload-identity-and-enforcement.md)

## Context

The [agent egress policy](2026-09-30-agent-pod-egress-lockdown.md) relies on both network restrictions and transparent interception. Removing Istio removes the component that directs connections to Envoy. Child processes can choose their own resolver, open sockets to literal addresses and ignore proxy variables.

**How does it connect?** A pod needs interception before untrusted processes can start. **What can it access?** The existing network policies, Envoy, OPA and the egress broker remain responsible for destination and action authorization. **Who is this agent?** Network setup does not attest workloads or hold SPIFFE keys.

## Decision Drivers

*   Agent and sandbox containers must meet Restricted admission requirements on Kubernetes 1.34.
*   The cluster operator controls the primary network and may operate a separate mesh for other workloads.
*   An installer failure can affect every new pod on a participating node.

## Considered Options

*   **DNS routing and explicit proxies (rejected)** Clients can ignore both. NetworkPolicy alone cannot broker credentials before forwarding a request.
*   **Rootless network namespaces (rejected)** The default runtime security profile blocked creation in Restricted pods on the tested Kubernetes 1.34 and 1.36 clusters.
*   **Separate RuntimeClass (deferred)** A second containerd configuration isolated a missing binary on k3s. It requires access to runtime configuration and a second copy of the primary network list.
*   **Chained plugin (chosen)** The existing runtime invokes the plugin inside the pod setup sequence. Privilege stays on selected Linux workers.

## Decision

Install one Helm-managed `kora-cni` DaemonSet on selected workers and append a plugin to the administrator-selected CNI configuration list.

The primary provider owns interfaces, routes, addresses and network policy. The chained plugin preserves its result. Only workloads selected by trusted admission receive capture rules. Admission must require the correct capture mode and startup check, exclude other transparent interception, and reserve the proxy and helper UIDs.

The plugin will enter only the new pod network namespace. The agent profile will redirect outbound TCP to local Envoy and deny unhandled outbound traffic. Exceptions cover cluster DNS, trusted bootstrap traffic and authenticated sandbox execution. The service profile will capture platform service ports and retain existing infrastructure egress. Local identity exchange will have a separate UID check. Unsupported address families must fail closed.

## Consequences

### Positive

Agent clients keep their original URLs. The installation leaves other workloads on their existing network path.

### Negative

The installer needs privileged access to the node's CNI directories and permission to read pod metadata. A missing binary prevented a new unrelated pod from starting in the Flannel experiment. Dedicated workers limit the impact of this failure.

### Neutral

An unrelated mesh can operate elsewhere in the cluster. Shared interception inside a protected pod remains outside the supported configuration.

## Implementation

The installer will publish the binary before registering it and preserve existing entries in order. A local socket will provide pod selection without copying Kubernetes credentials to the host. An unavailable selector must leave unrelated pods functional. Every protected pod must prove redirection from an unprivileged init container before Envoy or application startup. A missing registration or failed lookup will hold that pod in initialization.

The installer will check for configuration drift and report readiness. During removal it will detach only its own entry. Existing pod rules live until network namespace teardown. Retain the executable while the runtime might still invoke the plugin.

## Validation

On fresh protected and unrelated pods, check literal address interception, name resolution, default denial, proxy failure, missing registration and removal. Verify the primary provider order after each change. Check both address families and refuse unsupported configurations. Repeat the checks for each supported provider and runtime before claiming compatibility.

Cilium is a launch requirement. Qualify the primary CNI list, socket load balancing, service translation and NetworkPolicy enforcement together. Verify that a Cilium restart preserves capture. Do not change cluster-wide Cilium settings from the installer.

## Related Decisions

*   [Service mesh and network enforcement](2026-03-05-service-mesh-and-network-enforcement-infrastructure.md)
*   [Enforcement sidecar injection and preflight](2026-09-04-enforcement-sidecar-injection-and-preflight.md)

## References

*   [Container Network Interface specification](https://www.cni.dev/docs/spec/)
*   [Kubernetes pod security standards](https://kubernetes.io/docs/concepts/security/pod-security-standards/)
