# Architecture Decision Records

kora records every significant technical decision as an ADR. This index is the catalogue.

**Naming.** ADR files are named `YYYY-MM-DD-kebab-slug.md` — the decision date plus a short slug. There is **no sequential number**; the slug is the citation handle (e.g. *inference-gateway-architecture*). Files sort chronologically. The original sequential numbers are preserved in the *Former #* column below for traceability with older commits and discussions. To add one, copy [`template.md`](template.md) and follow the [contributing workflow](../../CONTRIBUTING.md).

**Status values:** `Proposed` (under discussion) · `Accepted` (ratified; may or may not be fully implemented) · `Deprecated` / `Superseded`.

## By subsystem

### Foundations & Platform

- [Monorepo Technology Stack](2026-02-16-monorepo-technology-stack.md) — `Accepted` · 2026-02-16
- [Language and Framework Selection (Go & Next.js)](2026-02-16-language-and-framework-selection.md) — `Accepted` · 2026-02-16
- [Repository Pattern and Code Organization](2026-02-17-repository-pattern-and-code-organization.md) — `Accepted` · 2026-02-17
- [OTEL-Compatible Dependency-Injected Logging](2026-02-17-dependency-injected-logging.md) — `Accepted` · 2026-02-17
- [Controller-Based HTTP Routing with Stdlib ServeMux](2026-02-17-controller-based-http-routing.md) — `Accepted` · 2026-02-17
- [YAML File-Based Configuration with Typed Generic Loader](2026-02-18-yaml-file-based-configuration.md) — `Accepted (Amended 2026-10-06)` · 2026-02-18
- [Database Infrastructure Layer](2026-03-03-database-infrastructure-layer.md) — `Accepted` · 2026-03-03
- [Multi-Service Backend Deployment Structure](2026-03-19-multi-service-backend-deployment-structure.md) — `Accepted (Amended 2026-09-10, 2026-12-09)` · 2026-03-19
- [OpenTelemetry Observability Discipline](2026-03-21-opentelemetry-observability-discipline.md) — `Accepted (Amended 2026-10-31)` · 2026-03-21
- [Prometheus Metrics Endpoints for Backend Services](2026-10-06-prometheus-metrics-endpoints.md) — `Accepted (Amended 2026-12-08)` · 2026-10-06
- [Local Development Environment](2026-03-10-local-development-environment.md) — `Superseded` · 2026-03-10
- [Kubernetes-Only Local Development](2026-07-10-kubernetes-only-local-development.md) — `Accepted (Amended 2026-12-09)` · 2026-07-10
- [CI Pipeline and Local Build Parallelisation](2026-07-21-ci-pipeline-and-local-build-parallelisation.md) — `Accepted` · 2026-07-21
- [Rendered Service Config Files](2026-10-06-rendered-service-config-files.md) — `Accepted` · 2026-10-06
- [Event Spine](2026-11-06-event-spine.md) — `Accepted (Amended 2026-11-25; internal stream callers and filters. Amended 2026-12-07)` · 2026-11-06
- [kora MCP Response Cap and Compact Defaults](2026-12-02-mcp-response-cap-and-compact-defaults.md) — `Accepted` · 2026-12-02

### Identity, Auth & Tokens

- [Unified Identity Model](2026-03-05-unified-identity-model.md) — `Accepted` · 2026-03-05
- [SPIFFE/SPIRE Workload Attestation](2026-03-05-spiffe-spire-workload-attestation.md) — `Accepted` · 2026-03-05 · Amended by [Workload identity](2026-12-21-standalone-workload-identity.md)
- [OIDC Provider Abstraction and Local Identity Provider](2026-03-16-oidc-provider-abstraction-and-local-identity-provider.md) — `Accepted` · 2026-03-16
- [Dynamic SPIFFE Identity Grants and Tenant Isolation](2026-03-17-dynamic-spiffe-identity-grants-and-tenant-isolation.md) — `Accepted` · 2026-03-17
- [Tenant Registration and OIDC Provider Binding](2026-03-31-tenant-registration-and-oidc-provider-binding.md) — `Accepted` · 2026-03-31
- [OIDC Client Secret Projection for Confidential Tenants](2026-03-31-oidc-client-secret-projection-for-confidential-tenants.md) — `Accepted` · 2026-03-31
- [Browser-Based Authentication Flow and BFF Session Architecture](2026-04-01-browser-auth-flow-and-bff-session-architecture.md) — `Accepted` · 2026-04-01
- [Home Realm Discovery and Email-Based Tenant Routing](2026-04-01-home-realm-discovery-and-email-based-tenant-routing.md) — `Accepted` · 2026-04-01
- [Tenant Claim Binding and Shared Email Domains](2026-10-26-tenant-claim-binding-and-shared-email-domains.md) — `Accepted (Amended 2026-11-04)` · 2026-10-26
- [Tenant Switching](2026-11-04-tenant-switching.md) — `Accepted` · 2026-11-04
- [Personal Access Tokens for Inference](2026-04-02-personal-access-tokens.md) — `Accepted` · 2026-04-02
- [User Profiles Table for Principal Attribution](2026-04-19-user-profiles-table-for-principal-attribution.md) — `Accepted` · 2026-04-19
- [User App Preferences](2026-05-08-user-app-preferences.md) — `Proposed` · 2026-05-08
- [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md) — `Accepted (Amended 2026-12-02)` · 2026-12-01
- [Envoy ext_proc Sidecar for Transparent Platform Token Injection](2026-03-21-envoy-ext-proc-sidecar-token-injection.md) — `Accepted` · 2026-03-21
- [OAuth2 Web-Redirect Clients: GitOps Pre-Registration via an OAuthClient CRD](2026-07-28-oauth2-web-redirect-clients.md) — `Accepted` · 2026-07-28

### Policy & Authorization

- [Universal Gateway as Policy Enforcement Point](2026-03-05-universal-gateway-policy-enforcement.md) — `Accepted` · 2026-03-05
- [Merge policy-gateway into the policy-service Binary](2026-12-09-merge-policy-gateway-into-policy-service.md) — `Accepted` · 2026-12-09
- [Run policy-service at Two Replicas with Shared Bundle State](2026-12-09-policy-service-replicas-shared-bundle-state.md) — `Accepted` · 2026-12-09
- [Console settings](2026-12-17-console-settings.md) — `Accepted` · 2026-12-17
- [Policy Gateway and Authorisation Model](2026-04-14-policy-gateway-and-authorisation-model.md) — `Accepted (Amended 2026-11-08, 2026-12-09)` · 2026-04-14
- [Dynamic Route-Scope Registration](2026-04-14-dynamic-route-scope-registration.md) — `Accepted (Amended 2026-10-01, 2026-12-09)` · 2026-04-14
- [Frontend Policy Projection via BFF](2026-04-14-frontend-policy-projection.md) — `Accepted` · 2026-04-14
- [Policy Administration Dashboard](2026-04-15-policy-administration-dashboard.md) — `Accepted (Amended 2026-10-22, 2026-12-09)` · 2026-04-15
- [PAT Scope Assignment via Explicit Grants](2026-04-19-pat-scope-assignment-via-explicit-grants.md) — `Accepted` · 2026-04-19
- [Gateway-Level OPA Enforcement for External Traffic](2026-04-27-gateway-level-opa-enforcement-for-external-traffic.md) — `Accepted` · 2026-04-27
- [Platform-wide Scope Enforcement Middleware](2026-06-04-platform-scope-enforcement-middleware.md) — `Accepted` · 2026-06-04
- [Policy Bundle Grants Index](2026-11-06-policy-bundle-grants-index.md) — `Accepted (Amended 2026-11-26)` · 2026-11-06

### Inference Gateway

- [Inference Gateway Architecture](2026-04-01-inference-gateway-architecture.md) — `Accepted` · 2026-04-01
- [Provider Model Catalog and Alias Routing](2026-04-01-provider-model-catalog-and-alias-routing.md) — `Accepted (Amended 2025-07-22)` · 2026-04-01
- [Anthropic Zero-Translation Path](2026-04-01-anthropic-zero-translation-path.md) — `Accepted (Amended 2026-10-07)` · 2026-04-01
- [Model Capability Taxonomy](2026-04-01-model-capability-taxonomy.md) — `Accepted (Amended 2026-10-10)` · 2026-04-01
- [Virtual Model Catalog and Platform Routing](2026-04-17-virtual-model-catalog-and-platform-routing.md) — `Accepted` · 2026-04-17
- [Inference Usage Logs](2026-04-17-inference-usage-logs.md) — `Accepted` · 2026-04-17
- [Inference Analytics: My Usage and Analytics Tabs](2026-04-27-inference-analytics.md) — `Accepted (Amended 2026-07-20)` · 2026-04-27
- [Embeddings and Responses API Endpoints](2026-05-03-embeddings-and-responses-api-endpoints.md) — `Accepted` · 2026-05-03
- [Inference Log Detail Modal and Failure Details Capture](2026-06-05-inference-log-details.md) — `Accepted` · 2026-06-05
- [LLM Cost Tracking: Pricing Pipeline, Budget Enforcement, and Quota Roles](2026-06-05-llm-cost-tracking.md) — `Accepted (Decision 5 superseded 2026-06-10)` · 2026-06-05
- [Budget Model Redesign: Inline JSONB on Roles/Grants, MAX Resolution, Per-Category Spend](2026-06-10-budget-model-redesign.md) — `Proposed` · 2026-06-10
- [Budget Enforcement Corrections: Canonical Spend Counter, Request-Time Role Enforcement, All Principal Types, and the Budgets Management Surface](2026-06-10-budget-enforcement-corrections-and-budgets-page.md) — `Proposed` · 2026-06-10
- [Hierarchical Budget Enforcement: Windows, Pools, Tenant Caps, and Per-Run Limits](2026-06-10-hierarchical-budget-enforcement.md) — `Proposed` · 2026-06-10
- [Role-Budget Attribution for Non-Interactive Credentials](2026-06-15-role-budget-attribution-for-non-interactive-credentials.md) — `Accepted` · 2026-06-15
- [Model Cost Visibility: Pricing on the Models Page and Virtual Models Catalog](2026-06-22-model-cost-visibility.md) — `Accepted` · 2026-06-22
- [Multi-Account AWS Bedrock Support](2026-06-19-multi-account-bedrock.md) — `Superseded by [crd-inference-providers](2026-10-01-crd-inference-providers.md)` · 2026-06-19
- [Provider Error Visibility in the Inference Gateway](2026-06-19-provider-error-visibility.md) — `Accepted` · 2026-06-19
- [Non-Token Model Pricing: Full Cost Dimension Pipeline](2026-07-24-non-token-model-pricing.md) — `Accepted` · 2026-07-24
- [CRD-Driven Inference Providers](2026-10-01-crd-inference-providers.md) — `Accepted (Amended 2026-10-02)` · 2026-10-01
- [Decision Models and the System One API](2026-10-10-systemone-decision-models.md) — `Accepted` · 2026-10-10
- [Inference protocol compatibility](2026-12-16-inference-protocol-compatibility.md) — `Accepted` · 2026-12-16

### Agents Control Plane & Execution

- [Agent Execution Flow Patterns & Delegation](2026-03-05-agent-execution-flow-patterns-and-delegation.md) — `Accepted` · 2026-03-05
- [MCP Server Registration, Deployment, and Governance](2026-03-05-mcp-server-registration-deployment-and-governance.md) — `Accepted` · 2026-03-05
- [Scope-Gated Tool Exposure via MCP](2026-03-05-scope-gated-tool-exposure-via-mcp.md) — `Accepted` · 2026-03-05
- [Credential-Aware Outbound Gateway](2026-03-05-credential-aware-outbound-gateway.md) — `Superseded` · 2026-03-05
- [JIT Credential Brokering via a Per-Tenant Egress Gateway](2026-06-06-jit-credential-brokering-egress-gateway.md) — `Proposed (Amended 2026-10-27: Amendment 6 Accepted; Amendment 5 repository ID rejection superseded 2026-11-15; Amendment 4 GraphQL classification superseded 2026-11-15; Amended 2026-12-01; Amended 2026-12-07)` · 2026-06-06
- [Kubernetes Connection — `kubernetes` Adapter and Per-Connection Gateway CA Trust](2026-07-06-kubernetes-connection-bearer-adapter-and-gateway-ca-trust.md) — `Proposed` · 2026-07-06
- [Connection Scope Qualifiers — Grant-Time Resource Scoping for Connectors](2026-07-22-connection-scope-qualifiers.md) — `Accepted` · 2026-07-22
- [GitHub Connection — Category-Scoped Actions, Repository Qualifiers, and Down-Scoped Token Minting](2026-07-22-github-connection-category-scoped-actions.md) — `Accepted (Decisions A, B, C and D superseded 2026-11-15)` · 2026-07-22
- [GitHub GraphQL Authorised by the Granular Actions of Selected Fields](2026-09-29-github-graphql-field-classification.md) — `Superseded by [github-connector-route-coverage](2026-11-15-github-connector-route-coverage.md)` · 2026-09-29
- [Same-Host Connection Selection in the Egress Gateway](2026-10-15-same-host-connection-selection.md) — `Accepted (qualified-grants lookup rule superseded 2026-11-15, Amended 2026-12-01)` · 2026-10-15
- [Release Asset Downloads Without Connection Selection](2026-10-26-release-asset-downloads-without-connection-selection.md) — `Proposed (release-assets fallback superseded 2026-11-15)` · 2026-10-26
- [API Key Connection Adapter](2026-11-11-apikey-connection-adapter.md) — `Accepted (Amended 2026-12-03)` · 2026-11-11
- [GitHub Connector Coverage of the GitHub API](2026-11-15-github-connector-route-coverage.md) — `Accepted` · 2026-11-15
- [Agent Sandbox Toolchain and Connectivity Environments](2026-06-14-agent-sandbox-toolchain-and-connectivity-environments.md) — `Superseded by [sandbox-environments](2026-10-03-sandbox-environments.md)` · 2026-06-14
- [Sandbox Environments](2026-10-03-sandbox-environments.md) — `Accepted (Amended 2026-10-08)` · 2026-10-03
- [Bundled Sandbox Images](2026-10-07-bundled-sandbox-images.md) — `Accepted` · 2026-10-07
- [Sandbox Workspace Mount](2026-10-08-sandbox-workspace-mount.md) — `Accepted` · 2026-10-08
- [Agent CLI Framework & Transform Layer](2026-05-11-agent-cli-framework-and-transform-layer.md) — `Accepted (Subprocess Model superseded 2026-11-07)` · 2026-05-11
- [Codex Agent Runner](2026-06-04-codex-agent-runner.md) — `Accepted (Amended 2026-09-29)` · 2026-06-04
- [OpenCode Agent Runner](2026-06-04-opencode-agent-runner.md) — `Accepted (Amended 2026-09-30)` · 2026-06-04
- [ACP as the Single Agent Harness Protocol](2026-11-07-acp-agent-harness-protocol.md) — `Accepted` · 2026-11-07
- [Agent Registry & Definition Model](2026-05-11-agent-registry-and-definition-model.md) — `Accepted (Amended 2026-09-29)` · 2026-05-11
- [Agent Execution Infrastructure](2026-05-11-agent-execution-infrastructure.md) — `Accepted (Amended 2026-10-12; HPA scaling superseded in part 2026-11-10; minimum of 2 replicas and PDB minAvailable: 1 superseded in part 2026-11-21; StatefulSet, stable pod DNS and PDB superseded in part 2026-11-23)` · 2026-05-11
- [kora-agents Service Architecture](2026-05-11-orbit-agents-service-architecture.md) — `Accepted` · 2026-05-11
- [Run & Session Lifecycle](2026-05-11-run-and-session-lifecycle.md) — `Accepted (Amended 2026-10-12; start budget rule superseded in part 2026-11-10)` · 2026-05-11
- [Run Scheduling](2026-10-12-run-scheduling.md) — `Accepted (superseded in part by Demand-Driven Agent Scaling 2026-11-10 and 2026-11-21, and by Agent Cold Tier 2026-11-23)` · 2026-10-12
- [Demand-Driven Agent Scaling](2026-11-09-demand-driven-agent-scaling.md) — `Accepted (Amended 2026-11-22; StatefulSet replicas, surge partition and per-agent PDB superseded in part 2026-11-23)` · 2026-11-09
- [Agent Cold Tier](2026-11-22-agent-cold-tier.md) — `Accepted (Amended 2026-11-24, 2026-11-29)` · 2026-11-22
- [Per-Run Cost on the Run Record](2026-10-20-run-cost-on-run-record.md) — `Proposed` · 2026-10-20
- [Agent Event Streaming Protocol](2026-05-11-agent-event-streaming-protocol.md) — `Accepted` · 2026-05-11
- [Agent Workspace Model](2026-05-11-agent-workspace-model.md) — `Accepted` · 2026-05-11
- [BYOC Agent Discovery & Observability](2026-05-11-byoc-agent-discovery-and-observability.md) — `Accepted (Amended 2026-11-22)` · 2026-05-11
- [Agent Identity & Policy Provisioning](2026-05-11-agent-identity-and-policy-provisioning.md) — `Accepted (Amended 2026-09-29)` · 2026-05-11
- [Agent Portal & Chat UI](2026-05-11-agent-portal-and-chat-ui.md) — `Accepted` · 2026-05-11
- [Sandbox Provisioning and Shell Proxy](2026-05-11-sandbox-provisioning-and-shell-proxy.md) — `Accepted` · 2026-05-11
- [Trace Propagation into the Claude Code Agent Runtime](2026-09-18-agent-runtime-trace-propagation.md) — `Accepted (Amended 2026-10-31, 2026-12-08, 2026-12-15)` · 2026-09-18
- [Telemetry Collector as a Declared Platform Destination](2026-09-18-telemetry-collector-platform-destination.md) — `Accepted` · 2026-09-18
- [One Trace per Agent Run](2026-10-31-one-trace-per-run.md) — `Accepted (Amended 2026-11-01)` · 2026-10-31
- [Agent Attribution on Model and Harness Spans](2026-11-03-agent-attribution-on-spans.md) — `Accepted` · 2026-11-03
- [StartRun Idempotent on Trigger Delivery](2026-11-08-start-run-idempotent-on-delivery.md) — `Accepted` · 2026-11-08
- [Run Activity Events](2026-09-29-run-activity-events.md) — `Accepted` · 2026-09-29
- [kora-agents Route & Scope Registration](2026-05-11-orbit-agents-route-scope-registration.md) — `Accepted` · 2026-05-11
- [Agents BFF Integration and Run Chat Wiring](2026-06-04-agents-bff-integration-and-run-chat-wiring.md) — `Accepted` · 2026-06-04
- [Agent Run Filesystem and Process Isolation](2026-06-04-per-session-home-isolation.md) — `Accepted (Amended 2026-09-29, 2026-09-30, 2026-10-08)` · 2026-06-04
- [Service-Layer Authorization for orbit-agents](2026-06-04-orbit-agents-authorization-model.md) — `Accepted` · 2026-06-04

- [K8s Manifest Field Overrides via Environment Variables](2026-06-12-k8s-manifest-overrides-via-env-vars.md) — `Superseded by [manifest-patches-configmap](2026-09-15-manifest-patches-configmap.md)` · 2026-06-12
- [Config-Driven Kustomize Manifest Patches for orbit-agents](2026-09-15-manifest-patches-configmap.md) — `Accepted (HPA patch target superseded in part 2026-11-10)` · 2026-09-15
- [First-Class Customisation Points for Provisioned Agent Workloads](2026-09-16-first-class-workload-placement.md) — `Accepted (Amended 2026-10-29)` · 2026-09-16
- [Agent Triggers and Webhook Ingestion](2026-06-17-agent-triggers-and-webhook-ingestion.md) — `Accepted (Decision item 3 superseded in part 2026-09-29; Amended 2026-10-31; GitHub adapter location and API-created GitHub sources superseded in part 2026-12-01)` · 2026-06-17
- [Run Task Summarization](2026-06-19-run-task-summarization.md) — `Accepted` · 2026-06-19
- [Extended Trigger Types and an Operable Delivery Pipeline](2026-06-20-extended-trigger-types.md) — `Accepted (field map, empty event_type rule and declared event types superseded 2026-09-29)` · 2026-06-20
- [Trigger Deliveries: Client-Side Status Filter and Inline Payload Excerpt](2026-06-20-trigger-deliveries-filter.md) — `Superseded by [trigger-deliveries-keyset-pagination](2026-10-07-trigger-deliveries-keyset-pagination.md)` · 2026-06-20
- [Trigger Deliveries: Keyset Pagination, Server Status Filter and Trigger Stats](2026-10-07-trigger-deliveries-keyset-pagination.md) — `Accepted` · 2026-10-07
- [Agent Token Breakdown and Spend Card](2026-06-23-agent-token-breakdown-and-spend-card.md) — `Accepted (Amended 2026-10-06)` · 2026-06-23
- [Agent Builder](2026-07-17-agent-builder.md) — `Accepted` · 2026-07-17
- [Agent Detail Configuration and the Shared Builder Motif](2026-07-17-agent-detail-configuration.md) — `Accepted` · 2026-07-17
- [Motif Component Promotion into Hades](2026-07-17-motif-component-promotion.md) — `Accepted` · 2026-07-17
- [Alertmanager Webhook Adapter](2026-07-21-alertmanager-webhook-adapter.md) — `Accepted (curated fields and sub-decision 3 superseded in part 2026-09-29)` · 2026-07-21
- [Delegated Agent Identity](2026-07-23-delegated-agent-identity.md) — `Accepted` · 2026-07-23
- [Hades Wizard Component](2026-08-03-terra-wizard-component.md) — `Proposed` · 2026-08-03
- [Agent Skills](2026-08-17-agent-skills.md) — `Accepted, amended by Skill Bundles` · 2026-08-17
- [Owner References for Agents and Sandboxes](2026-09-06-owner-references-for-agents-and-sandboxes.md) — `Proposed` · 2026-09-06
- [Authenticated Sandbox Exec and Runner Isolation Parity](2026-09-18-sandbox-exec-trust-boundary.md) — `Accepted (Amended 2026-10-31: Amendment 1 Accepted)` · 2026-09-18
- [Trigger Payload Templating](2026-09-28-trigger-payload-templating.md) — `Accepted` · 2026-09-28
- [Agent Run Guardrails](2026-09-29-agent-run-guardrails.md) — `Accepted (Amended 2026-09-30)` · 2026-09-29
- [Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md) — `Accepted` · 2026-10-13
- [Trigger Routing](2026-10-19-trigger-routing.md) — `Accepted` · 2026-10-19
- [Chat Command Triggers](2026-10-20-chat-command-triggers.md) — `Accepted (Slack source creation and app manifest superseded in part 2026-12-01, chat acknowledgement and Slack credentials connection non-goals superseded in part 2026-12-05)` · 2026-10-20
- [Generic Webhook Source](2026-10-27-generic-webhook-source.md) — `Accepted (config editing after create superseded in part 2026-11-23: attribution is editable)` · 2026-10-27
- [Run Page Record: Message Senders, Trigger Event Summaries and Budget Stops](2026-11-11-run-page-record.md) — `Accepted (generic webhook summary superseded in part 2026-11-23, Amended 2026-12-01)` · 2026-11-11
- [Graders](2026-11-19-graders.md) — `Proposed` · 2026-11-19
- [Generic Webhook Attribution](2026-11-23-generic-webhook-attribution.md) — `Accepted` · 2026-11-23
- [Runs List Live Stream](2026-11-25-runs-list-live-stream.md) — `Accepted (Amended 2026-11-26)` · 2026-11-25
- [Skill Bundles](2026-11-26-skill-bundles.md) — `Accepted` · 2026-11-26
- [Integration Feedback](2026-12-05-integration-feedback.md) — `Accepted (Amended 2026-12-11)` · 2026-12-05
- [Run Linking](2026-12-07-run-linking.md) — `Accepted` · 2026-12-07
- [Run Chain View](2026-12-11-run-chain-view.md) — `Accepted` · 2026-12-11
- [Skill and Bundle Usage](2026-12-14-skill-usage.md) — `Accepted` · 2026-12-14

### MCP / Tool Gateway

Build order: **Registration** is the foundation; the **Gateway** depends on it, and on **OAuth** (which can be built in parallel with the Gateway).

- [MCP Server Registration & Introspection](2026-06-29-mcp-server-registration-and-introspection.md) — `Accepted (Amended 2026-11-02)` · 2026-06-29
- [MCP / Tool Gateway](2026-06-29-mcp-tool-gateway.md) — `Accepted` · 2026-06-29
- [MCP OAuth Authentication Model](2026-06-29-mcp-oauth-authentication.md) — `Accepted` · 2026-06-29
- [kora MCP — Platform Management MCP Server](2026-06-30-orbit-mcp.md) — `Accepted` · 2026-06-30
- [Tenant MCP Servers as a Recognised Workload Class](2026-09-17-mcp-workload-class.md) — `Proposed` · 2026-09-17
- [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md) — `Accepted (Amended 2026-12-01, 2026-12-03)` · 2026-10-22

### Service Mesh, Operator & Deployment

- [Service Mesh and Network Enforcement Infrastructure](2026-03-05-service-mesh-and-network-enforcement-infrastructure.md) — `Accepted` · 2026-03-05 · Amended by [Standalone Envoy](2026-12-21-standalone-envoy.md)
- [Helm Chart Distribution and GitOps Repository Structure](2026-03-31-helm-chart-distribution-and-gitops-repository-structure.md) — `Accepted` · 2026-03-31
- [kora Kubernetes Operator](2026-03-31-orbit-kubernetes-operator.md) — `Superseded` · 2026-03-31
- [Frontend Cluster Deployment and Ingress Routing](2026-04-06-frontend-cluster-deployment-and-ingress-routing.md) — `Accepted` · 2026-04-06
- [North-South Ingress and External Service Exposure](2026-07-04-north-south-ingress-and-external-service-exposure.md) — `Accepted` · 2026-07-04
- [Install and Distribution Model: Published Charts and a Tenant-Only Operator](2026-09-04-install-and-distribution-model.md) — `Proposed (Amended 2026-10-24: Amendment 1 Accepted. Amended 2026-12-12: Amendment 2 Accepted)` · 2026-09-04 · Amended by [Chained workload traffic capture](2026-12-21-chained-workload-capture.md)
- [Enforcement Sidecar Injection, Preflight and Restricted Pod Security](2026-09-04-enforcement-sidecar-injection-and-preflight.md) — `Accepted (Amended 2026-10-02, 2026-10-12)` · 2026-09-04 · Amended by [Chained workload traffic capture](2026-12-21-chained-workload-capture.md)
- [Database Migrations](2026-09-10-database-migrations.md) — `Proposed` · 2026-09-10
- [Agent Pod Egress Lockdown](2026-09-30-agent-pod-egress-lockdown.md) — `Accepted (Amended 2026-11-22: Amendment 1 Accepted)` · 2026-09-30
- [Declarative Resources](2026-10-24-declarative-resources.md) — `Accepted (Amended 2026-12-01)` · 2026-10-24
- [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) — `Accepted (Amended 2026-12-03, Slack connection adapter non-goal superseded in part 2026-12-05)` · 2026-12-01
- [Plane Integration](2026-12-02-plane-integration.md) — `Accepted` · 2026-12-02
- [GitLab Integration](2026-12-03-gitlab-integration.md) — `Accepted` · 2026-12-03
- [Atlassian Integration](2026-12-03-atlassian-integration.md) — `Accepted` · 2026-12-03
- [SPIRE attestation with kora traffic capture](2026-12-22-spire-attestation-with-kora-capture.md) — `Accepted` · 2026-12-22
- [Standalone workload identity](2026-12-21-standalone-workload-identity.md) — `Accepted` · 2026-12-21
- [Standalone Envoy for authenticated traffic](2026-12-21-standalone-envoy.md) — `Accepted` · 2026-12-21
- [Chained workload traffic capture](2026-12-21-chained-workload-capture.md) — `Accepted` · 2026-12-21

### Frontend & Design System

- [Frontend Scaffolding and Toolchain](2026-03-17-frontend-scaffolding-and-toolchain.md) — `Accepted` · 2026-03-17
- [Hades Frontend Design System](2026-03-25-terra-frontend-design-system.md) — `Accepted` · 2026-03-25
- [Hades Versioning and Theme Surface Manifest](2026-10-11-hades-versioning-and-theme-surface-manifest.md) — `Accepted` · 2026-10-11
- [Hades Delivery to External Consumers](2026-10-11-hades-delivery-to-external-consumers.md) — `Accepted` · 2026-10-11
- [White-labelling Theme](2026-10-12-white-labelling-theme.md) — `Accepted` · 2026-10-12
- [Frontend Component Consolidation](2026-05-04-frontend-component-consolidation.md) — `Accepted` · 2026-05-04
- [Hades Design System Hardening](2026-05-04-terra-design-system-hardening.md) — `Accepted` · 2026-05-04
- [Semantic HTML Consolidation — Unconditional Ban on header, article, nav, aside, footer](2026-05-04-semantic-html-consolidation.md) — `Accepted` · 2026-05-04
- [Frontend Test Strategy and Toolchain](2026-05-08-frontend-test-strategy-and-toolchain.md) — `Accepted` · 2026-05-08
- [Nav Cleanup and Live Dashboard](2026-06-19-nav-cleanup-and-live-dashboard.md) — `Accepted (live dashboard superseded in part 2026-11-25)` · 2026-06-19
- [Mobile & Tablet Responsive Design](2026-06-19-mobile-responsive-design.md) — `Accepted` · 2026-06-19
- [Profile Page Architecture](2026-05-13-profile-page-architecture.md) — `Proposed (page composition superseded in part 2026-12-01)` · 2026-05-13

## All ADRs (chronological)

| Date | Decision | Status | Former # |
|------|----------|--------|----------|
| 2026-02-16 | [Language and Framework Selection (Go & Next.js)](2026-02-16-language-and-framework-selection.md) | Accepted | 0002 |
| 2026-02-16 | [Monorepo Technology Stack](2026-02-16-monorepo-technology-stack.md) | Accepted | 0001 |
| 2026-02-17 | [Controller-Based HTTP Routing with Stdlib ServeMux](2026-02-17-controller-based-http-routing.md) | Accepted | 0005 |
| 2026-02-17 | [OTEL-Compatible Dependency-Injected Logging](2026-02-17-dependency-injected-logging.md) | Accepted | 0004 |
| 2026-02-17 | [Repository Pattern and Code Organization](2026-02-17-repository-pattern-and-code-organization.md) | Accepted | 0003 |
| 2026-02-18 | [YAML File-Based Configuration with Typed Generic Loader](2026-02-18-yaml-file-based-configuration.md) | Accepted (Amended 2026-10-06) | 0006 |
| 2026-03-03 | [Database Infrastructure Layer](2026-03-03-database-infrastructure-layer.md) | Accepted | 0007 |
| 2026-03-05 | [Agent Execution Flow Patterns & Delegation](2026-03-05-agent-execution-flow-patterns-and-delegation.md) | Accepted | 0009 |
| 2026-03-05 | [Credential-Aware Outbound Gateway](2026-03-05-credential-aware-outbound-gateway.md) | Superseded | 0012 |
| 2026-03-05 | [MCP Server Registration, Deployment, and Governance](2026-03-05-mcp-server-registration-deployment-and-governance.md) | Accepted | 0013 |
| 2026-03-05 | [Scope-Gated Tool Exposure via MCP](2026-03-05-scope-gated-tool-exposure-via-mcp.md) | Accepted | 0014 |
| 2026-03-05 | [Service Mesh and Network Enforcement Infrastructure](2026-03-05-service-mesh-and-network-enforcement-infrastructure.md) | Accepted | 0015 |
| 2026-03-05 | [SPIFFE/SPIRE Workload Attestation](2026-03-05-spiffe-spire-workload-attestation.md) | Accepted | 0010 |
| 2026-03-05 | [Unified Identity Model](2026-03-05-unified-identity-model.md) | Accepted | 0008 |
| 2026-03-05 | [Universal Gateway as Policy Enforcement Point](2026-03-05-universal-gateway-policy-enforcement.md) | Accepted | 0011 |
| 2026-03-10 | [Local Development Environment](2026-03-10-local-development-environment.md) | Superseded | 0016 |
| 2026-03-16 | [OIDC Provider Abstraction and Local Identity Provider](2026-03-16-oidc-provider-abstraction-and-local-identity-provider.md) | Accepted | 0017 |
| 2026-03-17 | [Dynamic SPIFFE Identity Grants and Tenant Isolation](2026-03-17-dynamic-spiffe-identity-grants-and-tenant-isolation.md) | Accepted | 0018 |
| 2026-03-17 | [Frontend Scaffolding and Toolchain](2026-03-17-frontend-scaffolding-and-toolchain.md) | Accepted | 0019 |
| 2026-03-19 | [Multi-Service Backend Deployment Structure](2026-03-19-multi-service-backend-deployment-structure.md) | Accepted (Amended 2026-09-10, 2026-12-09) | 0020 |
| 2026-03-21 | [Envoy ext_proc Sidecar for Transparent Platform Token Injection](2026-03-21-envoy-ext-proc-sidecar-token-injection.md) | Accepted | 0021 |
| 2026-03-21 | [OpenTelemetry Observability Discipline](2026-03-21-opentelemetry-observability-discipline.md) | Accepted (Amended 2026-10-31) | 0022 |
| 2026-03-25 | [Hades Frontend Design System](2026-03-25-terra-frontend-design-system.md) | Accepted | 0021 |
| 2026-03-31 | [Helm Chart Distribution and GitOps Repository Structure](2026-03-31-helm-chart-distribution-and-gitops-repository-structure.md) | Accepted | 0027 |
| 2026-03-31 | [OIDC Client Secret Projection for Confidential Tenants](2026-03-31-oidc-client-secret-projection-for-confidential-tenants.md) | Accepted | 0029 |
| 2026-03-31 | [kora Kubernetes Operator](2026-03-31-orbit-kubernetes-operator.md) | Superseded | 0028 |
| 2026-03-31 | [Tenant Registration and OIDC Provider Binding](2026-03-31-tenant-registration-and-oidc-provider-binding.md) | Accepted | 0026 |
| 2026-04-01 | [Anthropic Zero-Translation Path](2026-04-01-anthropic-zero-translation-path.md) | Accepted (Amended 2026-10-07) | 0025 |
| 2026-04-01 | [Browser-Based Authentication Flow and BFF Session Architecture](2026-04-01-browser-auth-flow-and-bff-session-architecture.md) | Accepted | 0030 |
| 2026-04-01 | [Home Realm Discovery and Email-Based Tenant Routing](2026-04-01-home-realm-discovery-and-email-based-tenant-routing.md) | Accepted | 0031 |
| 2026-04-01 | [Inference Gateway Architecture](2026-04-01-inference-gateway-architecture.md) | Accepted | 0023 |
| 2026-04-01 | [Model Capability Taxonomy](2026-04-01-model-capability-taxonomy.md) | Accepted (Amended 2026-10-10) | 0032 |
| 2026-04-01 | [Provider Model Catalog and Alias Routing](2026-04-01-provider-model-catalog-and-alias-routing.md) | Accepted (Amended 2025-07-22) | 0024 |
| 2026-04-02 | [Personal Access Tokens for Inference](2026-04-02-personal-access-tokens.md) | Accepted | 0033 |
| 2026-04-06 | [Frontend Cluster Deployment and Ingress Routing](2026-04-06-frontend-cluster-deployment-and-ingress-routing.md) | Accepted | 0034 |
| 2026-04-14 | [Dynamic Route-Scope Registration](2026-04-14-dynamic-route-scope-registration.md) | Accepted (Amended 2026-10-01, 2026-12-09) | 0036 |
| 2026-04-14 | [Frontend Policy Projection via BFF](2026-04-14-frontend-policy-projection.md) | Accepted | 0037 |
| 2026-04-14 | [Policy Gateway and Authorisation Model](2026-04-14-policy-gateway-and-authorisation-model.md) | Accepted (Amended 2026-11-08, 2026-12-09) | 0035 |
| 2026-04-15 | [Policy Administration Dashboard](2026-04-15-policy-administration-dashboard.md) | Accepted (Amended 2026-10-22, 2026-12-09) | 0038 |
| 2026-04-17 | [Inference Usage Logs](2026-04-17-inference-usage-logs.md) | Accepted | 0040 |
| 2026-04-17 | [Virtual Model Catalog and Platform Routing](2026-04-17-virtual-model-catalog-and-platform-routing.md) | Accepted | 0039 |
| 2026-04-19 | [PAT Scope Assignment via Explicit Grants](2026-04-19-pat-scope-assignment-via-explicit-grants.md) | Accepted | 0041 |
| 2026-04-19 | [User Profiles Table for Principal Attribution](2026-04-19-user-profiles-table-for-principal-attribution.md) | Accepted | 0042 |
| 2026-04-27 | [Gateway-Level OPA Enforcement for External Traffic](2026-04-27-gateway-level-opa-enforcement-for-external-traffic.md) | Accepted | 0044 |
| 2026-04-27 | [Inference Analytics: My Usage and Analytics Tabs](2026-04-27-inference-analytics.md) | Accepted (Amended 2026-07-20) | 0043 |
| 2026-05-03 | [Embeddings and Responses API Endpoints](2026-05-03-embeddings-and-responses-api-endpoints.md) | Accepted | 0045 |
| 2026-05-04 | [Frontend Component Consolidation](2026-05-04-frontend-component-consolidation.md) | Accepted | 0046 |
| 2026-05-04 | [Semantic HTML Consolidation — Unconditional Ban on header, article, nav, aside, footer](2026-05-04-semantic-html-consolidation.md) | Accepted | 0048 |
| 2026-05-04 | [Hades Design System Hardening](2026-05-04-terra-design-system-hardening.md) | Accepted | 0047 |
| 2026-05-08 | [Frontend Test Strategy and Toolchain](2026-05-08-frontend-test-strategy-and-toolchain.md) | Accepted | 0049 |
| 2026-05-11 | [Agent CLI Framework & Transform Layer](2026-05-11-agent-cli-framework-and-transform-layer.md) | Accepted (Subprocess Model superseded 2026-11-07) | 0049 |
| 2026-05-11 | [Agent Event Streaming Protocol](2026-05-11-agent-event-streaming-protocol.md) | Accepted | 0054 |
| 2026-05-11 | [Agent Execution Infrastructure](2026-05-11-agent-execution-infrastructure.md) | Accepted (Amended 2026-10-12; HPA scaling superseded in part 2026-11-10; minimum of 2 replicas and PDB minAvailable: 1 superseded in part 2026-11-21; StatefulSet, stable pod DNS and PDB superseded in part 2026-11-23) | 0051 |
| 2026-05-11 | [Agent Identity & Policy Provisioning](2026-05-11-agent-identity-and-policy-provisioning.md) | Accepted (Amended 2026-09-29) | 0057 |
| 2026-05-11 | [Agent Portal & Chat UI](2026-05-11-agent-portal-and-chat-ui.md) | Accepted | 0058 |
| 2026-05-11 | [Agent Registry & Definition Model](2026-05-11-agent-registry-and-definition-model.md) | Accepted (Amended 2026-09-29) | 0050 |
| 2026-05-11 | [Agent Workspace Model](2026-05-11-agent-workspace-model.md) | Accepted | 0055 |
| 2026-05-11 | [BYOC Agent Discovery & Observability](2026-05-11-byoc-agent-discovery-and-observability.md) | Accepted (Amended 2026-11-22; BYOC agent identity retired) | 0056 |
| 2026-05-11 | [kora-agents Route & Scope Registration](2026-05-11-orbit-agents-route-scope-registration.md) | Accepted | 0060 |
| 2026-05-11 | [kora-agents Service Architecture](2026-05-11-orbit-agents-service-architecture.md) | Accepted | 0052 |
| 2026-05-11 | [Run & Session Lifecycle](2026-05-11-run-and-session-lifecycle.md) | Accepted (Amended 2026-10-12; start budget rule superseded in part 2026-11-10) | 0053 |
| 2026-05-11 | [Sandbox Provisioning and Shell Proxy](2026-05-11-sandbox-provisioning-and-shell-proxy.md) | Accepted | 0059 |
| 2026-05-13 | [Profile Page Architecture](2026-05-13-profile-page-architecture.md) | Proposed (page composition superseded in part 2026-12-01) | — |
| 2026-06-04 | [Agents BFF Integration and Run Chat Wiring](2026-06-04-agents-bff-integration-and-run-chat-wiring.md) | Accepted | 0061 |
| 2026-06-04 | [Service-Layer Authorization for orbit-agents](2026-06-04-orbit-agents-authorization-model.md) | Accepted | 0063 |
| 2026-06-04 | [Agent Run Filesystem and Process Isolation](2026-06-04-per-session-home-isolation.md) | Accepted (Amended 2026-09-29, 2026-09-30, 2026-10-08) | 0062 |
| 2026-06-04 | [Platform-wide Scope Enforcement Middleware](2026-06-04-platform-scope-enforcement-middleware.md) | Accepted | 0064 |
| 2026-06-04 | [Codex Agent Runner](2026-06-04-codex-agent-runner.md) | Accepted (Amended 2026-09-29) | — |
| 2026-06-04 | [OpenCode Agent Runner](2026-06-04-opencode-agent-runner.md) | Accepted (Amended 2026-09-30) | — |
| 2026-06-05 | [Inference Log Detail Modal and Failure Details Capture](2026-06-05-inference-log-details.md) | Accepted | 0050 |
| 2026-06-05 | [LLM Cost Tracking: Pricing Pipeline, Budget Enforcement, and Quota Roles](2026-06-05-llm-cost-tracking.md) | Accepted (Decision 5 superseded 2026-06-10) | — |
| 2026-06-06 | [JIT Credential Brokering via a Per-Tenant Egress Gateway](2026-06-06-jit-credential-brokering-egress-gateway.md) | Proposed (Amended 2026-10-27: Amendment 6 Accepted; Amendment 5 repository ID rejection superseded 2026-11-15; Amendment 4 GraphQL classification superseded 2026-11-15; Amended 2026-12-01; Amended 2026-12-07) | 0065 |
| 2026-06-10 | [Budget Model Redesign: Inline JSONB on Roles/Grants, MAX Resolution, Per-Category Spend](2026-06-10-budget-model-redesign.md) | Proposed | — |
| 2026-06-10 | [Budget Enforcement Corrections: Canonical Spend Counter, Request-Time Role Enforcement, All Principal Types, and the Budgets Management Surface](2026-06-10-budget-enforcement-corrections-and-budgets-page.md) | Proposed | — |
| 2026-06-10 | [Hierarchical Budget Enforcement: Windows, Pools, Tenant Caps, and Per-Run Limits](2026-06-10-hierarchical-budget-enforcement.md) | Proposed | — |
| 2026-06-14 | [Agent Sandbox Toolchain and Connectivity Environments](2026-06-14-agent-sandbox-toolchain-and-connectivity-environments.md) | Superseded by [sandbox-environments](2026-10-03-sandbox-environments.md) | — |
| 2026-06-12 | [K8s Manifest Field Overrides via Environment Variables](2026-06-12-k8s-manifest-overrides-via-env-vars.md) | Superseded by [manifest-patches-configmap](2026-09-15-manifest-patches-configmap.md) | — |
| 2026-06-15 | [Role-Budget Attribution for Non-Interactive Credentials](2026-06-15-role-budget-attribution-for-non-interactive-credentials.md) | Accepted | — |
| 2026-06-17 | [Agent Triggers and Webhook Ingestion](2026-06-17-agent-triggers-and-webhook-ingestion.md) | Accepted (Decision item 3 superseded in part 2026-09-29; Amended 2026-10-31; GitHub adapter location and API-created GitHub sources superseded in part 2026-12-01) | — |
| 2026-06-19 | [Provider Error Visibility in the Inference Gateway](2026-06-19-provider-error-visibility.md) | Accepted | — |
| 2026-06-19 | [Nav Cleanup and Live Dashboard](2026-06-19-nav-cleanup-and-live-dashboard.md) | Accepted (live dashboard superseded in part 2026-11-25) | — |
| 2026-06-19 | [Mobile & Tablet Responsive Design](2026-06-19-mobile-responsive-design.md) | Accepted | — |
| 2026-06-19 | [Run Task Summarization](2026-06-19-run-task-summarization.md) | Accepted | — |
| 2026-06-20 | [Trigger Deliveries: Client-Side Status Filter and Inline Payload Excerpt](2026-06-20-trigger-deliveries-filter.md) | Superseded by [trigger-deliveries-keyset-pagination](2026-10-07-trigger-deliveries-keyset-pagination.md) | — |
| 2026-06-20 | [Extended Trigger Types and an Operable Delivery Pipeline](2026-06-20-extended-trigger-types.md) | Accepted (field map, empty event_type rule and declared event types superseded 2026-09-29) | — |
| 2026-06-22 | [Model Cost Visibility: Pricing on the Models Page and Virtual Models Catalog](2026-06-22-model-cost-visibility.md) | Accepted | — |
| 2026-06-23 | [Agent Token Breakdown and Spend Card](2026-06-23-agent-token-breakdown-and-spend-card.md) | Accepted (Amended 2026-10-06) | — |
| 2026-07-04 | [North-South Ingress and External Service Exposure](2026-07-04-north-south-ingress-and-external-service-exposure.md) | Accepted | — |
| 2026-07-06 | [Kubernetes Connection — `kubernetes` Adapter and Per-Connection Gateway CA Trust](2026-07-06-kubernetes-connection-bearer-adapter-and-gateway-ca-trust.md) | Proposed | — |
| 2026-07-17 | [Agent Builder](2026-07-17-agent-builder.md) | Accepted | — |
| 2026-07-17 | [Agent Detail Configuration and the Shared Builder Motif](2026-07-17-agent-detail-configuration.md) | Accepted | — |
| 2026-07-17 | [Motif Component Promotion into Hades](2026-07-17-motif-component-promotion.md) | Accepted | — |
| 2026-07-22 | [Connection Scope Qualifiers — Grant-Time Resource Scoping for Connectors](2026-07-22-connection-scope-qualifiers.md) | Accepted | — |
| 2026-07-22 | [GitHub Connection — Category-Scoped Actions, Repository Qualifiers, and Down-Scoped Token Minting](2026-07-22-github-connection-category-scoped-actions.md) | Accepted (Decisions A, B, C and D superseded 2026-11-15) | — |
| 2026-07-23 | [Delegated Agent Identity](2026-07-23-delegated-agent-identity.md) | Accepted | — |
| 2026-07-28 | [OAuth2 Web-Redirect Clients: GitOps Pre-Registration via an OAuthClient CRD](2026-07-28-oauth2-web-redirect-clients.md) | Accepted | — |
| 2026-08-03 | [Hades Wizard Component](2026-08-03-terra-wizard-component.md) | Proposed | — |
| 2026-08-17 | [Agent Skills](2026-08-17-agent-skills.md) | Accepted, amended by Skill Bundles | — |
| 2026-09-06 | [Owner References for Agents and Sandboxes](2026-09-06-owner-references-for-agents-and-sandboxes.md) | Proposed | — |
| 2026-06-29 | [MCP Server Registration & Introspection](2026-06-29-mcp-server-registration-and-introspection.md) | Accepted (Amended 2026-11-02) | — |
| 2026-07-24 | [Non-Token Model Pricing: Full Cost Dimension Pipeline](2026-07-24-non-token-model-pricing.md) | Accepted | — |
| 2026-06-29 | [MCP / Tool Gateway](2026-06-29-mcp-tool-gateway.md) | Accepted | — |
| 2026-06-29 | [MCP OAuth Authentication Model](2026-06-29-mcp-oauth-authentication.md) | Accepted | — |
| 2026-06-30 | [kora MCP — Platform Management MCP Server](2026-06-30-orbit-mcp.md) | Accepted | — |
| 2026-07-04 | [North-South Ingress and External Service Exposure](2026-07-04-north-south-ingress-and-external-service-exposure.md) | Accepted | — |
| 2026-07-10 | [Kubernetes-Only Local Development](2026-07-10-kubernetes-only-local-development.md) | Accepted (Amended 2026-12-09) | — |
| 2026-06-19 | [Multi-Account AWS Bedrock Support](2026-06-19-multi-account-bedrock.md) | Superseded by [crd-inference-providers](2026-10-01-crd-inference-providers.md) | — |
| 2026-07-21 | [Alertmanager Webhook Adapter](2026-07-21-alertmanager-webhook-adapter.md) | Accepted (curated fields and sub-decision 3 superseded in part 2026-09-29) | — |
| 2026-07-21 | [CI Pipeline and Local Build Parallelisation](2026-07-21-ci-pipeline-and-local-build-parallelisation.md) | Accepted | — |
| 2026-09-04 | [Install and Distribution Model: Published Charts and a Tenant-Only Operator](2026-09-04-install-and-distribution-model.md) | Proposed (Amended 2026-10-24: Amendment 1 Accepted. Amended 2026-12-12: Amendment 2 Accepted) | — |
| 2026-09-04 | [Enforcement Sidecar Injection, Preflight and Restricted Pod Security](2026-09-04-enforcement-sidecar-injection-and-preflight.md) | Accepted (Amended 2026-10-02, 2026-10-12) | — |
| 2026-09-10 | [Database Migrations](2026-09-10-database-migrations.md) | Proposed | — |
| 2026-09-15 | [Config-Driven Kustomize Manifest Patches for orbit-agents](2026-09-15-manifest-patches-configmap.md) | Accepted (HPA patch target superseded in part 2026-11-10) | — |
| 2026-09-16 | [First-Class Customisation Points for Provisioned Agent Workloads](2026-09-16-first-class-workload-placement.md) | Accepted (Amended 2026-10-29) | — |
| 2026-09-17 | [Tenant MCP Servers as a Recognised Workload Class](2026-09-17-mcp-workload-class.md) | Proposed | — |
| 2026-09-18 | [Authenticated Sandbox Exec and Runner Isolation Parity](2026-09-18-sandbox-exec-trust-boundary.md) | Accepted (Amended 2026-10-31: Amendment 1 Accepted) | — |
| 2026-09-18 | [Trace Propagation into the Claude Code Agent Runtime](2026-09-18-agent-runtime-trace-propagation.md) | Accepted (Amended 2026-10-31, 2026-12-08, 2026-12-15) | — |
| 2026-09-18 | [Telemetry Collector as a Declared Platform Destination](2026-09-18-telemetry-collector-platform-destination.md) | Accepted | — |
| 2026-09-28 | [Trigger Payload Templating](2026-09-28-trigger-payload-templating.md) | Accepted | — |
| 2026-09-29 | [GitHub GraphQL Authorised by the Granular Actions of Selected Fields](2026-09-29-github-graphql-field-classification.md) | Superseded by [github-connector-route-coverage](2026-11-15-github-connector-route-coverage.md) | — |
| 2026-09-29 | [Run Activity Events](2026-09-29-run-activity-events.md) | Accepted | — |
| 2026-09-29 | [Agent Run Guardrails](2026-09-29-agent-run-guardrails.md) | Accepted (Amended 2026-09-30) | — |
| 2026-09-30 | [Agent Pod Egress Lockdown](2026-09-30-agent-pod-egress-lockdown.md) | Accepted (Amended 2026-11-22: Amendment 1 Accepted) | — |
| 2026-10-01 | [CRD-Driven Inference Providers](2026-10-01-crd-inference-providers.md) | Accepted (Amended 2026-10-02) | — |
| 2026-10-03 | [Sandbox Environments](2026-10-03-sandbox-environments.md) | Accepted (Amended 2026-10-08) | — |
| 2026-10-06 | [Rendered Service Config Files](2026-10-06-rendered-service-config-files.md) | Accepted | — |
| 2026-10-07 | [Bundled Sandbox Images](2026-10-07-bundled-sandbox-images.md) | Accepted | — |
| 2026-10-07 | [Trigger Deliveries: Keyset Pagination, Server Status Filter and Trigger Stats](2026-10-07-trigger-deliveries-keyset-pagination.md) | Accepted | — |
| 2026-10-08 | [Sandbox Workspace Mount](2026-10-08-sandbox-workspace-mount.md) | Accepted | — |
| 2026-10-10 | [Decision Models and the System One API](2026-10-10-systemone-decision-models.md) | Accepted | — |
| 2026-10-11 | [Hades Versioning and Theme Surface Manifest](2026-10-11-hades-versioning-and-theme-surface-manifest.md) | Accepted | — |
| 2026-10-11 | [Hades Delivery to External Consumers](2026-10-11-hades-delivery-to-external-consumers.md) | Accepted | — |
| 2026-10-12 | [Run Scheduling](2026-10-12-run-scheduling.md) | Accepted (superseded in part by Demand-Driven Agent Scaling 2026-11-10 and 2026-11-21, and by Agent Cold Tier 2026-11-23) | — |
| 2026-10-12 | [White-labelling Theme](2026-10-12-white-labelling-theme.md) | Accepted | — |
| 2026-10-13 | [Trigger Fire Coalescing](2026-10-13-trigger-fire-coalescing.md) | Accepted | — |
| 2026-10-15 | [Same-Host Connection Selection in the Egress Gateway](2026-10-15-same-host-connection-selection.md) | Accepted (qualified-grants lookup rule superseded 2026-11-15, Amended 2026-12-01) | — |
| 2026-10-19 | [Trigger Routing](2026-10-19-trigger-routing.md) | Accepted | — |
| 2026-10-19 | [Explain GitHub's Workflow-File Push Refusal at the Egress Gateway](2026-10-19-workflow-push-refusal-message.md) | Accepted (repo:write opt-in superseded 2026-11-15) | — |
| 2026-10-20 | [Chat Command Triggers](2026-10-20-chat-command-triggers.md) | Accepted (Slack source creation and app manifest superseded in part 2026-12-01, chat acknowledgement and Slack credentials connection non-goals superseded in part 2026-12-05) | — |
| 2026-10-20 | [Non-Text Model Discovery on Compatible Providers](2026-10-20-compatible-non-text-model-discovery.md) | Accepted | — |
| 2026-10-20 | [Per-Run Cost on the Run Record](2026-10-20-run-cost-on-run-record.md) | Proposed | — |
| 2026-10-19 | [Repository Id Owner Selection in the Egress Gateway](2026-10-19-repository-id-owner-selection.md) | Accepted | — |
| 2026-10-20 | [Actions Results Receiver Classification](2026-10-20-actions-results-receiver-classification.md) | Accepted (actions:read classification superseded 2026-11-15) | — |
| 2026-10-22 | [MCP Server Static Credentials](2026-10-22-mcp-server-static-credentials.md) | Accepted (Amended 2026-12-01, 2026-12-03) | — |
| 2026-10-24 | [Declarative Resources](2026-10-24-declarative-resources.md) | Accepted (Amended 2026-12-01) | — |
| 2026-10-26 | [Tenant Claim Binding and Shared Email Domains](2026-10-26-tenant-claim-binding-and-shared-email-domains.md) | Accepted (Amended 2026-11-04) | — |
| 2026-10-26 | [Release Asset Downloads Without Connection Selection](2026-10-26-release-asset-downloads-without-connection-selection.md) | Proposed (release-assets fallback superseded 2026-11-15) | — |
| 2026-10-27 | [Generic Webhook Source](2026-10-27-generic-webhook-source.md) | Accepted (config editing after create superseded in part 2026-11-23: attribution is editable) | — |
| 2026-10-31 | [One Trace per Agent Run](2026-10-31-one-trace-per-run.md) | Accepted (Amended 2026-11-01) | — |
| 2026-11-03 | [Run Outcome and Duration Metrics](2026-11-03-run-outcome-and-duration-metrics.md) | Accepted | — |
| 2026-11-03 | [Agent Attribution on Model and Harness Spans](2026-11-03-agent-attribution-on-spans.md) | Accepted | — |
| 2026-11-04 | [Tenant Switching](2026-11-04-tenant-switching.md) | Accepted | — |
| 2026-11-06 | [Policy Bundle Grants Index](2026-11-06-policy-bundle-grants-index.md) | Accepted (Amended 2026-11-26) | — |
| 2026-11-06 | [Event Spine](2026-11-06-event-spine.md) | Accepted (Amended 2026-11-25; internal stream callers and filters. Amended 2026-12-07) | — |
| 2026-11-07 | [ACP as the Single Agent Harness Protocol](2026-11-07-acp-agent-harness-protocol.md) | Accepted | — |
| 2026-11-07 | [Run Sources](2026-11-07-run-sources.md) | Accepted (Amended 2026-12-07) | — |
| 2026-11-08 | [StartRun Idempotent on Trigger Delivery](2026-11-08-start-run-idempotent-on-delivery.md) | Accepted | — |
| 2026-11-09 | [Demand-Driven Agent Scaling](2026-11-09-demand-driven-agent-scaling.md) | Accepted (Amended 2026-11-22; StatefulSet replicas, surge partition and per-agent PDB superseded in part 2026-11-23) | — |
| 2026-11-11 | [Run Page Record: Message Senders, Trigger Event Summaries and Budget Stops](2026-11-11-run-page-record.md) | Accepted (generic webhook summary superseded in part 2026-11-23, Amended 2026-12-01) | — |
| 2026-11-11 | [API Key Connection Adapter](2026-11-11-apikey-connection-adapter.md) | Accepted (Amended 2026-12-03) | — |
| 2026-11-15 | [GitHub Connector Coverage of the GitHub API](2026-11-15-github-connector-route-coverage.md) | Accepted | — |
| 2026-11-19 | [Graders](2026-11-19-graders.md) | Proposed | — |
| 2026-11-22 | [Agent Cold Tier](2026-11-22-agent-cold-tier.md) | Accepted (Amended 2026-11-24; disruption protection only while a run holds a pod. Amended 2026-11-29; pool pods at full size) | — |
| 2026-11-23 | [Generic Webhook Attribution](2026-11-23-generic-webhook-attribution.md) | Accepted | — |
| 2026-11-25 | [Runs List Live Stream](2026-11-25-runs-list-live-stream.md) | Accepted (Amended 2026-11-26) | — |
| 2026-11-26 | [Chat Page](2026-11-26-chat-page.md) | Accepted | — |
| 2026-11-26 | [Skill Bundles](2026-11-26-skill-bundles.md) | Accepted | — |
| 2026-11-27 | [Message Sender Header](2026-11-27-message-sender-header.md) | Accepted (Amended 2026-12-01) | — |
| 2026-12-01 | [Integrations: Contract and Projection](2026-12-01-integrations-contract-and-projection.md) | Accepted (Amended 2026-12-03, Slack connection adapter non-goal superseded in part 2026-12-05) | — |
| 2026-12-01 | [Integration Account Links and Run Attribution](2026-12-01-integration-account-links-and-run-attribution.md) | Accepted (Amended 2026-12-02) | — |
| 2026-12-02 | [Plane Integration](2026-12-02-plane-integration.md) | Accepted | — |
| 2026-12-02 | [kora MCP Response Cap and Compact Defaults](2026-12-02-mcp-response-cap-and-compact-defaults.md) | Accepted | — |
| 2026-12-03 | [GitLab Integration](2026-12-03-gitlab-integration.md) | Accepted | — |
| 2026-12-03 | [Atlassian Integration](2026-12-03-atlassian-integration.md) | Accepted | — |
| 2026-12-05 | [Integration Feedback](2026-12-05-integration-feedback.md) | Accepted (Amended 2026-12-11) | — |
| 2026-12-07 | [Run Linking](2026-12-07-run-linking.md) | Accepted | — |
| 2026-12-09 | [Merge policy-gateway into the policy-service Binary](2026-12-09-merge-policy-gateway-into-policy-service.md) | Accepted | — |
| 2026-12-09 | [Run policy-service at Two Replicas with Shared Bundle State](2026-12-09-policy-service-replicas-shared-bundle-state.md) | Accepted | — |
| 2026-12-11 | [Run Chain View](2026-12-11-run-chain-view.md) | Accepted | — |
| 2026-12-14 | [Skill and Bundle Usage](2026-12-14-skill-usage.md) | Accepted | — |
| 2026-12-16 | [Inference protocol compatibility](2026-12-16-inference-protocol-compatibility.md) | Accepted | — |
| 2026-12-17 | [Console settings](2026-12-17-console-settings.md) | Accepted | — |
| 2026-12-21 | [Chained workload traffic capture](2026-12-21-chained-workload-capture.md) | Accepted | — |
| 2026-12-21 | [Standalone Envoy for authenticated traffic](2026-12-21-standalone-envoy.md) | Accepted | — |
| 2026-12-21 | [Standalone workload identity](2026-12-21-standalone-workload-identity.md) | Accepted | — |
| 2026-12-22 | [SPIRE attestation with kora traffic capture](2026-12-22-spire-attestation-with-kora-capture.md) | Accepted | — |
| — | [User App Preferences](2026-05-08-user-app-preferences.md) | Proposed | 0061 |
