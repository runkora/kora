# Declarative resources

In kora, the models, environments, agents, integrations, trigger sources, triggers, Graders, skill bundles and roles a tenant runs can live in a Git repository as Kubernetes resources. The kora operator applies each resource, and the item runs as if you had built it in the console. The console marks declared items as managed in Git and shows no edit controls for them.

The following guide assumes kora is installed and your tenant exists. See [Tenants](tenants.md) to create one. The [kora examples repository](https://github.com/runkora/examples) holds complete repositories for one tenant and for several tenants.

## Lay out the repository

All kinds are `runkora.io/v1alpha1`. Declare `VirtualModel` resources, and roles that hold `platform:` scopes, in the kora system namespace (`kora-system` by default). Declare the other kinds in the tenant's namespace. A platform team usually keeps the system resources in its own repository, and each tenant team keeps a repository for its tenant.

Set the namespace and the `runkora.io/repository` annotation once with Kustomize:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: kora-tenant-example
commonAnnotations:
  runkora.io/repository: github.com/example-org/example-agents
resources:
  - environment.yaml
  - agent.yaml
  - integration.yaml
  - trigger-source.yaml
  - triggers.yaml
  - role.yaml
```

The console shows "Managed by" and the annotation's value on each declared item. The annotation is for display only and grants nothing.

Commit the resources to your GitOps repository, or `kubectl apply` them for a quick start. Apply them in any order. A resource waits until the resources it references are ready.

## Offer a model

A `VirtualModel` is a model every tenant can use, served as `<family>/<name>`. Declare it in the system namespace.

```yaml
apiVersion: runkora.io/v1alpha1
kind: VirtualModel
metadata:
  name: claude-sonnet
  namespace: kora-system
spec:
  family: anthropic
  name: sonnet
  displayName: Claude Sonnet
  strategy: priority
  routes:
    - provider: bedrock:prod
      modelID: us.anthropic.claude-sonnet-5-5
      priority: 1
```

Each route names a provider as `<type>:<InferenceProvider name>`. A provider model can be the route of one virtual model only. See [Register an inference provider](register-inference-provider.md#offer-a-model-to-agents) for strategies and routes.

## Create an environment

An `Environment` gives agents a sandbox image, a size, egress hosts and connectors.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Environment
metadata:
  name: go-build
spec:
  displayName: Go build
  sandboxImage: kora-go
  size: { cpu: "2", memory: 4Gi, disk: 10Gi }
  egressHosts: [proxy.golang.org]
  connectors:
    - connection: github-example-org
      actions: [read]
```

`sandboxImage` and each `connection` name a `SandboxImage` or a `Connection` in the same namespace. The `github-example-org` connection is the one the GitHub `Integration` of that name projects. See [Create an environment](create-an-environment.md) for images and sizes.

## Create an agent

An `Agent` is an agent whose slug is its `metadata.name`.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Agent
metadata:
  name: code-reviewer
spec:
  displayName: Code reviewer
  description: Reviews pull requests for correctness.
  identityMode: autonomous
  model: { family: anthropic, name: sonnet }
  systemPrompt: |
    Review pull requests for correctness.
  environments:
    - name: go-build
      default: true
  connectors:
    - connection: github-example-org
      actions: [read, write]
  mcpTools:
    - server: github-example-org
      tools: [create_review]
  budget: { limitUSD: 50, resetCadence: monthly }
```

- `model`: the family and name of a `VirtualModel`.
- `environments`: the `Environment` resources the agent can use. Mark one as the default.
- `bundles`: up to 50 `SkillBundle` names. The agent keeps a name whose bundle does not exist yet, and reads leave it out until the bundle exists.
- `mcpTools`: the tools the agent can call on each `MCPServer` in the tenant or system namespace, including the MCP server an [`Integration`](integrations.md) projects under its own name.
- `identityMode`: fixed once the agent exists. To change it, delete and recreate the `Agent`.
- `framework`: `claude-code` (default), `codex` or `opencode`.
- `connectivity`: `mode` is `none` (default), `whitelist` or `open`. `hosts` lists the hosts allowed in `whitelist` mode.
- `scopes`: extra scopes on the agent's grant.
- `maxConcurrentRuns`: the agent's concurrent run limit, or the install default when unset.
- `idleTimeoutSecs`: how long a run of the agent stays idle before its session closes, 1 to 86400 seconds. It applies to runs a person or another agent starts, and to a trigger run once a person messages it. It does not apply to a run a trigger starts until a person messages it: that run takes the trigger's `idleTimeoutSecs`, else the install's `agents.idleTimeout.triggerSecs`. Unset takes the install's `agents.idleTimeout.manualSecs` (1200 by default).
- `guardrails`: the loop guard's `repeatedCallWarn`, `repeatedCallPause`, `waitRearmWarn` and `waitRearmPause`. Each pause must be above its warn.
- `budget`: `limitUSD`, `perRunLimitUSD` and `resetCadence` (`weekly` or `monthly`, `monthly` by default).

The `metadata.name` is a DNS-1035 label of at most 52 characters. `delegated`, `autonomous` and `session-manager-pool` are reserved.

The agent's grant comes from its spec. See [Create an agent](create-an-agent.md) for what each setting does.

## Connect a trigger source

A `TriggerSource` is the webhook endpoint an Alertmanager or any other system posts events to. GitHub, Slack, Plane, GitLab and Atlassian sources come from an `Integration`. See [Connect GitHub, Slack, Plane, GitLab and Atlassian](integrations.md). A `TriggerSource` with the provider `github`, `slack`, `plane`, `gitlab` or `atlassian` is refused. Its signing secret comes from a Secret in the same namespace with the label `runkora.io/trigger-source=true`. Keep the value out of Git. Create the Secret with a tool such as External Secrets Operator, and set the label through the tool's template:

```yaml
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: alertmanager-webhook
spec:
  refreshInterval: 1h
  secretStoreRef:
    kind: ClusterSecretStore
    name: aws-secrets-manager
  target:
    name: alertmanager-webhook
    template:
      metadata:
        labels:
          runkora.io/trigger-source: "true"
  data:
    - secretKey: secret
      remoteRef:
        key: example/kora/alertmanager-webhook
---
apiVersion: runkora.io/v1alpha1
kind: TriggerSource
metadata:
  name: alerts
spec:
  provider: alertmanager
  signingSecretRef: { name: alertmanager-webhook, key: secret }
```

Set the sender's webhook URL to the path in `status.webhookPath` on the API host:

```bash
kubectl get triggersources -n kora-tenant-example -o wide
```

For a system with no built-in provider, use `provider: generic`:

```yaml
apiVersion: runkora.io/v1alpha1
kind: TriggerSource
metadata:
  name: tracker
spec:
  provider: generic
  config:
    verification:
      { method: hmac_sha256, header: X-Signature, encoding: hex }
    event_type: { path: event }
    attribution:
      links:
        - label: "#{{ data.number }} {{ data.title }}"
          url: "https://tracker.example.com/projects/{{ data.project_id }}/issues/{{ data.id }}"
      actor: { name: Tracker, kind: system }
      object:
        label: "#{{ data.number }} {{ data.title }}"
        url: "https://tracker.example.com/projects/{{ data.project_id }}/issues/{{ data.id }}"
      verbs:
        issue.created: created
        issue.comment.created: commented on
  signingSecretRef: { name: tracker-webhook, key: secret }
```

`verification.method` is `hmac_sha256`, `standard_webhooks` or `bearer`. `header`, `prefix` and `encoding` apply to `hmac_sha256` only, and `event_type` takes a `header` or a `path`.

The optional `attribution` block sets the links and the event summary a run shows. [Create a trigger](create-a-trigger.md#connect-any-other-system) describes its `links`, `actor`, `object` and `verbs` keys.

Recreating a `TriggerSource`, or changing its `provider`, gives it a new webhook path.

## Create a trigger

A `Trigger` starts runs of an agent on a webhook event, a schedule, a manual fire or a platform event.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Trigger
metadata:
  name: review-on-pr
spec:
  integration: github-example-org
  eventType: pull_request
  match:
    action: [opened, synchronize]
  agent: code-reviewer
  promptTemplate: "Review {{ pull_request.html_url }}"
```

A webhook trigger sets exactly one of `integration` and `source`. `integration` names an `Integration` in the namespace, for GitHub, Slack, Plane, GitLab and Atlassian events. `source` names a `TriggerSource`, such as `source: alerts` with `eventType: alert.firing`.

Set `kind: scheduled` with a `schedule`, `kind: manual` with `manual.inputs`, or `kind: event` with an `eventType` such as `agents.run.failed.v1`, for the other kinds. An event trigger also takes `match`, `matchContains` and `ignoreOwnRuns`. A trigger names one `agent` or a `routing` block of candidate agents. Every agent it starts must be an autonomous `Agent` resource. See [Create a trigger](create-a-trigger.md) for filters, prompts and routing.

## Grade an agent's runs

A `Grader` asks fixed questions about each run of one agent when the run ends. A decision model on the System One API answers them from the run's recorded events.

```yaml
apiVersion: runkora.io/v1alpha1
kind: Grader
metadata:
  name: code-reviewer-review
spec:
  agent: code-reviewer
  description: Checks that a review reports correctness problems.
  model: { family: typesafe, name: jev-1-14 }
  minPassRate: 90%
  appliesWhen: Was the agent asked to review a pull request?
  questions:
    - name: posted-review
      type: boolean
      question: Did the agent post a review through its own tool calls?
      expect: true
    - name: findings
      type: scale
      question: How many correctness problems did the review report?
      levels:
        - { name: no-review, description: No review was posted }
        - { name: none-found, description: No correctness problems }
        - { name: some, description: One or more correctness problems }
      accept: [none-found, some]
      skipOn: [no-review]
```

[Create a Grader](create-a-grader.md) describes the fields, the question types and where to read the grades.

## Bundle skills

A `SkillBundle` groups skills from the tenant's skill marketplaces. `metadata.name` is the bundle's slug.

```yaml
apiVersion: runkora.io/v1alpha1
kind: SkillBundle
metadata:
  name: code-review
spec:
  name: Code review
  description: Skills for reviewing pull requests.
  skills:
    - { marketplace: team-skills, path: skills/review-checklist }
    - { marketplace: team-skills, path: skills/pdf }
```

- `name`: the bundle's display name, up to 100 characters.
- `description`: optional, up to 500 characters.
- `skills`: up to 50 skills in order, each a `SkillMarketplace` name in the namespace and the skill's folder in its repository. A skill can be listed once.

A bundle waits until each marketplace it names exists. A skill the marketplace does not serve is kept and left out of the bundle until the marketplace serves it. See [Register a skill marketplace](register-skill-marketplace.md#bundle-skills) for the bundle API.

## Grant access with a role

A `PolicyRole` grants scopes to every user in the tenant whose identity provider role claim matches `role`.

```yaml
apiVersion: runkora.io/v1alpha1
kind: PolicyRole
metadata:
  name: reviewers
spec:
  role: Reviewers
  description: For maintainers who run the code review agent.
  scopes:
    - agents:runs:code-reviewer:read
    - agents:runs:code-reviewer:write
  budget: { limitUSD: 200, resetCadence: monthly }
```

Use the optional `spec.description` to explain who should receive the role. Settings shows this text alongside the permission groups. It can contain up to 500 characters on one line and has no effect on access.

`budget` gives each holder the limit, or one shared limit with `pooled: true`. A role in a tenant namespace cannot hold `platform:` scopes. Declare such a role in the system namespace and set `spec.tenant` to the tenant's name. See [Policy and roles](policy-and-roles.md) for scopes.

## Lock a tenant

Set `apiAuthoring: Disabled` on the tenant's `KoraTenant` to make the repository the only way to change its agents, environments, trigger sources, triggers and roles:

```yaml
apiVersion: runkora.io/v1alpha1
kind: KoraTenant
metadata:
  name: example
spec:
  # displayName, oidc and the other fields as in the Tenants guide.
  apiAuthoring: Disabled
  budget: { limitUSD: 1000, resetCadence: monthly }
```

With `Disabled`:

- The console, API and MCP server refuse those writes with HTTP 403 and the code `api_authoring_disabled`.
- Items built in the console become read-only.
- Runs, manual fires, grants and PATs stay available.

`budget` sets the tenant's spending limit from the repository.

Virtual models have one switch for the platform. Set the `kora` chart value `inferenceGateway.catalog.apiAuthoring` to `false`.

## Check status

```bash
kubectl get environments,agents.runkora.io,integrations,triggersources,triggers.runkora.io,graders,skillbundles,policyroles -n kora-tenant-example
kubectl describe agents.runkora.io code-reviewer -n kora-tenant-example
```

Each resource reports three conditions. The condition message lists what is missing.

| Condition      | True when                                                                 | Reasons when false                         |
| -------------- | ------------------------------------------------------------------------- | ------------------------------------------ |
| `Accepted`     | The spec is valid, the namespace belongs to a tenant and the name is free | `Invalid`, `UnknownTenant`, `NameConflict` |
| `ResolvedRefs` | Every resource it references exists and is ready                          | `RefNotFound`, `Pending`                   |
| `Ready`        | The item is live with the current spec                                    | `Pending`                                  |

A declared resource references declared resources only. An item built in the console counts as missing, even when its name matches.

## Change and delete resources

| What                                                 | Happens                                                                   |
| ---------------------------------------------------- | ------------------------------------------------------------------------- |
| Edit a resource                                      | The item changes to match.                                                |
| Delete a resource                                    | The item is deleted. A deleted agent keeps its runs, sessions and events. |
| Delete a `TriggerSource` or an `Integration`         | Its triggers stay and stop firing until it is declared again.             |
| Delete a `Grader`                                    | Its grades stay. Views no longer show them.                               |
| Declare a name that a console item holds             | The resource reports `NameConflict`, and the console item stays.          |
| Edit or delete a declared item in the console or API | The API refuses with HTTP 409 and the code `managed_by_resource`.         |

## Who can write these resources

Anyone who can write these kinds in a tenant namespace can define an agent with any scope in that tenant. Anyone who can write a `PolicyRole` in the system namespace can give any tenant's users any scope. Grant write access to these kinds only to the identity your GitOps tool runs as.

## Reference

See the [declarative resources ADR](../adr/2026-10-24-declarative-resources.md) for how the operator projects resources. Examples for the local cluster are in `deploy/local/declarative/`.
