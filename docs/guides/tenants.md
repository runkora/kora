# Tenants

A tenant is runkora's unit of separation. It can be used to represent an organisation, a set of teams or a team. Each tenant comes with its own user, agent and resource separation. This allows for isolated deployments that let federated teams manage their own tenancy. Install operators can manage across tenant boundaries, whilst tenant admins will only be able to control their own tenancy.

You do not have to run more than one. A single tenant is enough when you do not need separation between groups of users or workloads. Run several when you host distinct organisations, or teams that must not reach each other's agents, credentials and data. 

A tenant is isolated on several axes: 

- **Namespace:** the tenant's agents and resources run in their own `kora-tenant-<name>` namespace.
- **Identity:** workloads get SPIFFE identities scoped to the tenant, backed by a per-tenant CA. Humans are governed by tenant-scoped `Principal`s.
- **Network:** a default-deny policy and a per-tenant egress policy bind what the tenant's agents and services can reach.
- **Policy:** grants and roles are scoped to the tenant.
- **Configuration:** a tenant's connections, MCP servers, skill marketplaces, and OAuth clients live in its namespace and apply only to it. 

Users reach their tenant by email domain. When someone signs in, kora routes them to the tenant whose `emailDomains` claim their address, and authenticates them through that tenant's OIDC client.

The following guide assumes kora is already installed. See [Deploying runkora](deployment.md) for the install.

## Configuring a tenant

A tenant is defined using the `KoraTenant` CRD. The kora operator reconciles it, creating the namespace, applying the SPIRE and Istio labels, and publishing the tenant to the identity service.

```yaml
apiVersion: runkora.io/v1alpha1
kind: KoraTenant
metadata:
  name: example
spec:
  displayName: Example Organisation
  active: true

  oidc:
    issuerURL: https://idp.example.com/oauth2/default
    clientID: kora-production
    clientSecretRef:
      name: kora-example-oidc
      namespace: kora-system
    scopes: [openid, profile, email, groups]
    emailDomains: [example.com]
```

To adopt an existing namespace you can set it explicitly: `spec.namespace`. kora derives `kora-tenant-<name>` if you omit this field. The namespace cannot change once the tenant exists. The operator refuses the system namespace and a namespace another tenant already uses, and holds such a tenant at `Degraded`.

Register `https://<frontendHost>/auth/callback` as a redirect URI on the OIDC client, and allow kora's services to reach the issuer from `kora-system`.

A confidential client needs a Secret in the `clientSecretRef` namespace, carrying the client secret under the key `OIDC_CLIENT_SECRET`. Project it through your secret manager, the same as the platform secrets. A public client does not need to set a `clientSecretRef`. For local use you can create a secret directly:

```bash
kubectl create secret generic kora-example-oidc \
  --namespace kora-system \
  --from-literal=OIDC_CLIENT_SECRET='<oidc client secret>'
```

A `KoraTenant` is a declarative resource, applied the way you manage the rest of your cluster. Commit it to your GitOps repository, or `kubectl apply` it for a quick start. To inspect its status:

```bash
kubectl get koratenant example -w
kubectl get namespace kora-tenant-example
```

Deleting the `KoraTenant` leaves its namespace and workloads in place. Set `active: false` to suspend the tenant and keep its resources.

Set `spec.events.retentionDays` to keep the tenant's events for that many days. A tenant that does not set it uses the chart value `koraEvents.retention.defaultDays` (30 by default).

To define the tenant's agents, triggers and roles as resources, or to lock the tenant to them with `apiAuthoring`, see [Declarative resources](declarative-resources.md).

Once the tenant is ready, configure access for its principals with [policy and roles](policy-and-roles.md).

## Limits, placement and scheduling

Three optional blocks on the `KoraTenant` spec set what one tenant may use and where its workloads run. Set them only through the `KoraTenant`. kora has no API or console form for them. A field you leave unset applies no limit and keeps the install-wide value.

```yaml
spec:
  limits:
    agents: 20
    triggers: 100
    roles: 30
    concurrentRuns: 10
    concurrentSandboxes: 10
    sandboxSize:
      cpu: "2"
      memory: 4Gi
      disk: 20Gi
    requestsPerMinute: 600
  placement:
    nodeSelector:
      pool: team-a
    tolerations:
      - key: dedicated
        operator: Equal
        value: team-a
        effect: NoSchedule
    poolSize: 2
    warming:
      enabled: true
  scheduling:
    weight: 2
```

`limits` holds hard ceilings. An action that would pass one is refused with a `403` and the code `LIMIT_EXCEEDED`, and the response names the limit, its value and the current use. `concurrentRuns` is the one limit that never refuses: a run over it waits in the queue (see [Concurrent runs](#concurrent-runs-and-run-claiming)). On the other limits a value of `0` refuses every create, and a `concurrentRuns` of `0` queues every run and never starts one. `requestsPerMinute` is at least `1`, and a request over it returns `429` with the same code. `sandboxSize` bounds one sandbox and applies together with the install-wide maximum, and the smaller value wins.

### Count limits

`agents`, `triggers` and `roles` cap how many of each the tenant holds. kora counts them as follows:

- `agents` counts live agents. A deleted agent frees its place, and drafts do not count.
- `triggers` counts every trigger of the tenant, of any kind. Trigger sources do not count.
- `roles` counts the roles the tenant defines. The reserved roles do not count, and changing a role that exists or renaming a declared one does not add to the count.

The limit applies to creates through the API and to resources declared in git alike. A create that would pass the limit is refused and writes nothing:

```json
{
  "code": "LIMIT_EXCEEDED",
  "message": "the tenant limit of 20 agents is reached",
  "details": { "limit": "agents", "max": 20, "current": 20 }
}
```

The console shows the message. A declared resource over a limit reports the `Invalid` outcome with the same message, and recovers the next time the operator applies it after you raise the limit or free a place. Lowering a limit below the current count removes nothing. It refuses further creates until deletes bring the count under it.

Concurrent creates cannot overshoot a limit. kora serializes them per tenant and limit. A limit that is unset applies no limit, and neither does a registry that cannot be read or has not loaded an entry for the tenant yet.

To see how close a tenant is, read the events. `GET /v1/events?type=tenant.limit.threshold_crossed.v1` lists each time the level of use rose to 50%, 80% or 100%, and the subject `limits/agents`, `limits/triggers`, `limits/roles`, `limits/concurrent_runs` or `limits/concurrent_sandboxes` names the limit. `tenant.limit.exceeded.v1` records a refused create, at most once a minute for each limit. kora reads use about every 15 seconds and records one event for the level it finds. An event can arrive that late, a use that jumps past several levels records one event, and a use that rises and falls between two reads records none. Use that falls records no event and climbs to the level again records it again.

### Usage

`status.usage` on the `KoraTenant` reports the tenant's use of each count limit it sets. Each entry holds `used`, `limit`, `level` and `updatedAt`. `level` is the highest of `0`, `50`, `80` and `100` that `used` has reached of `limit`. A limit of `0` reports level `100` and records no threshold event.

```bash
kubectl get koratenant example -o jsonpath='{.status.usage}' | jq
```

`kora-agents` is the only writer. Every 15 seconds it counts the use of each limit the tenant sets and writes the entry when the value, the limit or the level changes, and at least once a minute otherwise. It counts agents, runs and sandboxes from its own tables and pods, and reads the triggers from `kora-triggers` and the roles from `kora-policy-service`. A limit the tenant does not set has no entry, and an entry goes when the limit is removed from the spec. A tenant that sets no limit has no `usage`. If a count fails, the entry keeps its last value until the next pass.

`requestsPerMinute` and `sandboxSize` have no usage and no threshold events. The inference gateway counts the request rate in one-minute windows in Redis and keeps no total to report, and `sandboxSize` is a size cap with no count. The usage API and the console show both as configured values.

A tenant admin reads the same map with `GET /api/v1/tenant/usage`. The route needs `platform:limits:read`, and `platform-admin` holds it. The response also carries a `configured` object with the `requestsPerMinute` and `sandboxSize` values from the tenant's registry entry. A value the tenant does not set is left out.

```json
{
  "usage": {
    "agents": { "used": 8, "limit": 10, "level": 80, "updatedAt": "2026-12-07T10:15:00Z" }
  },
  "configured": {
    "requestsPerMinute": 600,
    "sandboxSize": { "cpu": "2", "memory": "4Gi" }
  }
}
```

The Limits page in the console shows the usage map with a bar and a level badge for each limit, and lists the configured request rate and sandbox size cap as plain values below it. The page has no form.

The usage map is empty when the tenant sets no limit, `kora-agents` has not written its usage yet, or the tenant is not active. A suspended tenant keeps its last `status.usage`, and the endpoint does not serve it. The status can lag the tables by up to 15 seconds. The refusal of a create is the exact check.

The `kora-agents` ClusterRole holds `patch` on `koratenants/status` for this. `kora-triggers` and `kora-policy-service` serve the counts at `/api/v1/internal/usage/triggers` and `/api/v1/internal/usage/roles`. Only `kora-agents` may call them, the edge does not route them, and each takes the tenant as the `tenant_id` query parameter.

### Request rate limit

`requestsPerMinute` caps the inference requests one tenant sends through the inference gateway in a minute. It counts every model call (chat completions, messages, responses, embeddings and System One), whoever in the tenant sends it. A tenant with no limit set is never counted.

A request over the limit is refused with `429`, the code `LIMIT_EXCEEDED` and a `Retry-After` header in whole seconds, the time left in the current minute. The `details` hold `limit` (`requests_per_minute`) and `max`.

The `/v1/messages` endpoint returns the Anthropic error shape with the type `rate_limit_error`. The refusal comes before the budget check and before any model call, and writes no usage row. A budget refusal is a `403`, and this one is a `429`. The agent runtimes retry a `429` after the `Retry-After` interval.

The gateway counts in one-minute windows shared by every gateway replica. A tenant can send up to twice its limit across a window boundary. A change to the limit reaches the gateway within about a minute.

If Redis is unreachable the gateway allows the request. It logs once when it stops counting and once when it resumes, and the limit is not enforced in between.

`kora_inference_gateway_rate_limited_total` counts refusals across all tenants, and `kora_inference_gateway_rate_limit_unavailable_total` counts the checks allowed without a count. Neither has a tenant label. The gateway log line `request refused by the tenant request rate limit` names the tenant.

### Sandbox limits

`concurrentSandboxes` caps the sandbox pods the tenant has at one time, and `sandboxSize` caps the size of one sandbox.

kora counts the tenant's sandbox pods when a run asks for a sandbox. Finished and terminating pods do not count, and neither do the warming and headroom pods.

- A run that already has its sandbox is never refused for it. A retry of a provision succeeds at the limit.
- Replacing a sandbox with one in another environment needs room for the new pod. kora removes the old pod only after the limit admits the new one. A refusal leaves the run the sandbox it has.
- An agent with no environment attached runs in the built-in default environment. Its size is the install default, lowered to the `sandboxSize` cap.
- Provisions of one tenant take turns. A replace of a live sandbox holds the tenant's turn until the new pod exists, up to a minute, and the tenant's other provisions wait. [Sandboxes](../architecture/sandboxes.md) describes the lock.
- The refusal is `403` with `LIMIT_EXCEEDED`, and no retryable status. The agent reads the message as the tool error. The session-manager neither retries the provision nor marks the sandbox lost.

`sandboxSize` takes a `cpu`, `memory` and `disk` quantity, and a dimension you leave out stays at the install-wide maximum. An environment above a cap is refused when you create or update it, through the API and in git alike. The refusal is `LIMIT_EXCEEDED` and names the dimension. Its `details` hold `limit` (`sandbox_size`), `dimension`, `max_text` and `current_text`, for example `memory`, `4Gi` and `8Gi`.

A declared environment over a cap reports the `Invalid` outcome with that message. An environment saved before you lowered the cap stays as it is, and a run that asks for a sandbox in it is refused at provision with the same error until you edit the environment or raise the cap.

`GET /api/v1/environment-sizes` returns the default and maximum size for the calling tenant. Each maximum dimension is the smaller of the tenant's cap and the install-wide maximum, and the default size is lowered to that maximum. The console size picker reads it.

### Placement and scheduling

`placement` steers the tenant's agent pool pods and sandbox pods with a node selector and tolerations, sets the number of pool pods with `poolSize`, and turns the tenant's sandbox image warmers on or off with `warming.enabled`. `poolSize` is at most `1000`, each toleration needs a `key`, and a node selector holds at most 32 entries. The operator ignores the whole placement when a node selector has an invalid label key or value, or a toleration has an invalid label key, an unknown operator or effect, an `Equal` value that is not a valid label value, an `Exists` operator with a value, or `tolerationSeconds` without `NoExecute`. It reports the reason in the `PlacementValid` condition, and the tenant keeps the install-wide placement for every field, including `poolSize` and `warming`.

Placement layers over the install-wide values in this order: the `agents.workloads` values, then the tenant's `placement`, then [manifest patches](advanced-customisations.md). A tenant `nodeSelector` key replaces the same key from the install and leaves the others. Tenant `tolerations` follow the install's. The tenant placement applies to agent runtime pods. A sandbox pod takes the tenant `nodeSelector` only when the workspace is `ReadWriteMany`. Over `ReadWriteOnce` storage kora pins the sandbox to the node of its agent runtime pod and skips the tenant `nodeSelector`. The tenant `tolerations` apply to sandbox pods in both cases. When the install places the two on different node pools, the workspace must still be `ReadWriteMany`, as in [Configure sandboxes on your cluster](sandbox-nodes.md#move-sandboxes-to-their-own-node-pool).

`poolSize` replaces `agents.pool.size` for the tenant, and `0` keeps no spare pool pods. A tenant with no `placement` renders the same manifests as an install without the field.

`warming.enabled` governs the per-tenant pre-pull DaemonSets of the tenant's warm `SandboxImage` resources. They follow the tenant's `nodeSelector` and tolerations. With `warming.enabled: false` the operator deletes them and the `Warm` condition of each image reports `Disabled`. Capacity warming and the wake reserve stay install-wide Helm values.

kora-agents checks the registry every 30 seconds and re-renders the pool of a tenant whose placement changed. A changed `nodeSelector` or toleration changes the pool pod template hash. The tenant's pool pods roll and its agent runtime pods follow. A changed `poolSize` alone rolls no pod. Running sandbox pods keep the placement they started with. Under `ReadWriteOnce` a placement change reaches existing sandboxes only when their agent runtime pod rolls. Under `ReadWriteMany` new sandboxes take the new placement.

### Concurrent runs and run claiming

`concurrentRuns` caps the runs the tenant has holding a pod at one time. A run holds a pod from `starting` until it ends. An `idle` run counts. A run over the limit is never refused. `StartRun` accepts it, it stays `pending`, and the claimer skips the tenant until a run ends and frees a place. Runs of other tenants are not held back. The per-agent `max_concurrent_runs` keeps its meaning and applies together with the tenant limit.

kora checks the limit twice. The claim counts the tenant's live runs and its claimed runs that are still pending, and takes no more than the room that is left. Placement then counts again under the agent lock and a per-tenant lock, and returns the run to the queue if the tenant is at the limit. Two replicas cannot pass the limit together. The usage reporter records the threshold events for `limits/concurrent_runs` on its next pass.

`scheduling.weight` is the tenant's share of run claims, from `1` to `1000`. A tenant with weight `2` claims twice as often as one with weight `1` while both have runs waiting. The default is `1`. Each tenant has a counter, its virtual time. It rises by one stride for each run the tenant claims, a stride being `1,000,000,000` divided by the tenant's weight, and the claimer takes runs from the tenants with the lowest virtual time first. Shares hold across polls and replicas. A tenant that had no runs waiting starts at the lowest virtual time of the tenants that claim and does not catch up on the time it was idle. Inside a tenant, runs claim in the order they were created. A run that placement returns to the queue gives its stride back, and a claim that a dead replica left is released without a refund.

A claim that placement cannot place keeps its charge when no pod, agent total or tenant limit had room. `agents.scheduling.unplacedChargeCap` is the most strides of kept charge a tenant carries above the virtual clock. The default is `33`. Raise it when twice `agents.scheduling.workerConcurrency` times `agents.replicas` exceeds 33 (with the default 16 worker slots, a second replica does), or when pods take longer than 33 seconds to become Ready. The [claiming ADR](../adr/2026-12-07-weighted-fair-run-claiming.md#unplaced-charge-cap) derives the value and records what was measured.

Each claim ranks every due pending run of every tenant under one lock. Past a few hundred thousand pending runs, several replicas can hold the lock long enough that a claim waits out its 2 second lock timeout, skips the tick and logs it. The measured timings are in [Appendix: Claim Cost](../adr/2026-12-07-weighted-fair-run-claiming.md#appendix-claim-cost).

The stale-run reaper fails an unclaimed pending run after the stale window. A pending unclaimed run of a tenant at its `concurrentRuns` limit is not reaped and stays queued until a place frees. The same holds for one minute after a claimed run of that tenant ends. Runs held by an agent's own `max_concurrent_runs`, runs of a tenant below its limit and runs of a tenant with no limit are reaped on the stale window.

A change reaches the services in about a minute. The tenant's use of each count, run and sandbox limit is reported under `status.usage` on the `KoraTenant` (see [Usage](#usage)). kora records the event `tenant.limit.threshold_crossed.v1` when the level of use rises to 50%, 80% or 100% of a count, run or sandbox limit, and `tenant.limit.exceeded.v1` when a limit refuses an action. See the [events reference](../reference/events.md).

## Sharing an email domain

Each email domain reaches one tenant by default. The operator marks a tenant `Invalid` when it claims a domain that an older tenant already holds.

Several tenants can share a domain when they use the same `issuerURL` and `clientID` and each one sets a `claimBinding`. kora signs a person in to the tenant whose binding matches their ID token.

```yaml
apiVersion: runkora.io/v1alpha1
kind: KoraTenant
metadata:
  name: engineering
spec:
  displayName: Engineering
  oidc:
    issuerURL: https://idp.example.com/oauth2/default
    clientID: kora-production
    scopes: [openid, profile, email, groups]
    emailDomains: [example.com]
    claimBinding:
      claim: groups
      values: [engineering]
---
apiVersion: runkora.io/v1alpha1
kind: KoraTenant
metadata:
  name: sre
spec:
  displayName: SRE
  oidc:
    issuerURL: https://idp.example.com/oauth2/default
    clientID: kora-production
    scopes: [openid, profile, email, groups]
    emailDomains: [example.com]
    claimBinding:
      claim: groups
      values: [sre]
```

kora chooses the tenant in three steps:

1.  It reads the domain from the ID token's `email` claim and keeps the tenants on the same issuer and client that list the domain in `emailDomains`. Without an `email` claim, it keeps only the tenant the person signed in to.
2.  It checks each tenant's binding against the token. A string claim must equal one of `values`, and a list claim such as `groups` must contain one of them.
3.  It signs the person in to the tenant that matches. When several match, it uses the tenant the sign-in asks for if that tenant is among them.

A person who matches no tenant gets a 403. A person who matches several tenants picks one on the sign-in page and switches between them from the dashboard. A switch signs in again with the identity provider and succeeds only when the person still matches the target tenant. It ends the session it replaces.

Choose the tenant for a CLI sign-in with `--tenant-id`. When the account matches several tenants and `--tenant-id` names none of them, the script prints the matches and asks for a re-run with one of them. The API returns this case as a 409 whose `details.tenants` lists each match's `id` and `display_name`.

```bash
./scripts/auth-device.sh --tenant-id sre
```
