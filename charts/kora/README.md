# kora

![Version: 0.0.0](https://img.shields.io/badge/Version-0.0.0-informational?style=flat-square) ![Type: application](https://img.shields.io/badge/Type-application-informational?style=flat-square) ![AppVersion: 0.0.0](https://img.shields.io/badge/AppVersion-0.0.0-informational?style=flat-square)

kora's control plane runs the operator, the cluster-scoped identity and gateway resources, and the platform services. Install kora-crds first. The default profile uses Istio and SPIRE. Standalone enforcement uses the kora capture installer and workload issuer.

**Homepage:** <https://github.com/runkora/kora>

## Maintainers

| Name | Email | Url |
| ---- | ------ | --- |
| Justin Wilkin |  | <https://github.com/justinwilkin> |
| Tom Morelly |  | <https://github.com/FalcoSuessgott> |
| Qj Stout-Spykers |  | <https://github.com/QjStout> |
| Chandan Joshi |  | <https://github.com/cjoshidev> |

## Requirements

Kubernetes: `>=1.34.0-0`

| Repository | Name | Version |
|------------|------|---------|
| oci://ghcr.io/istio/release/charts | ingressGateway(gateway) | 1.31.1 |

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| agents.affinity | object | `{}` |  |
| agents.authorizationPolicy.enabled | bool | `true` |  |
| agents.config.sandboxGitAuthorEmail | string | `""` |  |
| agents.config.sandboxGitAuthorName | string | `""` |  |
| agents.config.sandboxImage | string | `""` |  |
| agents.config.sessionManagerDigest | string | `""` |  |
| agents.config.sessionManagerImage | string | `""` |  |
| agents.configOverrides | object | `{}` | Raw config merged last over kora-agents' rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. e.g. {cmd/kora-agents: {drafts: {retentionDays: 7}}} |
| agents.environments.defaultSize | object | `{"cpu":"2","disk":"10Gi","memory":"4Gi"}` | Size for an environment that sets none, and for the built-in default. |
| agents.environments.maxSize | object | `{}` | Largest size an environment may request. An unset field takes the value of `defaultSize`. Raise it to what a sandbox node holds: see docs/guides/sandbox-nodes.md. |
| agents.extraEnv | list | `[]` |  |
| agents.extraVolumeMounts | list | `[]` |  |
| agents.extraVolumes | list | `[]` |  |
| agents.grading.concurrency | int | `4` | Grade jobs one kora-agents replica grades at once. |
| agents.grading.pollIntervalSecs | int | `2` | Seconds between polls for due grade jobs. |
| agents.grading.windowTokens | int | `247000` | Decision model input window, in tokens, that a run's state is fitted to. |
| agents.guardrails.sandboxProvisionAttempts | int | `3` | Re-provisioning attempts when a run's sandbox dies. |
| agents.guardrails.sandboxProvisionBackoffSecs | int | `5` | Seconds before the second attempt; doubles for each attempt after. |
| agents.guardrails.sandboxProvisionBudgetSecs | int | `600` | Seconds across all attempts. At most 600, so the agent's tools still hear the outcome. |
| agents.idleTimeout.manualSecs | int | `1200` | Seconds a run a person started (dashboard or API) may stay idle. |
| agents.idleTimeout.triggerSecs | int | `300` | Seconds a run a trigger started may stay idle. Shorter, because nobody is watching it. |
| agents.image.digest | string | `""` |  |
| agents.image.pullPolicy | string | `""` |  |
| agents.image.registry | string | `""` |  |
| agents.image.repository | string | `"kora-agents"` |  |
| agents.image.tag | string | `""` |  |
| agents.integrationsConfigMap | string | `"kora-integrations"` | Operator-owned integration registry ConfigMap; the service reads it to list the tenant's integrations. |
| agents.landlock | string | `"enforce"` | Landlock confinement of agent runs: `enforce` or `bestEffort`. With `enforce`, an agent pod on a node whose kernel lacks Landlock ABI v2 fails readiness and its session-manager log names this setting. `bestEffort` runs agents with whatever confinement the kernel supports, down to none. Use it only where the node kernel has no Landlock, such as some local VMs. |
| agents.manifestPatches | object | `{}` |  |
| agents.nodeSelector | object | `{}` |  |
| agents.podAnnotations | object | `{}` |  |
| agents.podLabels | object | `{}` |  |
| agents.pool.size | int | `2` | Unbound session-manager pods each tenant keeps ready. kora-agents adds one for each agent with a pending run and no bound pod. |
| agents.priorityClassName | string | `""` |  |
| agents.replicas | int | `1` |  |
| agents.resources.limits.cpu | string | `"500m"` |  |
| agents.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| agents.resources.requests.cpu | string | `"100m"` |  |
| agents.resources.requests.memory | string | `"64Mi"` |  |
| agents.sandboxImages.bundled.go.enabled | bool | `true` | Register kora-go: the base image plus golangci-lint, buf and protoc. |
| agents.sandboxImages.bundled.go.image | string | `""` | Image reference for kora-go. Empty uses the release image. |
| agents.sandboxImages.bundled.go.warm | bool | `false` | Keep kora-go pulled on the nodes that run sandboxes. |
| agents.sandboxImages.bundled.node.enabled | bool | `true` | Register kora-node: the base image plus Node LTS and pnpm. |
| agents.sandboxImages.bundled.node.image | string | `""` | Image reference for kora-node. Empty uses the release image. |
| agents.sandboxImages.bundled.node.warm | bool | `false` | Keep kora-node pulled on the nodes that run sandboxes. |
| agents.sandboxImages.bundled.python.enabled | bool | `true` | Register kora-python: the base image plus ruff and pytest. |
| agents.sandboxImages.bundled.python.image | string | `""` | Image reference for kora-python. Empty uses the release image. |
| agents.sandboxImages.bundled.python.warm | bool | `false` | Keep kora-python pulled on the nodes that run sandboxes. |
| agents.sandboxImages.registryMirrors | object | `{}` | Registry hosts the operator reads through another host. Keys are the host in image references. A value given as http://host is read over plain HTTP. Use http:// for a local registry only. |
| agents.sandboxImages.registryPorts | list | `[]` | Registry ports other than 443 the operator may dial to validate images. |
| agents.sandboxImages.warmBase | bool | `false` | Keep kora-base pulled on the nodes that run sandboxes. A SandboxImage sets its own with spec.warm. Each warm image runs one DaemonSet per tenant. Its pods also pull the istio-proxy, identity-proxy and opa sidecar images. |
| agents.sandboxStartupSeconds | int | `120` | Seconds a sandbox container (sandbox-exec, identity-proxy, opa) may take to start before its startup probe restarts it. A ceiling for a stuck container, well above a normal start. Probes check every second, so a healthy start is not delayed. |
| agents.sandboxWarming.affinity | object | `{}` |  |
| agents.sandboxWarming.mode | string | `"none"` | Warm-start strategy. `none` accepts cold starts. `capacity` runs a low-priority placeholder that holds a node open with the base image cached. Use `capacity` for a pool that scales to zero. |
| agents.sandboxWarming.nodeSelector | object | `{}` |  |
| agents.sandboxWarming.podAnnotations | object | `{}` | Applied to the `capacity` placeholder. kora sets no node autoscaler annotations. Set your autoscaler's here to keep a held node from being scaled away. |
| agents.sandboxWarming.podLabels | object | `{}` | Applied to the `capacity` placeholder. kora's own selector labels win on a collision. |
| agents.sandboxWarming.priority | int | `-10` | The placeholder's PriorityClass value. Stays below real pods at 0, or it competes with the sandbox it exists for instead of yielding to it. |
| agents.sandboxWarming.replicas | int | `1` | `capacity` mode. Nodes held warm. Above one, placeholders repel each other by hostname so they land on separate nodes; set `affinity` with your own podAntiAffinity to replace that. |
| agents.sandboxWarming.resources | object | `{}` | Capacity each placeholder reserves, and the size a node is fitted to. Empty reserves one default sandbox pod: `agents.environments.defaultSize`, 1Gi of scratch disk and `operator.injection.sandboxSidecars`. A value here replaces that and must cover a sandbox pod's total requests. |
| agents.sandboxWarming.tolerations | list | `[]` |  |
| agents.sandboxWarming.topologySpreadConstraints | list | `[]` |  |
| agents.scheduling.coldAfterSecs | int | `1800` | Seconds after an agent's last run ended before kora-agents deletes its pods, when it has no pending, starting, active or idle run. A cold agent's next run binds a pool pod. 0 keeps every agent at `minReplicas`. |
| agents.scheduling.drainGracePeriodSecs | int | `3600` | Seconds a terminating session-manager pod waits for its runs to end before it is stopped. |
| agents.scheduling.maxReplicas | int | `10` | Session-manager pods each agent runs at most. kora-agents never adds pods past it or the agent's total of concurrent runs. |
| agents.scheduling.minReplicas | int | `1` | Session-manager pods each warm agent runs at least. An agent cold for `coldAfterSecs` runs none. A roll first binds one pod on the pool's new template. kora-agents binds pods above it as runs need them and removes empty ones. |
| agents.scheduling.placementWatermark | float | `0.7` | Fraction of a session-manager pod's memory limit its working set must stay below for the pod to take a run. |
| agents.scheduling.pollIntervalSecs | int | `1` | Seconds between polls for pending runs, and before a run with no free pod is tried again. |
| agents.scheduling.pressureLimit | float | `0.9` | Fraction of the memory limit at which the session-manager kills its most recently started run. Above placementWatermark. |
| agents.scheduling.provisionBudgetSecs | int | `600` | Seconds a run may wait for its agent to finish provisioning before it fails. |
| agents.scheduling.scalerConcurrency | int | `4` | Agents one kora-agents replica's scaler checks at once. Each check may hold a Postgres connection from the pool of 25, beside workerConcurrency and agents.grading.concurrency. agents.configOverrides sets the pool: `{internal/platform/storage: {postgres: {maxConnections: N}}}`. |
| agents.scheduling.startBudgetSecs | int | `180` | Seconds a run may stay pending with no agent pod Ready or coming up before it fails. A run waiting for a pod that is not Ready yet, for room on a Ready pod or for its agent's total of concurrent runs does not fail. |
| agents.scheduling.startingRunAllowance.claudeCode | string | `"220Mi"` | Memory a Claude Code run is assumed to take between its start and the next memory reading. |
| agents.scheduling.startingRunAllowance.codex | string | `"60Mi"` | The same for a Codex run. |
| agents.scheduling.startingRunAllowance.openCode | string | `"440Mi"` | The same for an OpenCode run. |
| agents.scheduling.startingRunWindowSecs | int | `30` | Seconds after its pod assignment that a live run still counts at the starting allowance, because its memory grows after it leaves starting. |
| agents.scheduling.warmAfterSecs | int | `300` | Seconds after an agent's last run ended before its idle session-manager pods shrink to `agents.workloads.sessionManager.warm`. A run grows the pod back before it starts. 0 keeps every pod at full size and grows any warm pod back. In-place pod resize is on by default from Kubernetes 1.33 and GA in 1.35. |
| agents.scheduling.workerConcurrency | int | `16` | Runs one kora-agents replica starts at once. |
| agents.serviceAccount.annotations | object | `{}` |  |
| agents.silenceTimeoutSecs | int | `900` | Seconds an active run may record no events before the reaper fails it as run_stalled. |
| agents.tenantConnectionsConfigMapName | string | `"kora-tenant-connections"` |  |
| agents.tenantsConfigMap | string | `"kora-tenants"` | Operator-owned tenant registry ConfigMap; the service reads each tenant's authoring switch from it. |
| agents.tolerations | list | `[]` |  |
| agents.topologySpreadConstraints | list | `[]` |  |
| agents.wakeReserve.enabled | bool | `true` | Run the wake-reserve DaemonSet on the session-manager nodes. |
| agents.wakeReserve.resources | object | `{"cpu":"225m","memory":"896Mi"}` | Capacity each node holds for a grow. The default is one grow: the session-manager's full requests less its warm requests. Resize it when either changes. |
| agents.workloads.common.podAnnotations | object | `{}` |  |
| agents.workloads.common.podLabels | object | `{}` |  |
| agents.workloads.sandbox.affinity | object | `{}` |  |
| agents.workloads.sandbox.nodeSelector | object | `{}` |  |
| agents.workloads.sandbox.podAnnotations | object | `{}` |  |
| agents.workloads.sandbox.podLabels | object | `{}` |  |
| agents.workloads.sandbox.priorityClassName | string | `""` |  |
| agents.workloads.sandbox.tolerations | list | `[]` |  |
| agents.workloads.sandbox.topologySpreadConstraints | list | `[]` |  |
| agents.workloads.sessionManager.affinity | object | `{}` |  |
| agents.workloads.sessionManager.cpu | string | `"250m"` | CPU request of the session-manager container. The limit stays at 2 CPU, so a value above 2 fails kora-agents' startup. Nodes fill on requests, not use: lowering it fits more agents per node. |
| agents.workloads.sessionManager.memory | string | `"1Gi"` | Memory request and limit of the session-manager container. |
| agents.workloads.sessionManager.nodeSelector | object | `{}` |  |
| agents.workloads.sessionManager.podAnnotations | object | `{}` |  |
| agents.workloads.sessionManager.podLabels | object | `{}` |  |
| agents.workloads.sessionManager.priorityClassName | string | `""` |  |
| agents.workloads.sessionManager.tolerations | list | `[]` |  |
| agents.workloads.sessionManager.topologySpreadConstraints | list | `[]` |  |
| agents.workloads.sessionManager.warm.cpu | string | `"25m"` | CPU request of a warm session-manager. At most `cpu`. |
| agents.workloads.sessionManager.warm.memory | string | `"128Mi"` | Memory request of a warm session-manager. Below `memory`. |
| agents.workspace.accessModes[0] | string | `"ReadWriteOnce"` |  |
| agents.workspace.size | string | `"10Gi"` |  |
| agents.workspace.storageClassName | string | `""` |  |
| config.db.host | string | `""` |  |
| config.db.name | string | `"kora"` |  |
| config.db.port | int | `5432` |  |
| config.db.user | string | `"kora"` |  |
| config.platformSecretName | string | `"kora-secrets"` |  |
| config.redis.host | string | `""` |  |
| config.redis.port | int | `6379` |  |
| config.redis.tls.caSecret | string | `""` | Secret in the system namespace holding the CA bundle under key ca.crt. Empty trusts the system roots. |
| config.redis.tls.enabled | bool | `true` | Connect to Redis over TLS 1.2 or later. Set false for a Redis that serves plaintext. |
| config.redis.tls.serverName | string | `""` | Name checked against the Redis certificate. Empty uses config.redis.host. |
| egressGateway.adminPort | int | `8086` |  |
| egressGateway.affinity | object | `{}` |  |
| egressGateway.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| egressGateway.connectPort | int | `8085` |  |
| egressGateway.connectionSecretName | string | `"kora-tenant-connection-secrets"` |  |
| egressGateway.extraEnv | list | `[]` |  |
| egressGateway.extraVolumeMounts | list | `[]` |  |
| egressGateway.extraVolumes | list | `[]` |  |
| egressGateway.image.digest | string | `""` |  |
| egressGateway.image.pullPolicy | string | `""` |  |
| egressGateway.image.registry | string | `""` |  |
| egressGateway.image.repository | string | `"kora-egress-gateway"` |  |
| egressGateway.image.tag | string | `""` |  |
| egressGateway.nodeSelector | object | `{}` |  |
| egressGateway.podAnnotations | object | `{}` |  |
| egressGateway.podLabels | object | `{}` |  |
| egressGateway.priorityClassName | string | `""` |  |
| egressGateway.replicas | int | `1` |  |
| egressGateway.resources.limits.cpu | string | `"500m"` |  |
| egressGateway.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| egressGateway.resources.requests.cpu | string | `"100m"` |  |
| egressGateway.resources.requests.memory | string | `"64Mi"` |  |
| egressGateway.serviceAccount.annotations | object | `{}` |  |
| egressGateway.tenantCASecretName | string | `"kora-tenant-cas"` |  |
| egressGateway.tenantConnectionsConfigMapName | string | `"kora-tenant-connections"` |  |
| egressGateway.tolerations | list | `[]` |  |
| egressGateway.topologySpreadConstraints | list | `[]` |  |
| egressGateway.transparentEgress.enabled | bool | `true` |  |
| egressGateway.upstreamPorts | list | `[]` |  |
| frontend.affinity | object | `{}` |  |
| frontend.config.inferenceGatewayUrl | string | `""` |  |
| frontend.config.koraAgentsUrl | string | `""` |  |
| frontend.config.koraApiUrl | string | `""` |  |
| frontend.config.koraEventsUrl | string | `""` |  |
| frontend.config.koraTriggersUrl | string | `""` |  |
| frontend.config.nextPublicAppUrl | string | `""` |  |
| frontend.config.policyGatewayUrl | string | `""` |  |
| frontend.config.policyServiceUrl | string | `""` |  |
| frontend.config.skillsServiceUrl | string | `""` |  |
| frontend.config.toolGatewayUrl | string | `""` |  |
| frontend.existingSecret | string | `"kora-frontend-secrets"` |  |
| frontend.extraEnv | list | `[]` |  |
| frontend.extraVolumeMounts | list | `[]` |  |
| frontend.extraVolumes | list | `[]` |  |
| frontend.image.digest | string | `""` |  |
| frontend.image.pullPolicy | string | `""` |  |
| frontend.image.registry | string | `""` |  |
| frontend.image.repository | string | `"kora-frontend"` |  |
| frontend.image.tag | string | `""` |  |
| frontend.ingress.annotations | object | `{}` |  |
| frontend.ingress.className | string | `""` |  |
| frontend.ingress.enabled | bool | `false` |  |
| frontend.ingress.hosts | list | `[]` |  |
| frontend.ingress.tls | list | `[]` |  |
| frontend.nodeOptions | string | `"--max-semi-space-size=16"` | NODE_OPTIONS for the frontend server. A larger young generation cuts the garbage collection each page render pays for. Empty sets none. A NODE_OPTIONS in extraEnv replaces it. |
| frontend.nodeSelector | object | `{}` |  |
| frontend.podAnnotations | object | `{}` |  |
| frontend.podLabels | object | `{}` |  |
| frontend.priorityClassName | string | `""` |  |
| frontend.replicas | int | `1` |  |
| frontend.resources.limits.cpu | string | `"500m"` |  |
| frontend.resources.limits.memory | string | `"512Mi"` |  |
| frontend.resources.requests.cpu | string | `"100m"` |  |
| frontend.resources.requests.memory | string | `"256Mi"` |  |
| frontend.serviceAccount.annotations | object | `{}` |  |
| frontend.tolerations | list | `[]` |  |
| frontend.topologySpreadConstraints | list | `[]` |  |
| frontendHost | string | `""` |  |
| gateway.byo.namespace | string | `""` |  |
| gateway.byo.selector.app | string | `"istio-ingressgateway"` |  |
| gateway.create | bool | `true` |  |
| gateway.ingress.annotations | object | `{}` |  |
| gateway.ingress.className | string | `""` |  |
| gateway.ingress.enabled | bool | `false` |  |
| gateway.ingress.hosts | list | `[]` |  |
| gateway.ingress.tls | list | `[]` |  |
| gateway.name | string | `"kora-gateway"` |  |
| gateway.ports.http | int | `80` |  |
| gateway.ports.https | int | `443` |  |
| gateway.tls.credentialName | string | `"kora-gateway-tls"` |  |
| gateway.tls.enabled | bool | `false` |  |
| global.affinity | object | `{}` |  |
| global.imagePullPolicy | string | `"IfNotPresent"` |  |
| global.imagePullSecrets | list | `[]` |  |
| global.imageRegistry | string | `"ghcr.io/runkora"` |  |
| global.imageTag | string | `""` |  |
| global.logFormat | string | `"json"` |  |
| global.metrics.exporter | string | `"otlp"` | The metric exporters, rendered to each workload's OTEL_METRICS_EXPORTER: otlp, prometheus, console, none, or a comma-separated list such as prometheus,otlp. Names are case-insensitive. A service logs and ignores a name it does not support. otlp pushes to global.observability.otlpEndpoint. prometheus serves /metrics on global.metrics.port. The metrics port, the ServiceMonitors and the scrape NetworkPolicy render only when the list names prometheus. A workload's extraEnv may not set OTEL_METRICS_EXPORTER. |
| global.metrics.port | int | `9464` |  |
| global.metrics.scraperNamespace | string | `""` |  |
| global.metrics.serviceMonitor.additionalLabels | object | `{}` |  |
| global.metrics.serviceMonitor.enabled | bool | `false` |  |
| global.metrics.serviceMonitor.interval | string | `"30s"` |  |
| global.nodeSelector | object | `{}` |  |
| global.observability.collectorNamespace | string | `""` |  |
| global.observability.otlpEndpoint | string | `""` |  |
| global.observability.samplingRate | string | `""` |  |
| global.observability.traceUrlTemplate | string | `""` |  |
| global.postgres.captureQueryText | bool | `false` |  |
| global.postgres.sslMode | string | `"require"` |  |
| global.priorityClassName | string | `""` |  |
| global.systemNamespace | string | `""` |  |
| global.tolerations | list | `[]` |  |
| global.topologySpreadConstraints | list | `[]` |  |
| global.trustDomain | string | `""` |  |
| identity.affinity | object | `{}` |  |
| identity.clientSecretsSecret | string | `"kora-tenant-oidc-secrets"` |  |
| identity.config.accessTokenTtlMinutes | int | `15` |  |
| identity.config.integrationLinksCallbackURL | string | `""` | The console route an outside system redirects to after an account link sign-in. Empty builds it from the console's public URL: `frontend.config.nextPublicAppUrl` when set, `https://<frontendHost>` when not. Register the same URL in the GitHub App and the Slack app. |
| identity.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| identity.extraEnv | list | `[]` |  |
| identity.extraVolumeMounts | list | `[]` |  |
| identity.extraVolumes | list | `[]` |  |
| identity.hostAliases | list | `[]` |  |
| identity.image.digest | string | `""` |  |
| identity.image.pullPolicy | string | `""` |  |
| identity.image.registry | string | `""` |  |
| identity.image.repository | string | `"kora-identity"` |  |
| identity.image.tag | string | `""` |  |
| identity.integrationSecretsSecret | string | `"kora-integration-secrets"` | Operator-owned Secret with each integration's sign-in client secret and bot token (the Slack bot token, the Plane workspace API token, the GitLab service account token or the Atlassian service account key). |
| identity.integrationsConfigMap | string | `"kora-integrations"` | Operator-owned integration registry ConfigMap; identity reads each integration's sign-in client from it. |
| identity.nodeSelector | object | `{}` |  |
| identity.oauthClientsConfigMap | string | `"kora-tenant-oauth-clients"` |  |
| identity.podAnnotations | object | `{}` |  |
| identity.podLabels | object | `{}` |  |
| identity.priorityClassName | string | `""` |  |
| identity.replicas | int | `1` |  |
| identity.resources.limits.cpu | string | `"500m"` |  |
| identity.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| identity.resources.requests.cpu | string | `"100m"` |  |
| identity.resources.requests.memory | string | `"128Mi"` |  |
| identity.serviceAccount.annotations | object | `{}` |  |
| identity.tenantsConfigMap | string | `"kora-tenants"` |  |
| identity.tolerations | list | `[]` |  |
| identity.topologySpreadConstraints | list | `[]` |  |
| identityProxy.image.digest | string | `""` |  |
| identityProxy.image.pullPolicy | string | `""` |  |
| identityProxy.image.registry | string | `""` |  |
| identityProxy.image.repository | string | `"kora-identity-proxy"` |  |
| identityProxy.image.tag | string | `""` |  |
| identityProxy.resources.limits.cpu | string | `"200m"` |  |
| identityProxy.resources.limits.memory | string | `"64Mi"` | The operator sets the identity-proxy sidecar's GOMEMLIMIT to 90% of this limit on agent pods. Sandbox pods take the limit, and so GOMEMLIMIT, from `operator.injection.sandboxSidecars.identityProxy`. |
| identityProxy.resources.requests.cpu | string | `"50m"` |  |
| identityProxy.resources.requests.memory | string | `"32Mi"` |  |
| inferenceGateway.affinity | object | `{}` |  |
| inferenceGateway.bufferedTimeoutSecs | int | `300` | Most seconds a buffered upstream call may take when it reads no upstream stream. Buffered calls that read a stream use the 2 minute first-event and 90 second idle deadlines instead. Zero or less uses 300. A timed-out call fails over to the next target without retrying the same one. |
| inferenceGateway.catalog.apiAuthoring | bool | `true` | Allow virtual model writes through the API, dashboard and MCP. With false, virtual models come only from VirtualModel resources. |
| inferenceGateway.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| inferenceGateway.extraEnv | list | `[]` |  |
| inferenceGateway.extraVolumeMounts | list | `[]` |  |
| inferenceGateway.extraVolumes | list | `[]` |  |
| inferenceGateway.image.digest | string | `""` |  |
| inferenceGateway.image.pullPolicy | string | `""` |  |
| inferenceGateway.image.registry | string | `""` |  |
| inferenceGateway.image.repository | string | `"kora-inference-gateway"` |  |
| inferenceGateway.image.tag | string | `""` |  |
| inferenceGateway.maxDecisionTimeoutSecs | int | `60` | Most seconds a POST /v1/systemone caller may give each upstream attempt with the X-Kora-Decision-Timeout header. Callers that do not set it get 15, and a value below 15 acts as 15. |
| inferenceGateway.nodeSelector | object | `{}` |  |
| inferenceGateway.podAnnotations | object | `{}` |  |
| inferenceGateway.podDisruptionBudget.enabled | bool | `true` |  |
| inferenceGateway.podDisruptionBudget.minAvailable | int | `1` |  |
| inferenceGateway.podLabels | object | `{}` |  |
| inferenceGateway.priorityClassName | string | `""` |  |
| inferenceGateway.replicas | int | `1` |  |
| inferenceGateway.resources.limits.cpu | string | `"500m"` |  |
| inferenceGateway.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| inferenceGateway.resources.requests.cpu | string | `"100m"` |  |
| inferenceGateway.resources.requests.memory | string | `"128Mi"` |  |
| inferenceGateway.serviceAccount.annotations | object | `{}` |  |
| inferenceGateway.shutdownTimeoutSecs | int | `120` | Seconds the gateway keeps serving in-flight streams after SIGTERM. The pod's terminationGracePeriodSeconds and the Istio sidecar's terminationDrainDuration are derived from it. |
| inferenceGateway.tolerations | list | `[]` |  |
| inferenceGateway.topologySpreadConstraints | list | `[]` |  |
| ingressGateway.autoscaling.enabled | bool | `false` |  |
| ingressGateway.containerSecurityContext.allowPrivilegeEscalation | bool | `false` |  |
| ingressGateway.containerSecurityContext.capabilities.drop[0] | string | `"ALL"` |  |
| ingressGateway.containerSecurityContext.readOnlyRootFilesystem | bool | `true` |  |
| ingressGateway.env.PILOT_CERT_PROVIDER | string | `"spire"` |  |
| ingressGateway.env.SPIFFE_ENDPOINT_SOCKET | string | `"unix:///run/secrets/workload-spiffe-uds/socket"` |  |
| ingressGateway.labels."spiffe.io/component" | string | `"ingress-gateway"` |  |
| ingressGateway.labels.app | string | `"kora-gateway"` |  |
| ingressGateway.labels.istio | string | `"kora-gateway"` |  |
| ingressGateway.name | string | `"kora-gateway"` |  |
| ingressGateway.podAnnotations."inject.istio.io/templates" | string | `"gateway"` |  |
| ingressGateway.podAnnotations."sidecar.istio.io/inject" | string | `"true"` |  |
| ingressGateway.securityContext.runAsNonRoot | bool | `true` |  |
| ingressGateway.securityContext.seccompProfile.type | string | `"RuntimeDefault"` |  |
| ingressGateway.service.type | string | `"LoadBalancer"` |  |
| ingressGateway.volumeMounts[0].mountPath | string | `"/run/secrets/workload-spiffe-uds"` |  |
| ingressGateway.volumeMounts[0].name | string | `"workload-socket"` |  |
| ingressGateway.volumeMounts[0].readOnly | bool | `true` |  |
| ingressGateway.volumes[0].csi.driver | string | `"csi.spiffe.io"` |  |
| ingressGateway.volumes[0].csi.readOnly | bool | `true` |  |
| ingressGateway.volumes[0].name | string | `"workload-socket"` |  |
| integrations.allowInNamespaceProviderEndpoints | bool | `false` | Lets an Integration name a Service of its own namespace as its API or sign-in endpoint (`spec.endpoints.api`, `oauthAuthorize`, `oauthToken`). For development and test clusters only, where a stand-in provider runs in the tenant namespace. With it on, the platform sends the integration's credentials to that Service. |
| istio.namespace | string | `"istio-system"` |  |
| istio.outboundTrafficPolicy | string | `"ALLOW_ANY"` |  |
| istio.revision | string | `""` |  |
| koraEvents.affinity | object | `{}` |  |
| koraEvents.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| koraEvents.extraEnv | list | `[]` |  |
| koraEvents.extraVolumeMounts | list | `[]` |  |
| koraEvents.extraVolumes | list | `[]` |  |
| koraEvents.image.digest | string | `""` |  |
| koraEvents.image.pullPolicy | string | `""` |  |
| koraEvents.image.registry | string | `""` |  |
| koraEvents.image.repository | string | `"kora-events"` |  |
| koraEvents.image.tag | string | `""` |  |
| koraEvents.nodeSelector | object | `{}` |  |
| koraEvents.podAnnotations | object | `{}` |  |
| koraEvents.podLabels | object | `{}` |  |
| koraEvents.priorityClassName | string | `""` |  |
| koraEvents.replicas | int | `2` |  |
| koraEvents.resources.limits.cpu | string | `"500m"` |  |
| koraEvents.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| koraEvents.resources.requests.cpu | string | `"100m"` |  |
| koraEvents.resources.requests.memory | string | `"64Mi"` |  |
| koraEvents.retention.defaultDays | int | `30` | Days events are kept. A tenant's KoraTenant spec.events.retentionDays overrides it. |
| koraEvents.serviceAccount.annotations | object | `{}` |  |
| koraEvents.tenantsConfigMap | string | `"kora-tenants"` | Operator-owned tenant registry ConfigMap; the service reads each tenant's event retention from it. |
| koraEvents.tolerations | list | `[]` |  |
| koraEvents.topologySpreadConstraints | list | `[]` |  |
| koraMcp.affinity | object | `{}` |  |
| koraMcp.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| koraMcp.extraEnv | list | `[]` |  |
| koraMcp.extraVolumeMounts | list | `[]` |  |
| koraMcp.extraVolumes | list | `[]` |  |
| koraMcp.image.digest | string | `""` |  |
| koraMcp.image.pullPolicy | string | `""` |  |
| koraMcp.image.registry | string | `""` |  |
| koraMcp.image.repository | string | `"kora-mcp"` |  |
| koraMcp.image.tag | string | `""` |  |
| koraMcp.nodeSelector | object | `{}` |  |
| koraMcp.podAnnotations | object | `{}` |  |
| koraMcp.podLabels | object | `{}` |  |
| koraMcp.priorityClassName | string | `""` |  |
| koraMcp.register | bool | `true` |  |
| koraMcp.replicas | int | `1` |  |
| koraMcp.resources.limits.cpu | string | `"250m"` |  |
| koraMcp.resources.limits.memory | string | `"128Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| koraMcp.resources.requests.cpu | string | `"50m"` |  |
| koraMcp.resources.requests.memory | string | `"64Mi"` |  |
| koraMcp.serviceAccount.annotations | object | `{}` |  |
| koraMcp.tolerations | list | `[]` |  |
| koraMcp.topologySpreadConstraints | list | `[]` |  |
| migrate.activeDeadlineSeconds | int | `240` |  |
| migrate.affinity | object | `{}` |  |
| migrate.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| migrate.extraEnv | list | `[]` |  |
| migrate.image.digest | string | `""` |  |
| migrate.image.pullPolicy | string | `""` |  |
| migrate.image.registry | string | `""` |  |
| migrate.image.repository | string | `"kora-migrate"` |  |
| migrate.image.tag | string | `""` |  |
| migrate.nodeSelector | object | `{}` |  |
| migrate.podAnnotations | object | `{}` |  |
| migrate.podLabels | object | `{}` |  |
| migrate.priorityClassName | string | `""` |  |
| migrate.resources.limits.cpu | string | `"500m"` |  |
| migrate.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| migrate.resources.requests.cpu | string | `"50m"` |  |
| migrate.resources.requests.memory | string | `"64Mi"` |  |
| migrate.tolerations | list | `[]` |  |
| migrate.topologySpreadConstraints | list | `[]` |  |
| networkPolicy.apiServerCIDRs[0] | string | `"0.0.0.0/0"` |  |
| networkPolicy.enabled | bool | `true` |  |
| networkPolicy.externalServices | list | `[]` |  |
| opaGateway.affinity | object | `{}` |  |
| opaGateway.bundlePolling.maxDelaySeconds | int | `30` | Longest wait in seconds between polls of the gateway bundle. |
| opaGateway.bundlePolling.minDelaySeconds | int | `15` | Shortest wait in seconds between polls of the gateway bundle. |
| opaGateway.image.digest | string | `""` |  |
| opaGateway.image.pullPolicy | string | `""` |  |
| opaGateway.image.registry | string | `"docker.io"` |  |
| opaGateway.image.repository | string | `"openpolicyagent/opa"` |  |
| opaGateway.image.tag | string | `"1.21.0-envoy-static"` |  |
| opaGateway.nodeSelector | object | `{}` |  |
| opaGateway.podAnnotations | object | `{}` |  |
| opaGateway.podLabels | object | `{}` |  |
| opaGateway.priorityClassName | string | `""` |  |
| opaGateway.replicas | int | `2` |  |
| opaGateway.resources.limits.cpu | string | `"500m"` |  |
| opaGateway.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. |
| opaGateway.resources.requests.cpu | string | `"100m"` |  |
| opaGateway.resources.requests.memory | string | `"128Mi"` |  |
| opaGateway.tolerations | list | `[]` |  |
| opaGateway.topologySpreadConstraints | list | `[]` |  |
| operator.affinity | object | `{}` |  |
| operator.configOverrides | object | `{}` | Raw config merged last over the operator's rendered config file, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. e.g. {cmd/operator: {operator: {syncPeriodSecs: 120}}} |
| operator.extraEnv | list | `[]` |  |
| operator.image.digest | string | `""` |  |
| operator.image.pullPolicy | string | `""` |  |
| operator.image.registry | string | `""` |  |
| operator.image.repository | string | `"kora-operator"` |  |
| operator.image.tag | string | `""` |  |
| operator.injection.opa.bundlePolling.maxDelaySeconds | int | `60` |  |
| operator.injection.opa.bundlePolling.minDelaySeconds | int | `30` |  |
| operator.injection.opa.logLevel | string | `"info"` |  |
| operator.injection.opa.resources.limits.cpu | string | `"250m"` |  |
| operator.injection.opa.resources.limits.memory | string | `"128Mi"` | The operator sets the OPA sidecar's GOMEMLIMIT to 90% of this limit on agent pods. Sandbox pods take the limit, and so GOMEMLIMIT, from `operator.injection.sandboxSidecars.opa`. |
| operator.injection.opa.resources.requests.cpu | string | `"50m"` |  |
| operator.injection.opa.resources.requests.memory | string | `"64Mi"` |  |
| operator.injection.sandboxSidecars | object | `{"identityProxy":{"cpu":"200m","memory":"64Mi"},"istioProxy":{"cpu":"200m","memory":"128Mi"},"opa":{"cpu":"500m","memory":"128Mi"}}` | Resources of each sidecar on a sandbox pod, set as both requests and limits so the pod reserves what it can use. An environment's size is what the sandbox's own container gets, and these sit on top of it. The operator sets the identity-proxy and OPA sidecars' GOMEMLIMIT to 90% of these memory values. |
| operator.leaderElection | bool | `true` |  |
| operator.nodeSelector | object | `{}` |  |
| operator.podAnnotations | object | `{}` |  |
| operator.podDisruptionBudget.enabled | bool | `true` |  |
| operator.podDisruptionBudget.minAvailable | int | `1` |  |
| operator.podLabels | object | `{}` |  |
| operator.preflight.intervalSeconds | int | `300` |  |
| operator.preflight.supportedIstioMinors[0] | string | `"1.31"` |  |
| operator.preflight.supportedIstioMinors[1] | string | `"1.30"` |  |
| operator.priorityClassName | string | `""` |  |
| operator.replicas | int | `2` |  |
| operator.resources.limits.cpu | string | `"500m"` |  |
| operator.resources.limits.memory | string | `"512Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| operator.resources.requests.cpu | string | `"100m"` |  |
| operator.resources.requests.memory | string | `"128Mi"` |  |
| operator.tenantPodSecurity.audit | string | `"restricted"` |  |
| operator.tenantPodSecurity.enforce | string | `"restricted"` |  |
| operator.tenantPodSecurity.warn | string | `"restricted"` |  |
| operator.tolerations | list | `[]` |  |
| operator.topologySpreadConstraints | list | `[]` |  |
| platform.spiffe.enabled | bool | `true` |  |
| policyService.affinity | object | `{}` |  |
| policyService.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| policyService.extraEnv | list | `[]` |  |
| policyService.extraVolumeMounts | list | `[]` |  |
| policyService.extraVolumes | list | `[]` |  |
| policyService.image.digest | string | `""` |  |
| policyService.image.pullPolicy | string | `""` |  |
| policyService.image.registry | string | `""` |  |
| policyService.image.repository | string | `"kora-policy-service"` |  |
| policyService.image.tag | string | `""` |  |
| policyService.nodeSelector | object | `{}` |  |
| policyService.podAnnotations | object | `{}` |  |
| policyService.podDisruptionBudget | object | `{"enabled":true,"minAvailable":1}` | Keeps one replica serving bundles and checks during a node drain. Rendered only with more than one replica. |
| policyService.podLabels | object | `{}` |  |
| policyService.priorityClassName | string | `""` |  |
| policyService.replicas | int | `2` | Every replica builds its bundles from Postgres (docs/adr/2026-12-09-policy-service-replicas-shared-bundle-state.md). |
| policyService.resources.limits.cpu | string | `"500m"` |  |
| policyService.resources.limits.memory | string | `"128Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| policyService.resources.requests.cpu | string | `"100m"` |  |
| policyService.resources.requests.memory | string | `"64Mi"` |  |
| policyService.serviceAccount.annotations | object | `{}` |  |
| policyService.tenantsConfigMap | string | `"kora-tenants"` | Operator-owned tenant registry ConfigMap; the gateway bundle lists every tenant in it. |
| policyService.tolerations | list | `[]` |  |
| policyService.topologySpreadConstraints | list | `[{"labelSelector":{"matchLabels":{"app":"kora-policy-service"}},"maxSkew":1,"topologyKey":"kubernetes.io/hostname","whenUnsatisfiable":"ScheduleAnyway"}]` | Places the replicas on different nodes when the cluster has room. |
| publicHosts | list | `[]` |  |
| sandboxMount.affinity | object | `{}` |  |
| sandboxMount.configOverrides | object | `{}` | Raw config merged last over the agent's rendered config file, keyed by config module. Keys follow the Go config struct; an unknown key fails startup. e.g. {cmd/sandbox-mount: {node: {resyncSecs: 60}}} |
| sandboxMount.createNamespace | bool | `true` | Create the namespace at the privileged Pod Security level. Set false to use a namespace you manage. |
| sandboxMount.enabled | bool | `false` | Run the node agent and give every new sandbox a local working folder. |
| sandboxMount.image.digest | string | `""` |  |
| sandboxMount.image.pullPolicy | string | `""` |  |
| sandboxMount.image.registry | string | `""` |  |
| sandboxMount.image.repository | string | `"kora-sandbox-mount"` |  |
| sandboxMount.image.tag | string | `""` |  |
| sandboxMount.kubeletDir | string | `"/var/lib/kubelet"` | The kubelet's root directory on the nodes. |
| sandboxMount.namespace | string | `"kora-sandbox-mount"` | Namespace of the node agent. The system namespace's Pod Security level rejects privileged pods. |
| sandboxMount.nodeSelector | object | `{}` | The agent must run on every node that hosts sandboxes or session-manager pods, so global.nodeSelector and global.affinity do not apply to it. |
| sandboxMount.port | int | `20490` | TCP port nfsd listens on, on every node. NFSv4 only, with no rpcbind or mountd port. |
| sandboxMount.priorityClassName | string | `""` | Falls back to global.priorityClassName. |
| sandboxMount.resources.limits.memory | string | `"128Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. |
| sandboxMount.resources.requests.cpu | string | `"20m"` |  |
| sandboxMount.resources.requests.memory | string | `"32Mi"` |  |
| sandboxMount.tolerations | list | `[]` | Added to the tolerations of agents.workloads.sandbox and agents.workloads.sessionManager, which the agent always carries. |
| skillsService.affinity | object | `{}` |  |
| skillsService.configOverrides | object | `{}` |  |
| skillsService.extraEnv | list | `[]` |  |
| skillsService.extraVolumeMounts | list | `[]` |  |
| skillsService.extraVolumes | list | `[]` |  |
| skillsService.image.digest | string | `""` |  |
| skillsService.image.pullPolicy | string | `""` |  |
| skillsService.image.registry | string | `""` |  |
| skillsService.image.repository | string | `"kora-skills-service"` |  |
| skillsService.image.tag | string | `""` |  |
| skillsService.limits.archiveBytes | int | `268435456` | Bytes of skill files one read of a Marketplace commit takes from its tarball. Files past it are read one by one. |
| skillsService.limits.bytesPerFile | int | `131072` | Bytes of one file. |
| skillsService.limits.bytesPerTenant | int | `536870912` | Bytes of skill files the commits of one tenant's Marketplaces hold together. A commit past it is not read, and the commit served before it stays served. |
| skillsService.limits.fallbackReads | int | `500` | Files read one by one after a tarball past archiveBytes. A commit with more left is not read, and the commit served before it stays served. |
| skillsService.limits.filesPerSkill | int | `500` | Supporting files listed for one skill. |
| skillsService.limits.skillMdBytesPerMarketplace | int | `8388608` | Bytes of all SKILL.md files of one Marketplace. |
| skillsService.limits.skillsPerMarketplace | int | `500` | Skills read from one Marketplace. |
| skillsService.nodeSelector | object | `{}` |  |
| skillsService.podAnnotations | object | `{}` |  |
| skillsService.podLabels | object | `{}` |  |
| skillsService.priorityClassName | string | `""` |  |
| skillsService.replicas | int | `2` | Replicas. Above 1 the chart adds a PodDisruptionBudget with minAvailable 1. |
| skillsService.resources.limits.cpu | string | `"500m"` |  |
| skillsService.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| skillsService.resources.requests.cpu | string | `"100m"` |  |
| skillsService.resources.requests.memory | string | `"64Mi"` |  |
| skillsService.runResolutions | int | `2` | Run resolutions one replica serves at once. More wait their turn. Each holds up to a few times skills.runSkillBytes in memory, so raise it only with the memory limit. Zero is no cap. |
| skillsService.serviceAccount.annotations | object | `{}` |  |
| skillsService.tolerations | list | `[]` |  |
| skillsService.topologySpreadConstraints | list | `[]` |  |
| slackMcp | object | `{"affinity":{},"configOverrides":{},"enabled":true,"extraEnv":[],"extraVolumeMounts":[],"extraVolumes":[],"image":{"digest":"","pullPolicy":"","registry":"","repository":"kora-slack-mcp","tag":""},"nodeSelector":{},"podAnnotations":{},"podLabels":{},"priorityClassName":"","replicas":1,"resources":{"limits":{"cpu":"250m","memory":"128Mi"},"requests":{"cpu":"50m","memory":"64Mi"}},"serviceAccount":{"annotations":{}},"tolerations":[],"topologySpreadConstraints":[]}` | The Slack MCP server Slack integrations project their MCP server onto (integrations contract ADR, section 12). The Deployment sets no replicas: the operator runs `replicas` while a Slack Integration uses it and none otherwise. |
| slackMcp.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| slackMcp.replicas | int | `1` | Replicas while a Slack Integration uses the server. Above 1 the chart adds a PodDisruptionBudget with minAvailable 1. |
| slackMcp.resources.limits.memory | string | `"128Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| spire.className | string | `"spire-system-spire"` |  |
| standalone.affinity | object | `{}` |  |
| standalone.capture.binDir | string | `"/opt/cni/bin"` |  |
| standalone.capture.ciliumNamespace | string | `"kube-system"` |  |
| standalone.capture.confDir | string | `"/etc/cni/net.d"` |  |
| standalone.capture.conflist | string | `"05-cilium.conflist"` | Existing CNI provider list to chain. |
| standalone.capture.dnsIP | string | `""` |  |
| standalone.capture.image.digest | string | `""` |  |
| standalone.capture.image.repository | string | `"kora-cni"` |  |
| standalone.capture.image.tag | string | `""` |  |
| standalone.capture.namespace | string | `"kora-cni"` | Privileged installer namespace. Provision any global.imagePullSecrets here. |
| standalone.capture.nodeSelector | object | `{}` |  |
| standalone.capture.resources.limits.memory | string | `"128Mi"` |  |
| standalone.capture.resources.requests.cpu | string | `"20m"` |  |
| standalone.capture.resources.requests.memory | string | `"32Mi"` |  |
| standalone.capture.tolerations | list | `[]` |  |
| standalone.enabled | bool | `false` | Require networkPolicy.enabled=true, gateway.create=false and frontend.ingress.enabled=false. Keep the egress gateway ports at 8085 and 8086 and the triggers.authorizationPolicy values as shipped. For offline Cilium renders pass `--api-versions cilium.io/v2/CiliumNetworkPolicy`. The operator serves metrics on port 9465. In the system namespace provision Secret kora-workload-issuer (ca.crt, ca.key, tls.crt, tls.key) and ConfigMap kora-workload-bundle (bundle.pem). |
| standalone.envoy.concurrency | int | `2` | Worker threads per Envoy process. |
| standalone.envoy.image.digest | string | `"sha256:08acc53db6f4ac46e77e36b203c5254b4a2549869314bb54cf97aab81baa4566"` |  |
| standalone.envoy.image.registry | string | `"docker.io"` |  |
| standalone.envoy.image.repository | string | `"envoyproxy/envoy"` |  |
| standalone.envoy.image.tag | string | `"v1.36.4"` |  |
| standalone.envoy.resources.limits.memory | string | `"256Mi"` |  |
| standalone.envoy.resources.requests.cpu | string | `"10m"` |  |
| standalone.envoy.resources.requests.memory | string | `"48Mi"` |  |
| standalone.identity.image.digest | string | `""` |  |
| standalone.identity.image.repository | string | `"kora-workload-identity"` |  |
| standalone.identity.image.tag | string | `""` |  |
| standalone.identity.replicas | int | `2` | Issuer replicas. Two or more enable a disruption budget. |
| standalone.identity.resources.limits.memory | string | `"256Mi"` |  |
| standalone.identity.resources.requests.cpu | string | `"25m"` |  |
| standalone.identity.resources.requests.memory | string | `"64Mi"` |  |
| standalone.nodeSelector | object | `{}` |  |
| standalone.priorityClassName | string | `""` |  |
| standalone.renderer.image.digest | string | `""` |  |
| standalone.renderer.image.repository | string | `"kora-envoy-config"` |  |
| standalone.renderer.image.tag | string | `""` |  |
| standalone.tolerations | list | `[]` |  |
| standalone.topologySpreadConstraints | list | `[]` |  |
| theme.document | string | `""` | The full theme.yaml as one string, passed with `--set-file theme.document=theme.yaml` or Argo CD `fileParameters`. Slot URLs must be https and a font host must send Access-Control-Allow-Origin. The chart also reads productName for the backend and fails the render if it is outside the Hades product-name bounds. |
| toolGateway.affinity | object | `{}` |  |
| toolGateway.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| toolGateway.extraEnv | list | `[]` |  |
| toolGateway.extraVolumeMounts | list | `[]` |  |
| toolGateway.extraVolumes | list | `[]` |  |
| toolGateway.httpPort | int | `8096` |  |
| toolGateway.image.digest | string | `""` |  |
| toolGateway.image.pullPolicy | string | `""` |  |
| toolGateway.image.registry | string | `""` |  |
| toolGateway.image.repository | string | `"kora-tool-gateway"` |  |
| toolGateway.image.tag | string | `""` |  |
| toolGateway.mcpServerSecretsName | string | `"kora-mcp-server-secrets"` |  |
| toolGateway.mcpServersConfigMapName | string | `"kora-mcp-servers"` |  |
| toolGateway.nodeSelector | object | `{}` |  |
| toolGateway.podAnnotations | object | `{}` |  |
| toolGateway.podLabels | object | `{}` |  |
| toolGateway.priorityClassName | string | `""` |  |
| toolGateway.proxyReplicas | int | `1` |  |
| toolGateway.resources.limits.cpu | string | `"250m"` |  |
| toolGateway.resources.limits.memory | string | `"128Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| toolGateway.resources.requests.cpu | string | `"50m"` |  |
| toolGateway.resources.requests.memory | string | `"64Mi"` |  |
| toolGateway.serviceAccount.annotations | object | `{}` |  |
| toolGateway.tolerations | list | `[]` |  |
| toolGateway.topologySpreadConstraints | list | `[]` |  |
| triggers.affinity | object | `{}` |  |
| triggers.authorizationPolicy.enabled | bool | `true` |  |
| triggers.authorizationPolicy.meshPrincipals | list | `[]` |  |
| triggers.authorizationPolicy.metricsScraperIPBlocks | list | `[]` |  |
| triggers.authorizationPolicy.metricsScraperPrincipals | list | `[]` | Mesh identities (ns/<namespace>/sa/<serviceaccount>) allowed to reach ONLY the metrics port (global.metrics.port). Separate from meshPrincipals: a scraper needs no triggers-management authority, so it is scoped by port rather than added to the broad caller list above. Empty by default: nothing is allowed through until an operator names their scraper's identity. See docs/adr/2026-10-06-prometheus-metrics-endpoints.md, Decision. |
| triggers.authorizationPolicy.systemPrincipals[0] | string | `"frontend"` |  |
| triggers.authorizationPolicy.systemPrincipals[1] | string | `"kora-mcp"` |  |
| triggers.authorizationPolicy.systemPrincipals[2] | string | `"ingress-gateway"` |  |
| triggers.configOverrides | object | `{}` | Raw config merged last over the rendered config files, keyed by config module (docs/adr/2026-10-06-rendered-service-config-files.md). Keys follow the Go config structs; an unknown key fails startup. |
| triggers.extraEnv | list | `[]` |  |
| triggers.extraVolumeMounts | list | `[]` |  |
| triggers.extraVolumes | list | `[]` |  |
| triggers.image.digest | string | `""` |  |
| triggers.image.pullPolicy | string | `""` |  |
| triggers.image.registry | string | `""` |  |
| triggers.image.repository | string | `"kora-triggers"` |  |
| triggers.image.tag | string | `""` |  |
| triggers.integrationsConfigMap | string | `"kora-integrations"` | Operator-owned integration registry ConfigMap; the service reads each integration's feedback switch, API URL and connection from it. |
| triggers.nodeSelector | object | `{}` |  |
| triggers.podAnnotations | object | `{}` |  |
| triggers.podLabels | object | `{}` |  |
| triggers.priorityClassName | string | `""` |  |
| triggers.replicas | int | `1` |  |
| triggers.resources.limits.cpu | string | `"500m"` |  |
| triggers.resources.limits.memory | string | `"256Mi"` | The chart sets GOMEMLIMIT to 90% of this limit. A GOMEMLIMIT in extraEnv replaces it. |
| triggers.resources.requests.cpu | string | `"100m"` |  |
| triggers.resources.requests.memory | string | `"64Mi"` |  |
| triggers.serviceAccount.annotations | object | `{}` |  |
| triggers.tenantsConfigMap | string | `"kora-tenants"` | Operator-owned tenant registry ConfigMap; the service reads each tenant's authoring switch from it. |
| triggers.tolerations | list | `[]` |  |
| triggers.topologySpreadConstraints | list | `[]` |  |

