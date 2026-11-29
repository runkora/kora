# Upgrade runkora

In kora, a release ships the `kora-crds` and `kora` charts together at one version. An upgrade migrates the database schema before it changes any workload. Each release's schema works with the binaries of the release before it. The current release keeps serving during the rollout. A rollback leaves the database untouched.

The following guide assumes kora is already installed. See [Install runkora on Kubernetes](install-on-kubernetes.md) for the install.

## Before you upgrade

Each release's `compatibility.yaml` lists the Kubernetes, Istio, SPIRE, PostgreSQL and Helm versions it supports. Read it with the release notes on GitHub. Upgrade anything the new release no longer supports first.

You can upgrade from any earlier release straight to the target. The migration applies every pending change in one pass. When an upgrade skips a minor version, pods from the old release can return errors until the rollout finishes.

## Upgrade the charts

Upgrade `kora-crds` first, then `kora`, with the values file you installed with:

```bash
helm upgrade kora-crds oci://ghcr.io/runkora/charts/kora-crds \
  --namespace kora-system --version <target>
helm upgrade kora oci://ghcr.io/runkora/charts/kora \
  --namespace kora-system --version <target> --values kora.yaml
```

If you use a [theme](white-labelling.md), pass `--set-file theme.document=theme.yaml` on every upgrade. An upgrade without it removes the theme.

Keep `global.trustDomain` unchanged. Every workload's identity contains the trust domain. Changing it means migrating every identity on the platform.

Once the rollout finishes, check the platform the same way as after the install. See [Verify the installation](install-on-kubernetes.md#verify-the-installation).

## When a migration fails

Helm runs the migration as the `kora-migrate` Job before it changes any workload. A failed Job stops the upgrade. The current release keeps serving. Read the Job's output to find the cause:

```bash
kubectl logs job/kora-migrate -n kora-system
```

A migration that runs longer than `migrate.activeDeadlineSeconds`, 240 seconds by default, fails. If you raise the value, also raise Helm's `--timeout` above it. Otherwise Helm fails the release while the Job is still running.

Fix the cause, then run the same `helm upgrade` again.

## Roll back

kora supports rolling back to the previous revision only:

```bash
helm rollback kora <previous revision> --namespace kora-system
```

A rollback reverts kora's workloads. The database schema and the CRDs stay at the newer release. The previous release's binaries run against them. kora never runs a down migration. A rollback from 0.13.0 to 0.12.0 is the exception while agents run. See [Before you upgrade to 0.13.0](#before-you-upgrade-to-0130).

## What is new in 0.13.0

Read this section before you upgrade to 0.13.0 from an earlier release.

### Before you upgrade to 0.13.0

The release replaces each agent's StatefulSet with a per-tenant pool of session-manager pods. The first `kora-agents` start deletes every agent StatefulSet and the HorizontalPodAutoscaler, PodDisruptionBudget and workspace claims an earlier release created for them. Do the following first:

- Let runs finish. Runs on the old pods finish within `agents.scheduling.drainGracePeriodSecs`, and idle runs on them end at the upgrade.
- Expect idle agent pods to start cold. Files that finished runs left in an agent pod's workspace are not kept. A pool pod's workspace is deleted with the pod.
- Plan node capacity. Each tenant keeps `agents.pool.size` unbound pods, 2 by default, at the full `agents.workloads.sessionManager` requests. See [Size the agent pod pool](prepare-your-cluster.md#size-the-agent-pod-pool).
- Rename `maxConcurrentRunsPerPod` to `maxConcurrentRuns` in every declared `Agent`. The field now caps the agent's runs across all its pods. The migration copies each agent's existing value.
- Rename any `Agent` named `session-manager-pool`. The name is reserved for the tenant pool.
- Remove manifest patches that target a HorizontalPodAutoscaler or a PodDisruptionBudget in `agents.manifestPatches`. A StatefulSet patch now applies to the pool of every tenant it selects, and no patch reaches one agent's pods alone. See [Advanced customisations](advanced-customisations.md).
- Keep Istio's `meshConfig.pathNormalization.normalization` off `NONE`. With `NONE` the operator's preflight fails the `istio-path-normalization` check and every tenant stays `Degraded`.

You cannot roll back to 0.12.0 while agents run. The older release recreates the agent StatefulSets and does not read the pod a run is bound to.

### New resources and services

- `Grader`: a new custom resource in `kora-crds` that scores an agent's ended runs. See [Create a Grader](create-a-grader.md) and [Graders](../concepts/graders.md). Upgrade `kora-crds` first, as in [Upgrade the charts](#upgrade-the-charts), so the kind exists before any tenant declares one.
- `kora-events`: a new service, 2 replicas by default, that records platform events and serves them on port 8099. It uses the database and Redis you configured for the other services. See [Events](../concepts/events.md) and [Event spine](../architecture/event-spine.md).
- `kora-agent-wake-reserve`: a DaemonSet that holds room on each session-manager node for warm pods to grow back. It runs only when `agents.scheduling.warmAfterSecs` is above 0 and `agents.workloads.sessionManager` pins its nodes with a node selector or a required node affinity.
- Trigger `kind: event`: a trigger can fire on a platform event. It skips events about its own runs unless `ignoreOwnRuns` is `false`. See [Create a trigger](create-a-trigger.md).
- `InferenceProvider` `headers`: a compatible provider can send extra request headers. See [Register an inference provider](register-inference-provider.md).
- `KoraTenant` `spec.events.retentionDays`: how long a tenant's events are kept. See [Onboard a tenant](tenants.md).
- `Connection` adapter `apikey`: it needs a DNS hostname as `baseHost`. A bare IP address is refused. See [Register a connection](register-connection.md#apikey).

### New and changed chart values

| Value | Default | What changed |
| --- | --- | --- |
| `koraEvents.replicas` | `2` | New. Replicas of `kora-events`. |
| `koraEvents.retention.defaultDays` | `30` | New. Days events are kept when a `KoraTenant` sets no `spec.events.retentionDays`. |
| `agents.pool.size` | `2` | New. Unbound session-manager pods each tenant keeps ready. |
| `agents.scheduling.minReplicas` | `1` | Was `2`. Pods a warm agent keeps. |
| `agents.scheduling.maxReplicas` | `10` | New. Pods an agent runs at most. |
| `agents.scheduling.warmAfterSecs` | `300` | New. Seconds after an agent's last run before its idle pods shrink. `0` keeps pods at full size. |
| `agents.scheduling.coldAfterSecs` | `1800` | New. Seconds after an agent's last run before its pods are deleted. `0` keeps every agent at `minReplicas`. |
| `agents.scheduling.startBudgetSecs` | `180` | Unchanged. A run now fails only when no agent pod is Ready or coming up for it. |
| `agents.scheduling.scalerConcurrency` | `4` | New. Agents one `kora-agents` replica's scaler checks at once. |
| `agents.scheduling.placementWatermark` | `0.70` | New. Memory fraction a pod stays below to take a run. |
| `agents.scheduling.pressureLimit` | `0.90` | New. Memory fraction at which the session-manager kills its most recent run. |
| `agents.workloads.sessionManager.memory` | `1Gi` | New. Memory request and limit of the session-manager container. |
| `agents.workloads.sessionManager.cpu` | `250m` | New. CPU request of the session-manager container. |
| `agents.wakeReserve.enabled` | `true` | New. Runs the `wake-reserve` DaemonSet. |
| `agents.silenceTimeoutSecs` | `900` | New. Seconds an active run may record no events before it fails as `run_stalled`. |
| `agents.grading.windowTokens`, `concurrency`, `pollIntervalSecs` | `247000`, `4`, `2` | New. Settings of the grading worker in each `kora-agents` replica. |
| `inferenceGateway.maxDecisionTimeoutSecs` | `60` | New. Most seconds a `POST /v1/systemone` caller may give each upstream attempt. |
| `frontend.nodeOptions` | `--max-semi-space-size=16` | New. `NODE_OPTIONS` for the frontend server. |
| `frontend.config.koraEventsUrl` | empty | New. Overrides the address the frontend uses for `kora-events`. |

`helm show values oci://ghcr.io/runkora/charts/kora --version <target>` lists every value. A `NODE_OPTIONS` entry in `frontend.extraEnv` replaces `frontend.nodeOptions`.

### New migrations

The `kora-migrate` Job applies these before it changes any workload:

| Service | Migrations | What they add |
| --- | --- | --- |
| `kora-events` | 4 | The `event_outbox`, `events`, `event_relay_state` and `event_outbox_dead` tables. |
| `kora-agents` | 12 | Run sources, trigger kind, message sender, `agent_types.max_concurrent_runs`, Grader and grade tables, a config digest and a pod name on runs, and two run indexes. |
| `kora-triggers` | 2 | Event triggers, and the `cancelled` status for deliveries of a deleted trigger. |

The `agent_types.max_concurrent_runs` migration keeps the old per-pod column for the release before it, so the previous binaries keep working during the rollout.

### What operators see

- An agent idle past `agents.scheduling.warmAfterSecs` shrinks its pods in place. In-place pod resize is on by default from Kubernetes 1.33 and GA in 1.35. On a cluster with the `InPlacePodVerticalScaling` feature gate off, set `agents.scheduling.warmAfterSecs: 0`.
- An agent idle past `agents.scheduling.coldAfterSecs` holds no pod. Its next run binds a pool pod. With the SPIRE sync settings in [Prepare your cluster](prepare-your-cluster.md), the agent gets its identity about 2 seconds after the bind.
- A warm agent keeps one pod at least, down from 2. A pod that holds a run is protected from eviction. An idle pod is not.
- The console replaces the Dashboard with a Runs tab, and the start modal with a chat page.
- Monitor runkora lists the new metrics and the commands to watch the pool. See [Monitor runkora](monitor-kora.md).

## References

- [Database migrations](../adr/2026-09-10-database-migrations.md): the compatibility contract and the migration Job.
- [Install and distribution model](../adr/2026-09-04-install-and-distribution-model.md): chart order and rollback.
