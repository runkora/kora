# Integrations: Contract and Projection

**Status:** Accepted (Amended 2026-12-03, Slack connection adapter non-goal superseded in part 2026-12-05)  
**Date:** 2026-12-01  
**Deciders:** Justin Wilkin  
**Technical Story:** [Integrations PRD](../prd/integrations.md). One declared resource connects a tenant to GitHub or Slack and provides its trigger source, its connection and its MCP server.  
**Superseded in part by:** [Integration Feedback](2026-12-05-integration-feedback.md) (2026-12-05). A Slack integration with a bot token projects a `slack_bot` connection that serves the mint endpoint only. The mint endpoint admits `kora-triggers` beside the tool gateway. The tool gateway keeps the static header path of Decision 9.

---

## Context

kora reaches an outside system through three resource kinds that do not refer to each other:

*   `TriggerSource` is a declared kind (`backend/internal/platform/declarative/v1alpha1/types.go`). The operator projects it into `webhook_sources` in `kora-triggers` and writes `status.webhookPath`.
*   `Connection` is an operator kind (`backend/internal/operator/connection_types.go`). It has no status and no controller of its own. The operator aggregates it into `connections.json` for the egress gateway.
*   `MCPServer` is an operator kind (`backend/internal/operator/mcpserver_types.go`). The operator aggregates it into `servers.json` and the `kora-mcp-server-secrets` Secret for the tool gateway.

`Connection` and `MCPServer` exist only as custom resources with no API or console create path, and the operator deploys no MCP server workload.

The GitHub code is split by subsystem. The webhook adapter is `backend/internal/triggers/adapter_github.go` and the GitHub App connection adapter is `backend/internal/credentials/adapters/githubapp`. Slack has a webhook adapter (`backend/internal/triggers/adapter_slack.go`) and no connection adapter. The adapter types are `github_app`, `kubernetes` and `apikey` (`backend/internal/credentials/models.go`). [Chat Command Triggers](2026-10-20-chat-command-triggers.md) has agents reply through a Slack MCP server that an admin registers with a bot token in a Secret.

The tool gateway has one place that decides the headers a request to an MCP server carries (`UpstreamCredentials` in `backend/internal/toolgateway/credentials.go`). It has two branches: header values read from the mounted Secret, and the caller's bearer for a global server flagged `forward`. It cannot ask the credential broker for a token. Only the egress gateway constructs the GitHub App adapter and mounts the App private key (`backend/cmd/egress-gateway/main.go`). That adapter is built with one GitHub client whose base URL is fixed to `https://api.github.com`.

### Security and Identity

*   An integration grants no access by existing. An agent reaches GitHub through the projected connection only with a `connection:<name>:<category>:<verb>` scope, and calls a tool only with `mcp:<server>:<tool>:use`. Both scope names are the ones a standalone `Connection` and `MCPServer` produce today.
*   Agents hold no credential. The GitHub App private key stays in the egress gateway pod. The tool gateway receives a short-lived installation token for one upstream call and the agent never sees it.
*   The tool gateway can mint only for an MCP server and a connection that the same Integration owns.
*   A person matched to an event gains no access from the match. [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md) covers people.

### Goals

*   One declared `Integration` produces the trigger source, connection and MCP server for one GitHub organization or one Slack workspace.
*   The existing `TriggerSource`, `Connection` and `MCPServer` reconcilers, aggregators, sweeps and scope names turn the projected resources into running configuration.
*   The console lists integrations with the triggers and agents that use each and with one fault and its cause.
*   A GitHub integration gives agents GitHub's tools without a second credential.
*   One integration package holds what kora knows about one outside system.

### Non-Goals

*   An API or console path that creates or edits an integration.
*   Integrations loaded from outside the kora codebase.
*   An integration shared between tenants.
*   Projecting triggers from an integration.
*   Kubernetes and API key connections, custom MCP servers, and Alertmanager and generic webhook sources as integrations.
*   A Slack connection adapter.
*   An MCP server workload per integration.
*   A person's Slack user token on a tool call.
*   Per-tool approval levels.
*   Counters for agent calls or denied calls per integration.

---

## Decision Drivers

*   The reconcilers, aggregators and sweeps that exist are the only code that turns a `TriggerSource`, `Connection` or `MCPServer` into running configuration.
*   Agent grants and policy are keyed by connection name and MCP server name.
*   No new pod holds a long-lived provider credential.
*   An outside system's hosted MCP server decides which credential types it accepts.
*   Owning services hold no Kubernetes access.

---

## Considered Options

### Decision 1: Where Integration Code Lives

*   **Option A (chosen):** `backend/internal/platform/integrations` holds a `Definition` type and the capability interfaces. Each integration is one package under it (`github`, `slack`). The operator, `triggers`, identity and the tool gateway read the definitions.
*   **Option B (rejected):** Each subsystem keeps its own GitHub and Slack code and an integration is only a resource. Adding a system would still mean separate work in each subsystem with nothing that lists what the system provides.
*   **Option C (rejected):** Integrations are plugins loaded at runtime. kora ships every integration, and a plugin boundary would add a loader and a compatibility contract that no requirement needs.

### Decision 2: How an Integration Becomes Running Configuration

*   **Option A (chosen):** The operator reconciles an `Integration` into child `TriggerSource`, `Connection` and `MCPServer` resources with owner references. The existing pipeline takes the children from there.
*   **Option B (rejected):** The operator projects an `Integration` straight into the service tables and aggregated files. Every aggregator, the declared apply path and both sweeps would gain a second input.
*   **Option C (rejected):** A new service owns integrations and the three subsystems call it. Trigger ingest, credential minting and tool calls would each depend on a new service at request time.

### Decision 3: Authoring Surface

*   **Option A (chosen):** An integration is created and changed only as a declared resource, and the console shows integrations read-only.
*   **Option B (rejected):** The console also creates integrations. `Connection` and `MCPServer` have no API create path, and an integration needs Secrets in the tenant namespace. A console path would need a new write API for both kinds and a way to store credentials.
*   **Option C (rejected):** The console generates a manifest for the admin to commit. The page would hold a second copy of the resource schema that drifts from the CRD.

### Decision 4: The MCP Endpoint and Its Credential

*   **Option A (chosen):** The integration's definition gives a default MCP endpoint where the outside system hosts an MCP server that accepts a credential kora can mint. The declared resource can override the endpoint. The tool gateway sends a credential minted from the integration's own connection.
*   **Option B (rejected):** kora deploys an MCP server per integration. The operator would gain a workload to build, ship, scale and patch for each system.
*   **Option C (rejected):** The admin registers an MCP server with a static token in a Secret for every integration. GitHub would need a long-lived token beside the GitHub App, and the App's rotation and repository selection would not apply to tool calls.

*   **Option D (chosen for Slack):** kora runs one MCP server for the outside system in the system namespace. The server holds no credential and calls the outside system with the token the tool gateway sends on each call.

Option A applies to GitHub and Option D to Slack. Slack's hosted MCP server issues user tokens through a per-user OAuth sign-in and accepts only directory-published or internal apps. kora has no Slack connection to mint from.

### Decision 5: Where the MCP Credential Is Minted

*   **Option A (chosen):** The egress gateway exposes an internal mint endpoint and the tool gateway calls it through a typed platform client.
*   **Option B (rejected):** The tool gateway loads the connection registry and the secret resolver and constructs the GitHub App adapter itself. The App private key would be mounted in a second pod.

### Decision 6: Which Service Serves the Console Read

*   **Option A (chosen):** `kora-agents` serves the integration list and detail from an operator-rendered registry file and counts triggers and agents in SQL.
*   **Option B (rejected):** The console composes the list from the trigger source, connection and MCP server reads. Three reads joined by name in the frontend would decide what an integration is, and no backend could answer the question.
*   **Option C (rejected):** `Integration` becomes a declared kind with its own table. The projection would store a copy of data that the registry file and the child rows already hold.

### Decision 7: How a Trigger Refers to an Integration

*   **Option A (chosen):** `Trigger.spec.source` stays a string with its current meaning, and a new optional string field `spec.integration` holds an `Integration` name. Exactly one of the two is set. Existing declared triggers stay valid, and the manifest states the dependency on the integration.
*   **Option B (rejected):** `spec.source` becomes an object with one of `integration` and `triggerSource`. An object-typed `source` breaks every declared `Trigger`, including those on Alertmanager and generic webhook sources.
*   **Option C (rejected):** A trigger puts the projected `TriggerSource` name in `spec.source`. The manifest would not say that the trigger depends on an integration, and the trigger would report a missing source when the integration is at fault.

### Decision 8: Which Endpoints May Name a Service in the Tenant Namespace

*   **Option A (chosen):** The MCP endpoint may name a Service in the integration's namespace. The API and sign-in endpoints may name one only when the install sets a chart value that is off by default.
*   **Option B (rejected):** Every endpoint may name a Service in the namespace. Identity and the egress gateway would send an integration's credentials into a tenant namespace on every install, and both would need a network path there.
*   **Option C (rejected):** No endpoint may name a Service in the namespace. A tenant could not run its own MCP server for an integration, and a test cluster could not stand in for the outside system.

### Decision 9: How the Slack Bot Token Reaches the Slack MCP Server

*   **Option A (chosen):** The projected `MCPServer` carries `auth.headers` with an `Authorization: Bearer` header read from `slack.botTokenRef`. The tool gateway sends it through the static header path of [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md).
*   **Option B (rejected):** The tool gateway mints the bot token from a Slack connection that the server references in `auth.connection`. Slack would need a connection adapter whose mint returns the stored bot token unchanged, the egress gateway would mount the bot token, and every upstream session would add a mint call.

### Decision 10: How the Tool Gateway Admits the Platform Endpoint

*   **Option A (chosen):** The chart renders the Slack MCP server's URL into the operator's config and the tool gateway's config. The tool gateway skips the declared endpoint address check for a server whose endpoint equals that URL exactly.
*   **Option B (rejected):** The MCP server aggregator writes no `integration_namespace` for a server at the platform endpoint. The exemption would rest on the registry file alone, and the tool gateway could not tell the platform endpoint from a hand-declared one.
*   **Option C (rejected):** The address check admits every address in the system namespace. A public host name that resolves to the cluster IP of a system Service would reach that Service with an integration's credential.

---

## Decision

**Chosen Options:** Decision 1 A, Decision 2 A, Decision 3 A, Decision 4 A for GitHub and D for Slack, Decision 5 A, Decision 6 A, Decision 7 A, Decision 8 A, Decision 9 A, Decision 10 A.

### Architecture

```
  repository ──► Argo CD / Flux ──► Kubernetes API
                                          │ watch
                                          ▼
                                       operator
                      Integration reconciler (validates with the
                      integration's Definition, writes status)
                                          │ creates with owner references
          ┌───────────────────────────────┼───────────────────────────────┐
          ▼                               ▼                               ▼
    TriggerSource                    Connection                       MCPServer
          │ declared apply                │ aggregator                    │ aggregator
          ▼                               ▼                               ▼
    kora-triggers                   egress gateway ◄── mint ──── tool gateway
    webhook_sources                 connections.json              servers.json

  operator ──► kora-integrations ConfigMap (integrations.json) ──► kora-agents, identity
```

### 1. Contract Package

`backend/internal/platform/integrations` holds the contract. `backend/internal/platform/integrations/github` and `backend/internal/platform/integrations/slack` each register one `Definition`.

```go
package integrations

// Definition is one integration kora ships. A nil capability means the
// integration does not provide that part.
type Definition struct {
	// Provider is the value of Integration.spec.provider.
	Provider string
	Validator   Validator
	Events      Events
	Credentials Credentials
	Tools       Tools
	Accounts    Accounts
}

// Spec is the part of an Integration resource a Definition reads.
type Spec struct {
	Name        string
	DisplayName string
	GitHub      *GitHubSpec
	Slack       *SlackSpec
	// EmailMatching is accountLinking.emailMatching.
	EmailMatching bool
	Endpoints     Endpoints
	// PlatformMCP is the endpoint of the MCP server kora runs for the
	// provider, from the operator's config, or "" when the install runs none.
	PlatformMCP string
}

// Endpoints are the declared overrides. An empty field means the default.
type Endpoints struct {
	API            string
	OAuthAuthorize string
	OAuthToken     string
	MCP            string
}

// Validator is set on every Definition.
type Validator interface {
	// Validate refuses a spec the integration cannot run with. The error
	// text is shown to the admin.
	Validate(spec Spec) error
	// Account is the outside account's label for the console.
	Account(spec Spec) string
}

// Events is the trigger source an integration projects.
type Events interface {
	// TriggerProvider is the provider the webhook adapter is registered under.
	TriggerProvider() string
	// SigningSecret is the Secret key that verifies deliveries.
	SigningSecret(spec Spec) SecretKeyRef
	// Adapter verifies and reads the provider's deliveries.
	Adapter() EventAdapter
}

// Credentials is the connection an integration projects.
type Credentials interface {
	// Connection returns the adapter type, the adapter config and the
	// Secret key the projected Connection carries.
	Connection(spec Spec) ConnectionSpec
}

// Tools is the MCP server an integration projects.
type Tools interface {
	// DefaultEndpoint is the outside system's hosted MCP server, or ""
	// when the declared resource must give one.
	DefaultEndpoint(spec Spec) string
	// MintsFromConnection reports whether the tool gateway sends a
	// credential minted from the integration's connection.
	MintsFromConnection() bool
	// DefaultCredential is the Secret key the tool gateway sends as
	// Authorization: Bearer to the default endpoint, or nil.
	DefaultCredential(spec Spec) *SecretKeyRef
	// StaticHeaders are the headers with no secret value the tool gateway
	// sends on every call to the projected MCP server, or nil.
	StaticHeaders(spec Spec) []Header
	// Server returns the display name and description of the projected MCP
	// server. spec.DisplayName holds the declared label or the default
	// account label, and an implementation may build on either.
	Server(spec Spec) (displayName, description string)
}

// Register adds a Definition. Each integration package calls it from init.
func Register(d Definition)

// All returns every registered Definition. ByProvider returns one.
func All() []Definition
func ByProvider(provider string) (Definition, bool)
```

`Accounts` is the account linking capability. Its `OAuth` method returns the sign-in endpoints and the API URL after the declared overrides, and the operator writes them to the registry file. Account links define the rest of the capability.

A `Validator` refuses `accountLinking.emailMatching` for an integration whose outside system reports no verified email. The Slack validator requires `slack.botTokenRef` with it.

`EventAdapter` is the webhook adapter contract: `Provider`, `Verify`, `DeliveryID`, `EventType` and `Schema`. The contract package also holds the `Sender` and `SenderRole` types, the optional interfaces `SenderIdentifier`, `ChatAdapter`, `IssuedSecret` and `Handshaker`, and the payload path helpers the adapters read fields with.

*   The GitHub and Slack adapters live in the two integration packages, each with its event summary, its run source links and its tests. The GitHub webhook schema is embedded from `backend/internal/platform/integrations/github/schemas`.
*   `triggers` builds its adapter registry from `integrations.All()` and its own Alertmanager and generic adapters. It keeps the chat catalog, and the interfaces only the generic adapter implements.
*   The event summary and run source link interfaces stay in `triggers`. Their methods return types of the `kora-agents` client, and the contract package cannot import that client: the client's base imports the contract package for the declared endpoint check.

The GitHub App connection adapter stays in `backend/internal/credentials/adapters/githubapp` and is selected by the adapter type that `Credentials.Connection` returns. The adapter depends on the types in `backend/internal/credentials/adapter.go`, and the platform layer cannot import that package.

The capabilities of the first two integrations are:

*   **GitHub:** `Events`, `Credentials`, `Tools` with a default endpoint and a minted credential, and `Accounts`.
*   **Slack:** `Events`, `Tools` served by kora's own Slack MCP server, and `Accounts` with email matching.

### 2. The Integration Resource

`Integration` is `runkora.io/v1alpha1`, namespaced, with a status subresource and the short name `kint`. Its Go types live in `backend/internal/operator/integration_types.go` beside `Connection` and `MCPServer`. The CRD ships in `charts/kora-crds`. `metadata.name` is a DNS-1123 label of at most 52 characters. An integration belongs to the tenant of its namespace.

A GitHub integration:

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: github-example-org
  namespace: kora-tenant-example
spec:
  provider: github
  displayName: example-org
  github:
    appId: "123456"
    installationId: 7890123
    owner: example-org
    privateKeyRef: { name: github-example-org, key: private-key.pem }
    webhookSecretRef: { name: github-example-org, key: webhook-secret }
    permissions:
      contents: write
      pull_requests: write
      issues: write
  accountLinking:
    clientId: Iv1.0123456789abcdef
    clientSecretRef: { name: github-example-org, key: client-secret }
```

A Slack integration:

```yaml
apiVersion: runkora.io/v1alpha1
kind: Integration
metadata:
  name: slack-engineering
  namespace: kora-tenant-example
spec:
  provider: slack
  displayName: Engineering
  slack:
    teamId: T04E8R1LP
    signingSecretRef: { name: slack-engineering, key: signing-secret }
    botTokenRef: { name: slack-engineering, key: bot-token }
  accountLinking:
    clientId: "4012345678.5012345678"
    clientSecretRef: { name: slack-engineering, key: client-secret }
    emailMatching: true
```

The spec fields are:

*   **`provider`:** The immutable value `github` or `slack`. A CEL rule requires the block with the provider's name and refuses the other block.
*   **`displayName`:** The account label the console shows. It defaults to `github.owner` for GitHub. A Slack integration requires it.
*   **`github`:** `appId` (string), `installationId` (integer), `owner`, `privateKeyRef`, `webhookSecretRef` and the optional `permissions` ceiling the connection adapter reads today.
*   **`slack`:** `teamId`, `signingSecretRef` and `botTokenRef`. The bot token is optional unless `accountLinking.emailMatching` is true.
*   **`tools`:** `enabled` (default true) and `auth.headers` in the `MCPServer` shape. Setting `enabled: false` projects no MCP server.
*   **`accountLinking`:** `clientId`, `clientSecretRef` and `emailMatching` (default false). Omitting the block turns account linking off.
*   **`endpoints`:** The overrides in section 9.

Every Secret reference is a `{name, key}` pair in the integration's namespace. Every Secret an `Integration` references carries the label `runkora.io/trigger-source=true`, the label a `TriggerSource` requires today. The operator reads and copies no Secret without the label. A person who can declare an `Integration` and cannot read Secrets cannot send another Secret of the namespace to an endpoint they choose.

The status is:

```yaml
status:
  observedGeneration: 3
  webhookPath: /api/v1/webhooks/0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11
  children:
    triggerSource: github-example-org
    connection: github-example-org
    mcpServer: github-example-org
  conditions:
    - type: Accepted
      status: "True"
      reason: Accepted
    - type: Projected
      status: "True"
      reason: Projected
    - type: Ready
      status: "True"
      reason: Ready
```

A faulty integration also carries `status.fault` with the `kind`, `reason` and `message` of section 4. A working integration has no `status.fault`.

### 3. Projection

A new `IntegrationReconciler` in `backend/internal/operator` reconciles each `Integration`:

1.  It resolves the tenant from the namespace as the declared kinds do. An unknown namespace sets `Accepted=False` with reason `UnknownTenant`.
2.  It looks up the `Definition` for `spec.provider` and calls `Validate`. A refusal sets `Accepted=False` with reason `Invalid` and the error text. The reconciler then stops and leaves the children as they are.
3.  It checks that each referenced Secret exists, carries the `runkora.io/trigger-source=true` label and holds the key. A failed check sets `Projected=False` with reason `SecretNotFound` and the Secret name and key. The reconciler then stops and leaves the children as they are.
4.  It creates or patches the children the definition provides. It deletes an `MCPServer` it owns when the integration no longer projects one.
5.  It reads each child's status and sets `Projected`, `Ready`, `status.children` and `status.webhookPath`.

The children are:

*   **`TriggerSource`:** `provider` from `Events.TriggerProvider`, `signingSecretRef` from `Events.SigningSecret`, `enabled: true`.
*   **`Connection`:** `adapter`, `config`, `secretRef` and `secretKey` from `Credentials.Connection`. For GitHub the adapter is `github_app` and the config carries `app_id`, `installation_id`, `owner` and `permissions`. It carries `api_base_url` when the resource sets `spec.endpoints.api`.
*   **`MCPServer`:** `endpoint` is `spec.endpoints.mcp` or the definition's default, and `displayName` and `description` come from `Tools.Server`. GitHub sets `GitHub <owner>` and "GitHub repositories, issues, pull requests and Actions for `<owner>`." Slack sets `Slack <display name>` and "Slack channels, threads and messages in the `<display name>` workspace." `auth.connection` is the projected connection when `Tools.MintsFromConnection` is true. Otherwise `auth.headers` is `spec.tools.auth.headers` when the resource sets it, and else an `Authorization` header with the prefix `Bearer ` from `Tools.DefaultCredential` when the endpoint is the default. No `MCPServer` is projected when there is no endpoint or `spec.tools.enabled` is false.

Each child:

*   Has the same name and namespace as the `Integration`. The connection name and MCP server name are the names in agent scopes.
*   Carries a controller owner reference to the `Integration`, set with `controllerutil.SetControllerReference`.
*   Carries the labels `app.kubernetes.io/managed-by: kora-operator` and `runkora.io/integration: <name>`.
*   Carries the `Integration`'s `runkora.io/repository` annotation.

The reconciler never adopts a resource. A child name held by a resource with no owner reference to this `Integration` sets `Projected=False` with reason `NameConflict` and the child's kind and name, and `status.children` stops naming that child. The reconciler writes children with `Create` and a merge patch under the `kora-operator` field owner (see `MCPServerReconciler.apply`). It watches the three child kinds through their owner references and the Secrets that carry the `runkora.io/trigger-source=true` label.

The API server can refuse a child. The Connection webhook refuses a `github_app` connection that shares its owner with another connection on the same host. A refused child sets `Projected=False` with reason `ChildNotReady` and the refusal text.

Deleting an `Integration` deletes its children through Kubernetes garbage collection. The declared sweep then removes the `webhook_sources` row, and the aggregators drop the connection and the MCP server on their next pass. Triggers that referred to the integration report `ResolvedRefs=False`.

### 4. Status and Faults

The conditions are:

*   **`Accepted`:** The spec passed the definition's validation in a known tenant. Reasons: `Accepted`, `Invalid`, `UnknownTenant`.
*   **`Projected`:** Every child exists with the current spec. Reasons: `Projected`, `SecretNotFound`, `NameConflict`, `ChildNotReady`.
*   **`Ready`:** `Accepted` and `Projected` are true, the `TriggerSource` is `Ready` and the `MCPServer` phase is `Aggregated`. The `MCPServer` check applies only to an integration that projects one.

`ChildNotReady` carries the child's kind, name and its own condition message. `observedGeneration` follows the generation the conditions describe.

The console shows at most one fault per integration. The first matching rule decides:

1.  **`invalid_manifest`:** `Accepted=False`. The cause is the validation error, and the children still hold the last accepted spec.
2.  **`needs_setup`:** `Projected=False` with reason `SecretNotFound`.
3.  **`out_of_sync`:** `Projected=False` with reason `NameConflict` or `ChildNotReady`.
4.  **`failing`:** The integration projects an MCP server, has been `Ready` for longer than 15 minutes, and no row in `mcp_tools` for that server has a `discovered_at` in the last 15 minutes. The tool gateway reports a server as stale after the same interval (`serverFreshWindow` in `backend/internal/toolgateway/catalog_controller.go`).

The operator computes the first three and writes `kind`, `reason` and `message` to `status.fault` and to the registry entry in section 5. `reason` is a few words for a table cell. `message` is one sentence that states the resource and the cause. `kora-agents` computes `failing` at read time.

### 5. Registry File

The operator aggregates every `Integration` into the key `integrations.json` of the ConfigMap `kora-integrations` in the system namespace, with the component label `integrations`. `kora-agents` and identity mount the ConfigMap and reload it when it changes. An entry has this shape:

```json
{
  "tenant_id": "example",
  "namespace": "kora-tenant-example",
  "name": "github-example-org",
  "uid": "5f0b1d2e-3c4a-4b6d-8e9f-0a1b2c3d4e5f",
  "provider": "github",
  "display_name": "example-org",
  "repository": "github.com/example-org/platform-config",
  "trigger_source": "github-example-org",
  "connection": "github-example-org",
  "mcp_server": "github-example-org",
  "webhook_path": "/api/v1/webhooks/0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11",
  "endpoint_pins": null,
  "ready_since": "2026-12-01T09:30:00Z",
  "fault": null,
  "account_linking": {
    "client_id": "Iv1.0123456789abcdef",
    "email_matching": false,
    "external_account": "example-org",
    "authorize_url": "https://github.com/login/oauth/authorize",
    "token_url": "https://github.com/login/oauth/access_token",
    "api_url": "https://api.github.com"
  }
}
```

A child the integration does not project is an empty string. `endpoint_pins` maps each Service host in `spec.endpoints` to its verified cluster IP (section 9). `account_linking` is null when the spec has no `accountLinking` block, and when the spec is not accepted. The operator copies no secret for a refused spec. `namespace` and `name` form the keys of the integration's values in the `kora-integration-secrets` Secret. The registry holds no secret value. An `Integration` that is being deleted has no entry.

### 6. Read API

`kora-agents` serves two routes under `/api/v1` from a controller in `backend/internal/agents`. Both use `AuthMiddleware` and `ScopeEnforcementMiddleware` as the connection catalog does.

*   `GET /api/v1/integrations` returns `{"integrations": [Integration]}` for the caller's tenant, sorted by name. The list is not paginated.
*   `GET /api/v1/integrations/{name}` returns one `Integration`. An unknown name returns 404 with code `resource_not_found`.

Both need the new scope `platform:integrations:read` (`ResourceType` `platform`, `PathSegments` `["integrations"]`, `Action` `read`). `kora-agents` declares it in `agentScopes()` and binds it in its route scope table for the `GET` prefix `/api/v1/integrations`. The built-in `kora-viewer` role gains the scope, and no write scope exists.

An `Integration` is:

```json
{
  "name": "github-example-org",
  "provider": "github",
  "display_name": "example-org",
  "repository": "github.com/example-org/platform-config",
  "trigger_source": "github-example-org",
  "connection": "github-example-org",
  "mcp_server": "github-example-org",
  "webhook_path": "/api/v1/webhooks/0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11",
  "account_linking": { "enabled": true, "email_matching": false },
  "triggers": 5,
  "agents": 5,
  "fault": {
    "kind": "needs_setup",
    "reason": "Signing secret is missing",
    "message": "Secret github-example-org has no key webhook-secret."
  }
}
```

*   **`triggers`:** The count of rows in `triggers` whose source is the declared `webhook_sources` row with the tenant and the name in `trigger_source`.
*   **`agents`:** The count of live rows in `agent_types` whose `connectors` hold the connection name or whose `mcp_tools` hold a `use` scope on the MCP server, such as `mcp:<mcp_server>:<tool>:use`.
*   **`fault`:** Omitted for an integration with no fault. `kind` is `needs_setup`, `invalid_manifest`, `out_of_sync` or `failing`.

The trigger count is a query-time read of tables that `kora-triggers` owns, and the `failing` check reads `mcp_tools`. [Database Migrations](2026-09-10-database-migrations.md), Decision 3, permits query-time reads across services. The counts of people who have linked an account come from identity and need `identity:users:read`. The console hides the people column for a caller without that scope.

The console marks a connection, an MCP server and a trigger source as part of an integration by matching its name against `connection`, `mcp_server` and `trigger_source` in this response. The three existing reads also carry the owning `Integration`'s name as `integration`, omitted for a standalone resource:

*   A connection catalog entry in `GET /api/v1/connections` reads it from the `connections.json` entry.
*   A server in the tool gateway's `GET /v1/servers` reads it from the `servers.json` entry.
*   A trigger source in `GET /api/v1/trigger-sources` and the `SourcePayload` of the `triggers.source.*` events read it from the `webhook_sources` row.

### 7. Trigger Source Reference

`Trigger.spec` gains the optional string field `integration`:

```yaml
spec:
  kind: webhook
  integration: github-example-org
  eventType: pull_request
  agent: code-reviewer
  promptTemplate: Review pull request {{ pull_request.html_url }}.
```

*   `spec.source` stays a string that holds a `TriggerSource` name in the namespace, and it resolves as it does today.
*   `spec.integration` is an `Integration` name in the namespace. The operator reads that integration's `status.children.triggerSource` and resolves that `TriggerSource` to its `status.id`.
*   A webhook trigger sets exactly one of `spec.source` and `spec.integration`. The CEL rule that requires `source` on a webhook trigger accepts either field, and a second rule refuses both together. `integration` applies to webhook triggers only. A chat command trigger is stored as a webhook trigger on a chat source ([Chat Command Triggers](2026-10-20-chat-command-triggers.md)), and a trigger on a Slack integration sets `kind: webhook` with `spec.integration`.
*   The trigger reports `ResolvedRefs=False` with reason `RefNotFound` until the integration's trigger source is `Ready`. The message states the integration.
*   The operator sends `kora-triggers` the resolved source id under `source/<name>` and a spec whose `source` is the resolved `TriggerSource` name with `integration` cleared. The `/internal/declared/triggers` contract stays as it is.
*   A change to an `Integration` enqueues the triggers in its namespace.

The API and the console keep referring to a source by id. The projected source is an ordinary `webhook_sources` row with `source = 'crd'`.

### 8. MCP Endpoint and Credential

**GitHub.** The GitHub definition's default MCP endpoint is GitHub's hosted server with every toolset, `https://api.githubcopilot.com/mcp/x/all`. Per-tool grants decide which tools an agent may call. The minted credential is a GitHub App installation token, sent as `Authorization: Bearer <token>`.

*   GitHub does not host an MCP server for GitHub Enterprise Server, and GitHub Enterprise Cloud with data residency has its own host. Both set `spec.endpoints.mcp`.
*   The default endpoint applies only to an integration with no `spec.endpoints.api`. An integration that sets `spec.endpoints.api` and no `spec.endpoints.mcp` projects no `MCPServer`. A token minted at a declared API is never sent to GitHub's hosted server.
*   An installation token has no user. Tools that act for a user do not work under it. The integration's tool list is what introspection returns under the installation token.
*   The declared endpoint selects a toolset or read-only mode by path (`/x/{toolset}`, `/readonly`, `/x/{toolset}/readonly`). The GitHub definition returns no static headers, and the projected server carries no `X-MCP-Toolsets` header.

**Slack.** The Slack definition's default MCP endpoint is the Slack MCP server of section 12, and its credential is the bot token. The default applies only to an integration that sets `slack.botTokenRef` and no `spec.endpoints.api`. A declared `spec.endpoints.mcp` replaces it and is authenticated with `spec.tools.auth.headers` through the static header path of [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md).

**Registration.** `MCPServer.spec.auth` gains the field `connection`, a reference by name to a `Connection` beside the server. Exactly one of `auth.headers` and `auth.connection` is set, and the operator marks a server that sets both or neither `Invalid`. A CEL rule on the `Integration` CRD requires `spec.tools.auth.headers` and refuses `spec.tools.auth.connection`.

The operator accepts `auth.connection` only on the pair an `Integration` projects now (the same-owner rule):

*   The `MCPServer` and the `Connection` each carry a controller owner reference with the UID of one `Integration`, and each carries that `Integration`'s name. A controller reference copied onto a resource with another name does not pass.
*   The `Integration` exists, is not being deleted and passes its definition's validation.
*   The server's `endpoint` and `auth.connection` equal the values the `Integration` projects, and the connection's `adapter`, `baseHost`, `secretRef`, `secretKey` and `config` equal the projected ones. An edit made to a child while its `Integration` is at fault does not pass.
*   The `MCPServer` reconciler marks any other server `Invalid` with reason `SpecInvalid`, and the aggregator leaves it out of `servers.json`. The reconciler watches the `Integration` and the `Connection` that share the server's name.
*   An `Integration` whose spec becomes invalid loses its minted credential until the spec is valid again. Its children stay.

For an accepted server the aggregator writes the connection name to the `servers.json` entry as `auth_connection`. For every server an `Integration` projects it writes the namespace as `integration_namespace` and the `Integration`'s `status.endpointPins` as `endpoint_pins`. It writes the `Integration`'s name as `integration` when the `Integration` projects the server with its current endpoint. The connection aggregator writes three fields to the `connections.json` entry of a connection that passes the rule: the `Integration`'s name as `integration`, its namespace as `namespace` and its pins as `endpoint_pins`.

**Mint endpoint.** The egress gateway serves `POST /internal/connections/{name}/token` on its admin listener under the base path `/api/v1`, beside `GET /connections`:

*   The request body is `{"tenant_id": "example"}`.
*   The response is `{"token": "ghs_...", "expires_at": "2026-12-01T10:30:00Z"}` with `Cache-Control: no-store`.
*   The chain is `AuthMiddleware` and `mw.RequireSystemCaller` for `tool-gateway` and `kora-triggers`. The AuthorizationPolicy `kora-egress-gateway-mint` denies `/api/v1/internal/*` to every principal except `<trustDomain>/system/tool-gateway` and `<trustDomain>/system/kora-triggers`, and the edge does not route it. [Integration Feedback](2026-12-05-integration-feedback.md), section 7, binds each caller to the adapters and permissions it may mint.
*   It answers 404 for a connection the tenant does not have, 403 for a connection whose registry entry has no `integration`, and 409 for a connection whose adapter cannot mint a standalone token or whose upstream refuses the declared permissions.
*   The GitHub App adapter gains a mint with no classified action. It asks for the connection's `permissions` ceiling across the installation's repositories. A connection with no ceiling sends no permission list, and GitHub then grants the installation's permissions. It caches the token until one minute before expiry under its own cache key prefix, and the egress path never returns that token. Every cache key of the adapter holds the App id, the installation id and the API base URL. A token minted before an `Integration` changes one of them is not used after the change.
*   The gateway logs the tenant, the connection, the integration and the expiry of each mint, and never the token.

**Client.** The tool gateway calls the endpoint through a new typed client, `backend/internal/platform/clients/egressgateway/client.go`, with its own system token from `SelfTokenSource`. `UpstreamCredentials` gains a third branch: a server with `auth_connection` and `integration_namespace` gets `Authorization: Bearer <token>` from the client. A server with `auth_connection` and no `integration_namespace` gets no token and no call. The branch works with a nil caller for introspection. The tool gateway asks for the token on each upstream session and keeps no copy. The egress gateway's cache is the only one.

### 9. Endpoint Overrides

`spec.endpoints` is the setting for self-hosted, enterprise and data-residency endpoints. Every field is optional. A value is one of two forms:

*   An `https` URL to a public host name. The host is compared in lower case without a trailing dot. Every label is a DNS label, and the last label is alphabetic with at least two characters. An IP literal in any notation, a single-label name and a name under `.localhost`, `.svc`, `.cluster.local`, `.internal` or `.local` are refused. A URL with user information is refused.
*   An `http` or `https` URL to a Service in the integration's own namespace. The host is `<service>.<namespace>.svc` or `<service>.<namespace>.svc.cluster.local`, and a Service in any other namespace is refused. `mcp` always accepts this form, while `api`, `oauthAuthorize` and `oauthToken` accept it only when the install sets the chart value `integrations.allowInNamespaceProviderEndpoints`.

`ValidateEndpoints` in the contract package applies the rule, and a refused value sets `Accepted=False`.

This admission check is the first layer. A public host name can resolve to an internal address. The control is the address check at connection time. Every call to a declared endpoint goes through one helper in `backend/internal/platform/clients/httpclient`: identity for the sign-in and API calls, the egress gateway for the API base URL and the tool gateway for the MCP endpoint. `NewForDeclaredEndpoint` returns the typed client base and `NewDeclaredEndpointClient` the `*http.Client` for an SDK. Both take the integration's namespace.

*   The check runs in the dialer on the address the socket connects to, after name resolution.
*   A host outside the integration's namespace must resolve to a global unicast address. Loopback, private, link-local, shared, reserved, documentation and multicast addresses are refused. An IPv4-mapped, NAT64, 6to4 or Teredo address is judged by the IPv4 address it carries.
*   A Service in the integration's namespace is dialled only at its pinned address. The address may be private. A loopback, link-local, unspecified or multicast address and a cloud metadata address are refused. A host with no pin is refused.
*   The client follows a redirect only to the same scheme and host, and the dialer checks that connection too. It uses no proxy and opens a connection for each call.

`PublicAddress` and `CheckAddress` in the contract package hold the address rules.

The operator verifies each Service a declared endpoint names before any call reaches it. A person who can write the tenant namespace can create an ExternalName Service, or a Service with hand-written endpoints, that points the name at another namespace.

*   The operator reads the Service and accepts it only when its type is `ClusterIP`, it has a selector and it has a cluster IP. Kubernetes then chooses its endpoints among the pods of the namespace.
*   Any other Service, and a Service that does not exist, sets `Accepted=False` with reason `Invalid` and a message that names the Service.
*   The operator writes the verified cluster IP to `status.endpointPins` and to the registry entry as `endpoint_pins`, keyed by host. Callers pass the pins to the helper.
*   The operator watches Services. A Service that is recreated or changes type loses its pin until the operator verifies it again.

`integrations.allowInNamespaceProviderEndpoints` is off by default and exists for development and test clusters, where a stand-in provider runs in the tenant namespace. With it off, an in-namespace value for `api`, `oauthAuthorize` or `oauthToken` sets `Accepted=False` with reason `Invalid` and a message that names the setting. Identity and the egress gateway gain a network path into tenant namespaces only when the value is on. A default install sends the integration's credentials to public hosts only.

The MCP endpoint keeps the in-namespace form. The tool gateway already calls a standalone `MCPServer` in a tenant namespace, and an integration's MCP endpoint has the same trust.

*   **`api`:** The base URL of the outside system's API. Defaults: `https://api.github.com` and `https://slack.com/api`. kora uses it to mint installation tokens and to read a person's account during linking and email matching.
*   **`oauthAuthorize`:** The sign-in page a person is sent to. Defaults: `https://github.com/login/oauth/authorize` and `https://slack.com/oauth/v2/authorize`.
*   **`oauthToken`:** The token endpoint that identity calls to exchange the sign-in code. Defaults: `https://github.com/login/oauth/access_token` and `https://slack.com/api/oauth.v2.access`.
*   **`mcp`:** The MCP server endpoint.

The adapter config key for the override is `api_base_url`. The GitHub App adapter builds a GitHub client for that URL through `NewForDeclaredEndpoint`, with the namespace and the pins of the connection's registry entry. The single client built with `ghclient.DefaultBaseURL` in `newAdapterRegistry` (`backend/cmd/egress-gateway/main.go`) becomes the default for a connection with no `api_base_url`. The adapter refuses `api_base_url` on a connection whose registry entry has no `integration`. Only the `Integration` validates the URL.

The tool gateway applies the address check to a server whose `servers.json` entry carries `integration_namespace`, with that entry's `endpoint_pins`. It resolves the endpoint host and checks every address before it reads or mints a credential, and its dialer checks the connected address again. A server with no `integration_namespace` is a hand-declared `MCPServer` and is dialed as before. A server at the Slack MCP server's URL is the one exception of section 12.

The MCP server aggregator creates a ServiceEntry for the external host of every registered `MCPServer` endpoint (see `backend/internal/operator/mcpserver_serviceentry.go`). The default and the declared MCP endpoint are both registered `MCPServer` endpoints. On a `REGISTRY_ONLY` mesh an install adds its own ServiceEntry for a declared `api`, `oauthAuthorize` or `oauthToken` host.

### 10. GitHub and Slack Only as Integrations

GitHub and Slack trigger sources and GitHub App connections exist only as children of an `Integration`:

*   `kora-triggers` refuses `POST /api/v1/trigger-sources` with provider `github` or `slack`, with a validation error that names the `Integration` to declare. It takes the set of providers from the definitions that have `Events`. The console's source setup for both providers is removed, and the `triggers.sources.create` tool describes the refusal.
*   The ValidatingAdmissionPolicy `kora-integration-children` in `charts/kora/templates/operator/` refuses a `TriggerSource` whose `spec.provider` is `github` or `slack`, and a `Connection` whose `spec.adapter` is `github_app`, unless `metadata.ownerReferences` holds a controller reference of kind `Integration` in `runkora.io` with the resource's own name. It applies to `CREATE` and `UPDATE` with `failurePolicy: Fail`. An update of a resource that has a deletion timestamp passes, and a finalizer can still be removed from a standalone resource. An update of a resource that carried the reference passes: deleting an `Integration` with orphaned children takes the reference off each child, and the operator then refuses the child as it refuses any standalone resource.
*   An `Integration` owner, in the three rules below, is that same controller reference (`integrationOwner`).
*   A `TriggerSource` that exists with provider `github` or `slack` and no `Integration` owner reports `Accepted=False` with reason `Invalid`, and the operator removes its projected row as it does for a deleted resource. Its triggers stay and stop firing. The operator enforces this rule: `kora-triggers` cannot tell that row from a projected one, and the source takes deliveries until the operator has removed the row.
*   The connection aggregator leaves a `github_app` `Connection` with no `Integration` owner out of `connections.json`. The Connection webhook's conflict rule ignores such a connection, and an `Integration` for the same GitHub owner projects its connection beside it.
*   `kora-triggers` refuses deliveries to a `github` or `slack` source row with `source = 'api'`. The sender gets the answer a disabled source gives, and the source records the reason. A stored delivery of such a source cannot be replayed. The API deletes such a source in a tenant with API authoring off as well.
*   kora converts no existing resource. A standalone resource with the name an `Integration` needs produces `NameConflict` until it is deleted.

The policy is a guard against a hand-written child. Anyone who can write the tenant namespace can also create an `Integration`, and the policy is not a tenant boundary.

*   The policy reads the reference and cannot read the `Integration`. Kubernetes garbage collection deletes a resource whose reference names an `Integration` that does not exist or has another UID.
*   A hand-written resource passes when it carries the name and the UID of an `Integration` that projects no child of that kind, such as a `github_app` `Connection` under a Slack integration. It runs as a standalone resource did. The minted MCP credential still requires the same-owner rule of section 8, and a source maps senders to people only when its `Integration` projects it.

### 11. Access

*   The operator ClusterRole gains `get`, `list` and `watch` on `integrations`, `get` and `patch` on `integrations/status`, `update` on `integrations/finalizers`, and `create`, `patch` and `delete` on `triggersources`, `connections` and `mcpservers`. It gains `get`, `list` and `watch` on Services.
*   `kora-agents` and identity mount the `kora-integrations` ConfigMap and gain no Kubernetes access.
*   The tool gateway gains a mesh route to the egress gateway's admin listener. Two NetworkPolicies open the admin port between the two workloads only: `allow-tool-gateway-egress-gateway-mint` on the egress gateway and `allow-tool-gateway-mint-egress` on the tool gateway. The tool gateway does not mount the connection registry or the connection Secrets.
*   The egress gateway has no route to tenant namespaces by default. The chart value `integrations.allowInNamespaceProviderEndpoints` adds the NetworkPolicy `allow-egress-gateway-tenant-services` (egress to namespaces labelled `runkora.io/role: tenant`, any port) and an Istio `Sidecar` that keeps tenant Services in the gateway's proxy.

### 12. Slack MCP Server

`kora-slack-mcp` (`backend/cmd/kora-slack-mcp`) is an MCP server over streamable HTTP that serves Slack tools for every tenant. It follows the layout of `kora-mcp`.

*   **Credential:** Each request carries a Slack token in `Authorization: Bearer`. The server sends that token to Slack for the call and keeps no copy. A request with no bearer, or with a bearer that lacks the `xox` prefix of a Slack token, gets 401. The server mounts no Secret.
*   **Workload:** The chart renders one Deployment, Service, ServiceAccount and DestinationRule in the system namespace, with the server on port `8100`. The Deployment template sets no `replicas`. The operator sets `replicas` to the chart value `slackMcp.replicas` (default 1) while at least one `Integration` projects an `MCPServer` at the server's URL, and to 0 while none does. The chart passes the value to the operator with the URL and the Deployment name. Above 1 the chart also renders a PodDisruptionBudget with `minAvailable: 1`. No autoscaler runs. The operator patches the field after each MCP server aggregation and once at start, and a Helm upgrade leaves the field alone. The chart value `slackMcp.enabled` (default true) leaves the server out, and the Slack definition then has no default endpoint.
*   **Availability:** A projected `MCPServer` points at the server while its pods start. The tool gateway reports the server unavailable until an introspection succeeds, and it retries a server it has never reached on each timer tick.
*   **Endpoint:** The chart renders `http://kora-slack-mcp.<system namespace>.svc.cluster.local:8100/mcp` into the operator's config and the tool gateway's config. The operator passes it to the Slack definition as `Spec.PlatformMCP`.
*   **Address check:** For a server whose endpoint equals the configured URL, the tool gateway skips the address check of section 9 and dials through the mesh. Every other endpoint keeps the check, including any other Service in the system namespace. A declared `spec.endpoints.mcp` cannot hold the URL: section 9 refuses a Service outside the integration's namespace.
*   **Ingress:** An AuthorizationPolicy admits only the principal `<trustDomain>/system/tool-gateway`. A NetworkPolicy admits only the tool gateway pods on port `8100`.
*   **Egress:** A workload `Sidecar` sets `REGISTRY_ONLY` and lists `slack.com` and the observability collector. The chart registers `slack.com` in a ServiceEntry in the system namespace. The server calls only `https://slack.com/api`.
*   **Tenant isolation:** The server keeps no state between calls. Each call reaches the workspace of its token.
*   **Later tokens:** The tool gateway chooses the token in `credentialHeaders` (`backend/internal/toolgateway/credentials.go`). A person's Slack user token can be a later branch there with no change to the server. Storing a person's token and acting as a person need their own decision.

The server serves six tools on the Slack Web API:

*   **`conversations_add_message`:** `chat.postMessage` with `channel_id`, `thread_ts`, `text`, `content_type` and `blocks`. Text of the default `content_type`, `text/markdown`, goes to Slack as `markdown_text`, and `text/plain` goes as `text`. With `blocks`, Slack shows `text` only as the notification fallback.
*   **`conversations_replies`:** `conversations.replies` with `channel_id`, `thread_ts`, `include_activity_messages`, `cursor` and `limit`.
*   **`conversations_history`:** `conversations.history` with `channel_id`, `include_activity_messages`, `cursor` and `limit`.
*   **`reactions_add`:** `reactions.add` with `channel_id`, `timestamp` and `emoji`.
*   **`users_search`:** `users.info` for a user id, and otherwise `users.list` filtered by name, real name, display name and email. It takes `query` and `limit`. It reads at most 10 pages of 200 members, and sets `truncated` when members are left unread.
*   **`channels_list`:** `conversations.list` with `channel_types`, `limit`, `cursor` and `query`.

`limit` on history and replies takes a message count or a time range such as `1d`, `1w` or `30d`. History defaults to `1d`, and replies default to 100 messages from the start of the thread.

A call that Slack rate limits, with a 429 or with `ok: false` and `ratelimited`, returns a tool error with Slack's `Retry-After` in seconds: "Slack rate limited this call. Retry after 30 seconds." Without integer seconds the text ends "Retry later." The typed Slack client returns `ErrRateLimited` in a `RateLimitError` that carries the value.

The tool names and input fields are those of `github.com/korotovsky/slack-mcp-server` v1.3.0, and grants on `mcp:<server>:<tool>:use` keep their names. The server differs from it in these ways:

*   `channel_id` takes a channel id. A `#name` or `@user` value is refused with a message that points to `channels_list`.
*   A result is JSON with the input field names. The third-party server returns CSV.
*   A message carries the user id and the bot name. User names are not resolved.
*   `users_search` reads `users.list` on each call and keeps no cache. A result carries no direct message channel id.
*   `channels_list` matches `query` against channel names in the pages it reads and takes no `sort` or `query_targets`.

The bot token needs `chat:write`, `channels:history`, `groups:history`, `im:history`, `mpim:history`, `reactions:write`, `users:read`, `users:read.email`, `channels:read`, `groups:read`, `im:read` and `mpim:read` for all six tools.

### 13. Static MCP Headers

An outside system's MCP server can need a non-secret header on every call. [Plane Integration](2026-12-02-plane-integration.md) is the first such system.

```go
// Header is one request header whose value is not secret.
type Header struct {
	Name  string
	Value string
}
```

*   `Tools.StaticHeaders` returns headers built from the spec. The operator writes them to the projected `MCPServer`'s `spec.headers` and leaves out a header that `spec.tools.auth.headers` also sets.
*   `MCPServer.spec.headers` is an optional list of `{name, value}`, at most 8 entries. A name uses letters, digits and hyphens, and a value is at most 1024 characters with no control character. The operator marks `Invalid` a server whose `spec.headers` lists `Authorization`, `Cookie`, a reserved header, a name that `spec.auth.headers` sets, or one name twice.
*   The MCP server aggregator writes the list to the `servers.json` entry as `headers`. The values sit in the `kora-mcp-servers` ConfigMap.
*   The tool gateway adds each static header to every request after the credential headers, and does not replace a header a credential set.

An `Events` that also implements `SourceConfigurer` returns the projected `TriggerSource`'s `config` from `SourceConfig`, and its adapter reads the config per source. Plane uses it for the workspace URL its run source links need.

GitHub and Slack return no static headers.

### 14. Shared Webhook Checks

*   `VerifyStandardWebhooks` in the contract package checks a Standard Webhooks v1 signature over `{webhook-id}.{webhook-timestamp}.{body}` with a 5-minute timestamp window. The generic adapter's `standard_webhooks` method and [GitLab Integration](2026-12-03-gitlab-integration.md) call it.
*   `Verify` returns `ErrOutsideAccount` for an authentic delivery from outside the integration's account. `kora-triggers` records "delivery from outside the integration's account" on the source and answers as for an invalid signature.

### 15. Projected Query Strings and Account Ids

[Atlassian Integration](2026-12-03-atlassian-integration.md) is the first integration that needs both rules.

*   A definition's default MCP endpoint may carry a query string. The query is a constant of the definition and holds no spec value. The operator accepts an `MCPServer` endpoint with a query string only when the server passes the projection check of section 8 and its endpoint equals the endpoint its `Integration` projects. Every other `MCPServer` with a query string stays `Invalid`.
*   `ValidateEndpoints` refuses a declared `spec.endpoints.mcp` with a query string.
*   An `Accounts` that implements the optional interface `AccountIdentifier` returns the outside account id from `AccountID(spec)`. The operator writes it to the registry entry as `account_linking.external_account`. Identity passes it to the reader, sends it as the `OrganizationParam` and compares it with a signed-in account's `Organization`. Without the interface, `external_account` is `Validator.Account`.

```go
// AccountIdentifier is implemented by an Accounts whose outside API names the
// account by an id other than its console label.
type AccountIdentifier interface {
	AccountID(spec Spec) string
}
```

### Rationale

Projection into the three existing kinds keeps every enforcement point on the code and the scope names that exist. A declared-only surface matches the two child kinds that have no write API. The definition package is the one place that records what an outside system provides, and the operator, identity and the gateways read it without importing each other.

---

## Implementation

The work ships as one stacked chain of pull requests:

1.  The PRD, this ADR, the account links ADR and the console design in Storybook.
2.  The contract package with the GitHub and Slack definitions and no `Events.Adapter` yet, the `Integration` CRD, the reconciler and its status, the registry file, the `Trigger.spec.integration` field, and the read API in `kora-agents`.
3.  Account links in identity.
4.  Run attribution in `kora-triggers`, `kora-agents` and the inference gateway.
5.  The Integrations list and detail pages.
6.  The profile page's linked accounts.
7.  `MCPServer.spec.auth.connection`, the mint endpoint, the typed client and the GitHub default endpoint.
8.  The `EventAdapter` contract and the GitHub and Slack adapters move out of `triggers`, and the rules of section 10.
9.  The Slack MCP server and its chart resources, the Slack default endpoint and credential, the address check exception, and Slack linking through OAuth v2.

---

## Validation

*   The hosted GitHub MCP endpoint must accept an installation token and list tools under it. A live call with a real installation token confirms this before the GitHub definition ships a default endpoint. If the endpoint refuses the token, the GitHub definition has no default endpoint and GitHub tools need `spec.endpoints.mcp`.

The local cluster checks use a stand-in provider reached through `spec.endpoints`:

*   A GitHub `Integration` becomes `Ready` and its three children exist with owner references.
*   A webhook signed with the declared secret starts a run through a `Trigger` whose `spec.integration` is the integration.
*   A declared `Trigger` that sets `spec.source` to a `TriggerSource` name stays `Ready` after the CRD change.
*   An agent with a `connection:<name>:...` scope reaches the stand-in API with a minted token.
*   A Slack `Integration` with `slack.botTokenRef` and no `endpoints.mcp` projects an `MCPServer` at the Slack MCP server, and one with no bot token projects none.
*   A missing Secret key reports `needs_setup`, an invalid spec reports `invalid_manifest` and keeps the children, and a taken child name reports `out_of_sync`.
*   Deleting the `Integration` removes the children, the source row and the registry entry.
*   `GET /api/v1/integrations` returns the counts that the `triggers` and `agent_types` tables hold, and returns 403 without `platform:integrations:read`.

---

## Consequences

### Positive

*   Agent grants written against a connection name or an MCP server name keep working when an integration with that name replaces the standalone resources.
*   A new outside system is one definition package and no new reconciler.
*   GitHub tools use the GitHub App's rotation, permissions and repository selection.

### Negative

*   The installation token sent to the hosted MCP server is not narrowed per tool call. The gates are the tool scope `mcp:<server>:<tool>:use` and the connection's `permissions` ceiling. An agent with one GitHub tool scope reaches GitHub with every permission in that ceiling through that tool.
*   The egress gateway gains an endpoint that returns a credential to another service. Its safety rests on the caller check and the mesh policy.
*   kora maintains the Slack tools and follows changes to the Slack Web API.
*   The Slack tool calls of every tenant run in one Deployment in the system namespace.
*   The operator gains `patch` on the Slack MCP server's Deployment in the system namespace.
*   A new chart install runs the Slack MCP server until the operator first scales it.
*   An agent prompt that passes a channel name to a Slack tool fails until it passes the channel id.
*   A tenant on GitHub Enterprise Server must run its own GitHub MCP server to give agents GitHub tools.
*   `spec.endpoints.api` moves the calls kora makes. Agent traffic through the connection still matches the adapter's `github.com` host family, and a GitHub Enterprise host is not served to agents.
*   The GitHub App connection adapter stays outside the GitHub integration package.
*   The agent count reads an agent's own connectors and tools. An agent that gets the connection only through an `Environment` is not counted.
*   `failing` covers only the MCP server. A source that rejects deliveries shows on the Triggers page, and a failed mint shows in the run.
*   The read API in `kora-agents` reads tables owned by `kora-triggers` and the tool gateway.
*   An admin without access to the configuration repository cannot connect a system.
*   The operator gains write access to three resource kinds in tenant namespaces.

*   A person who can write EndpointSlices in the tenant namespace, or recreate a Service under a reused cluster IP, can redirect an integration's in-namespace MCP endpoint. The same holds for a standalone `MCPServer` today. An admission policy on hand-written EndpointSlices in tenant namespaces is the follow-up, and this decision adds no EndpointSlice check.

*   A standalone GitHub or Slack trigger source, and a standalone GitHub App connection, stop working when the rules of section 10 take effect. Their triggers stop firing and agents lose GitHub access through the connection until an admin declares the integration.

### Neutral

*   The standalone `TriggerSource`, `Connection` and `MCPServer` kinds keep their schemas apart from `MCPServer.spec.auth.connection`.
*   A tenant can declare several integrations of one provider.

---

## Related Decisions

*   [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md): the `Accounts` capability, account links and the person on a run.
*   [Declarative Resources](2026-10-24-declarative-resources.md): the declared apply path, conditions and sweep the projected `TriggerSource` uses, and the `Trigger` kind this decision changes.
*   [JIT Credential Brokering via a Per-Tenant Egress Gateway](2026-06-06-jit-credential-brokering-egress-gateway.md): the connection registry and the adapter contract.
*   [GitHub Connection: Category-Scoped Actions](2026-07-22-github-connection-category-scoped-actions.md): the scopes an agent holds on the projected connection.
*   [MCP / Tool Gateway](2026-06-29-mcp-tool-gateway.md) and [MCP Server Registration & Introspection](2026-06-29-mcp-server-registration-and-introspection.md): the registry and introspection the projected `MCPServer` uses.
*   [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md): the static header path a Slack MCP server uses, beside which `auth.connection` is added.
*   [Agent Triggers and Webhook Ingestion](2026-06-17-agent-triggers-and-webhook-ingestion.md) and [Chat Command Triggers](2026-10-20-chat-command-triggers.md): the GitHub and Slack adapters that move.
*   [Database Migrations](2026-09-10-database-migrations.md): cross-service reads at query time.
