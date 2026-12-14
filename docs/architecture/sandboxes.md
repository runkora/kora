# Sandboxes

In runkora, a sandbox is an isolated pod that an agent provisions for its run when its task needs compute or tooling, such as building and testing code. `kora-agents` creates the sandbox in the tenant namespace when the agent calls `provision_sandbox`, and deletes it when the run ends. See [sandboxes](../concepts/sandboxes.md) for environments, sandbox images and the tools an agent uses to manage its sandbox.

The sandbox and the agent runtime pod mount the same run workspace. `kora-shell` runs every shell command the agent issues inside the sandbox, while the agent harness stays in the agent runtime pod.

## Sandbox pod

Each sandbox is a single pod named `sandbox-<run>` with one `sandbox-exec` container from the environment's image. The kora-operator injects the same sidecars as the agent runtime pod. SPIRE issues the sandbox its own SVID for the run. Sandbox egress passes the same identity and policy checks as the agent runtime pod's egress. See [agent execution](agent-execution.md) for the full pod anatomy.

A sandbox runs the agent's own code. Each sandbox pod runs as a non-root user under the restricted Pod Security level, with a read-only root filesystem, no Linux capabilities and no Kubernetes service account token. CPU and memory come from the environment's size. The environment's disk size sets a local volume on the node for the sandbox's home directory, `/tmp`, build caches and installed tools.

## Running commands

Commands reach the sandbox over gRPC:

1. `kora-agents` mints a token for the run when it provisions the sandbox.
2. The session-manager writes the sandbox's address and the token into the run's workspace. Landlock keeps every other run on the pod out of that workspace.
3. `kora-shell` checks for the address on every command and streams the command to `sandbox-exec` on port 50051 with the run's token. Without a sandbox it refuses the command and tells the agent to call `provision_sandbox`.
4. `sandbox-exec` rejects any call without the token. Another run on the same agent that finds the address cannot execute commands in the sandbox.

After each command, `sandbox-exec` adds the name, description and path of each new skill in a repository's `.claude/skills` or `.agents/skills` folder to the command's output. After an output over 16 KiB, it adds them at the start of the next command's output.

## Placement

A sandbox shares its workspace volume with its agent runtime pod. kora has two placement modes that decide whether sandboxes scale with your agent runtime pods or independently of them.

Co-located schedules each sandbox onto the node of its agent runtime pod. Separate pool runs sandboxes on their own node pool. Either mode can add the sandbox mount for faster builds on local disk.

| Mode | Setting | Where the sandbox runs |
| --- | --- | --- |
| Co-located | `agents.workspace.accessModes: [ReadWriteOnce]` (default) | On the same node as its agent runtime pod |
| Separate pool | `ReadWriteMany` workspace and `agents.workloads.sandbox` placement | On its own node pool |
| Sandbox mount | `sandboxMount.enabled: true` | Either of the above, with its working folder on local disk |

### Tenant placement

A `KoraTenant` can add a node selector and tolerations in `placement`. `kora-agents` applies them to the agent runtime pods and the sandboxes of that tenant, after `agents.workloads` and before manifest patches. Over `ReadWriteOnce` storage a sandbox stays on the node of its agent runtime pod and takes the tolerations only. See [Tenants](../guides/tenants.md#limits-placement-and-scheduling) for the full rule.

### Co-located

Co-located is the default mode. It fits clusters without shared storage, and agents with small sandboxes that can share a node with their agent runtime pod. It runs on the `ReadWriteOnce` block storage every managed cluster provides, with fast file access and no extra setup. kora also supports fast network storage in separate pool mode, but it takes more work to set up and is not available on every cluster.

`kora-agents` pins each sandbox to the node of its agent runtime pod with a required pod affinity. A sandbox for a full node stays pending until capacity frees on that node. New nodes from a cluster autoscaler cannot run it. When the provisioning budget runs out, the run records `sandbox_lost` with the scheduler's reason. A pod that was placed but never became Ready is reported the same way, with its phase and each container's waiting or terminated reason (IP addresses removed).

![Sandbox placement: co-located](../diagrams/sandbox-co-located.svg)

### Separate pool

Separate pool fits clusters with shared storage, and agents with heavy sandboxes that need to scale independently of their runtime pods. It needs a `ReadWriteMany` storage class, such as EFS, Filestore or an NFS server. Build speed depends on the file system behind that storage class.

Sandboxes run on their own node pool with the node selector, tolerations and affinity under `agents.workloads.sandbox`. A sandbox will stay pending until a node has room or a cluster autoscaler adds a new sandbox node. The sandbox pool can scale to zero when no run needs a sandbox. Every cold start then waits for a node to boot. [Capacity warming](#warming) is configurable to hold a node open for quick provisioning.

![Sandbox placement: separate pool](../diagrams/sandbox-separate-pool.svg)

### Sandbox mount

Builds and tasks that write many small files are slow on most shared storage. The sandbox mount moves each sandbox's working folder, `/workspaces/<run>/sandbox`, onto its own node's disk to perform at local disk speeds. The agent's harness then reaches it over NFS. `kora-sandbox-mount` runs on every sandbox and agent node. It exports the folder with the kernel NFS server on the sandbox's node and mounts it over NFSv4.2 on the agent runtime pod's node. The session-manager waits up to 60 seconds for the mount before it hands the sandbox to the agent.

![Sandbox mount](../diagrams/sandbox-mount.svg)

The sandbox mount requires `kora-sandbox-mount` to run as a privileged container on the host network of every agent and sandbox node. Clusters that do not allow privileged workloads can use co-located or separate pool without the mount. Agent and sandbox nodes also need the kernel `nfsd` and NFSv4 client modules. Port 20490, set by `sandboxMount.port`, must be open from agent nodes to sandbox nodes. In co-located mode, both pods share a node and the mount stays on that node.

The working folder is deleted when its sandbox is deleted or replaced.

## Warming

A cold sandbox waits for its image to pull and, in a pool that scales to zero, for a node to boot. kora has two warming settings that remove these waits.

| Setting | Removes the wait for | Cost |
| --- | --- | --- |
| Image warming | The image to pull | A DaemonSet per tenant and warm image, and disk on every sandbox node |
| Capacity warming | A node to boot | The idle nodes held open as headroom |

Image warming keeps a sandbox image pulled on every sandbox node. Setting `warm` on a `SandboxImage`, or `agents.sandboxImages.warmBase` for `kora-base`, runs a DaemonSet that pulls the image. Its pods also pull the istio-proxy, identity-proxy and opa sidecar images. The DaemonSet runs on the nodes the tenant's `placement` selects, and a tenant that sets `placement.warming.enabled: false` runs none.

Capacity warming holds sandbox nodes open. With `agents.sandboxWarming.mode: capacity`, kora runs placeholder pods at priority -10. Placeholders reserve a default-size sandbox. Setting `agents.sandboxWarming.resources` to a larger reservation allows you to warm nodes for environments that exceed the default. A new sandbox can preempt a placeholder and start straight away. The evicted placeholder goes pending, and the cluster autoscaler then boots a new node ready for the next sandbox. `agents.sandboxWarming.replicas` sets how many warm nodes you require as headroom.

## When a sandbox dies

If a sandbox dies mid-run, the agent's next command fails to reach it and `kora-shell` asks the session-manager for a new one. The session-manager provisions a new sandbox through `kora-agents` within these limits:

| Limit | Setting | Default |
| --- | --- | --- |
| Attempts | `agents.guardrails.sandboxProvisionAttempts` | 3 |
| Wait before a retry, doubling each time | `agents.guardrails.sandboxProvisionBackoffSecs` | 5 seconds |
| Total time across attempts, at most 600 | `agents.guardrails.sandboxProvisionBudgetSecs` | 600 seconds |

Everything in the lost sandbox is gone, including installed tools, build caches and, with the sandbox mount, its working folder. The new sandbox starts fresh.

A sandbox that runs out of memory is replaced at the same size. The agent is told which files were lost and to call `replace_environment` with a larger environment.

A tenant can cap its sandboxes with `limits.concurrentSandboxes` and `limits.sandboxSize` on its `KoraTenant` (see [Tenants](../guides/tenants.md#sandbox-limits)). Before kora-agents creates a sandbox pod it checks the size against the cap, then takes a per-tenant lock, lists the tenant's live sandbox pods by their `runkora.io/role=sandbox` label and refuses with `LIMIT_EXCEEDED` when the count has reached the limit. A pod that already exists for the run is exempt. The lock covers the list and the pod writes. It is released before the wait for a dead pod of the same name to go away and before the wait for Ready. Replacing a live sandbox with one in another environment keeps the lock until the old pod is gone and the new pod is created, bounded by the 60 second wait for the pod to go away. Other provisions of the tenant queue in the kora-agents process meanwhile and hold no database connection. A limit refusal ends provisioning at once: it is not retried and does not record `sandbox_lost`.

When every attempt fails, the run records `sandbox_lost` with the reason: the scheduler's message for an unplaced pod, or the pod's state (`The sandbox pod did not become ready: ...`) for a pod that never became Ready. The `sandbox_status` failed event carries the same detail. The agent cannot provision another sandbox until a person replies to the run.

## Related decisions

- [Sandbox provisioning and shell proxy](../adr/2026-05-11-sandbox-provisioning-and-shell-proxy.md)
- [Sandbox exec trust boundary](../adr/2026-09-18-sandbox-exec-trust-boundary.md)
- [Agent workspace model](../adr/2026-05-11-agent-workspace-model.md)
- [Sandbox workspace mount](../adr/2026-10-08-sandbox-workspace-mount.md)
- [Sandbox environments](../adr/2026-10-03-sandbox-environments.md)
- [Agent run guardrails](../adr/2026-09-29-agent-run-guardrails.md)
