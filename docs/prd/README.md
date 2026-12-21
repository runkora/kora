# Product Requirements Documents

PRDs capture the problem, user needs, and solution approach for a feature **before** the technical design (which lives in one or more [ADRs](../adr/README.md)). See the [contributing workflow](../../CONTRIBUTING.md) for how PRDs and ADRs fit together. New PRDs start from [`template.md`](template.md).

| PRD | Status | Primary ADR(s) |
|-----|--------|----------------|
| [Agent Control Plane](agent-control-plane.md) | Implemented | [orbit-agents-service-architecture](../adr/2026-05-11-orbit-agents-service-architecture.md), [run-and-session-lifecycle](../adr/2026-05-11-run-and-session-lifecycle.md), [agent-registry-and-definition-model](../adr/2026-05-11-agent-registry-and-definition-model.md) |
| [Agent Builder](agent-builder.md) | Implemented | [agent-builder](../adr/2026-07-17-agent-builder.md) |
| [Agent Skills](agent-skills.md) | Approved | [agent-skills](../adr/2026-08-17-agent-skills.md) |
| [Delegated Agent Identity](delegated-agent-identity.md) | Draft | TBD |
| [Install and Distribution](install-and-distribution.md) | In Review | [install-and-distribution-model](../adr/2026-09-04-install-and-distribution-model.md), [enforcement-sidecar-injection-and-preflight](../adr/2026-09-04-enforcement-sidecar-injection-and-preflight.md) |
| [Standalone workload identity and enforcement](standalone-workload-identity-and-enforcement.md) | Approved | [chained-workload-capture](../adr/2026-12-21-chained-workload-capture.md), [standalone-envoy](../adr/2026-12-21-standalone-envoy.md), [standalone-workload-identity](../adr/2026-12-21-standalone-workload-identity.md) |
| [OAuth2 Web-Redirect Clients](oauth2-web-redirect-clients.md) | Approved | [oauth2-web-redirect-clients](../adr/2026-07-28-oauth2-web-redirect-clients.md) |
| [Codex and OpenCode Agent Runners](codex-opencode-agent-runners.md) | Implemented | [codex-agent-runner](../adr/2026-06-04-codex-agent-runner.md), [opencode-agent-runner](../adr/2026-06-04-opencode-agent-runner.md), [acp-agent-harness-protocol](../adr/2026-11-07-acp-agent-harness-protocol.md) |
| [Run Task Summarization](run-task-summarization.md) | Approved | [run-task-summarization](../adr/2026-06-19-run-task-summarization.md) |
| [Agent Triggers](agent-webhook-triggers.md) | Draft | [agent-triggers-and-webhook-ingestion](../adr/2026-06-17-agent-triggers-and-webhook-ingestion.md) |
| [Extended Trigger Types](extended-trigger-types.md) | Implemented | [extended-trigger-types](../adr/2026-06-20-extended-trigger-types.md) |
| [Trigger Deliveries Filter and Event Detail](trigger-deliveries-filter.md) | Approved | [trigger-deliveries-filter](../adr/2026-06-20-trigger-deliveries-filter.md) |
| [Trigger Payload Templating](trigger-payload-templating.md) | Implemented | [trigger-payload-templating](../adr/2026-09-28-trigger-payload-templating.md) |
| [Trigger Routing](trigger-routing.md) | Approved | [trigger-routing](../adr/2026-10-19-trigger-routing.md) |
| [Chat Command Triggers](chat-command-triggers.md) | Approved | [chat-command-triggers](../adr/2026-10-20-chat-command-triggers.md) |
| [Generic Webhook Source](generic-webhook-source.md) | Implemented | [generic-webhook-source](../adr/2026-10-27-generic-webhook-source.md) |
| [Generic Webhook Attribution](generic-webhook-attribution.md) | Implemented | [generic-webhook-attribution](../adr/2026-11-23-generic-webhook-attribution.md) |
| [Run Linking](run-linking.md) | Approved (Amended 2026-12-11) | [run-linking](../adr/2026-12-07-run-linking.md), [run-chain-view](../adr/2026-12-11-run-chain-view.md) |
| [Agent Token Breakdown and Spend Card](agent-token-breakdown-and-spend-card.md) | Approved | [agent-token-breakdown-and-spend-card](../adr/2026-06-23-agent-token-breakdown-and-spend-card.md) |
| [Credential Broker & Outbound Connections](credential-broker-and-outbound-connections.md) | Draft | [jit-credential-brokering-egress-gateway](../adr/2026-06-06-jit-credential-brokering-egress-gateway.md) |
| [Kubernetes Connection](kubernetes-connection.md) | Draft | [jit-credential-brokering-egress-gateway](../adr/2026-06-06-jit-credential-brokering-egress-gateway.md) |
| [Inference Gateway](inference-gateway.md) | Implemented | [inference-gateway-architecture](../adr/2026-04-01-inference-gateway-architecture.md), [provider-model-catalog-and-alias-routing](../adr/2026-04-01-provider-model-catalog-and-alias-routing.md), [anthropic-zero-translation-path](../adr/2026-04-01-anthropic-zero-translation-path.md) |
| [Inference protocol compatibility](inference-protocol-compatibility.md) | Approved | [inference-protocol-compatibility](../adr/2026-12-16-inference-protocol-compatibility.md) |
| [Policy Gateway](policy-gateway.md) | Implemented | [policy-gateway-and-authorisation-model](../adr/2026-04-14-policy-gateway-and-authorisation-model.md), [dynamic-route-scope-registration](../adr/2026-04-14-dynamic-route-scope-registration.md) |
| [Console settings](console-settings.md) | Implemented | [console-settings](../adr/2026-12-17-console-settings.md) |
| [Personal Access Tokens](personal-access-tokens.md) | Implemented | [personal-access-tokens](../adr/2026-04-02-personal-access-tokens.md), [pat-scope-assignment-via-explicit-grants](../adr/2026-04-19-pat-scope-assignment-via-explicit-grants.md) |
| [Browser Authentication Flow](browser-auth-flow.md) | Implemented | [browser-auth-flow-and-bff-session-architecture](../adr/2026-04-01-browser-auth-flow-and-bff-session-architecture.md), [home-realm-discovery-and-email-based-tenant-routing](../adr/2026-04-01-home-realm-discovery-and-email-based-tenant-routing.md) |
| [Tenant Switching](tenant-switching.md) | Approved | [tenant-switching](../adr/2026-11-04-tenant-switching.md) |
| [Embeddings & Responses API](embeddings-and-responses-api.md) | Implemented | [embeddings-and-responses-api-endpoints](../adr/2026-05-03-embeddings-and-responses-api-endpoints.md) |
| [Decision Models and the System One API](systemone-decision-models.md) | Approved | [systemone-decision-models](../adr/2026-10-10-systemone-decision-models.md) |
| [Inference Logs](inference-logs.md) | Implemented | [inference-usage-logs](../adr/2026-04-17-inference-usage-logs.md) |
| [Inference Log Details](inference-log-details.md) | Implemented | [inference-log-details](../adr/2026-06-05-inference-log-details.md) |
| [Inference Analytics](inference-analytics.md) | Implemented | [inference-analytics](../adr/2026-04-27-inference-analytics.md) |
| [Provider Error Visibility](provider-error-visibility.md) | Implemented | [provider-error-visibility](../adr/2026-06-19-provider-error-visibility.md) |
| [LLM Cost Tracking](llm-cost-tracking.md) | Approved | [llm-cost-tracking](../adr/2026-06-05-llm-cost-tracking.md), [budget-model-redesign](../adr/2026-06-10-budget-model-redesign.md) |
| [Budgets Page](budgets-page.md) | Draft | [budget-enforcement-corrections-and-budgets-page](../adr/2026-06-10-budget-enforcement-corrections-and-budgets-page.md) |
| [Hierarchical Budgets](hierarchical-budgets.md) | Draft | [hierarchical-budget-enforcement](../adr/2026-06-10-hierarchical-budget-enforcement.md) |
| [Model Cost Visibility](model-cost-visibility.md) | Approved | [model-cost-visibility](../adr/2026-06-22-model-cost-visibility.md) |
| [MCP / Tool Gateway](mcp-tool-gateway.md) | Approved | [mcp-server-registration-and-introspection](../adr/2026-06-29-mcp-server-registration-and-introspection.md), [mcp-tool-gateway](../adr/2026-06-29-mcp-tool-gateway.md), [mcp-oauth-authentication](../adr/2026-06-29-mcp-oauth-authentication.md) |
| [kora MCP](orbit-mcp.md) | Approved | [orbit-mcp](../adr/2026-06-30-orbit-mcp.md) |
| [Hades Design System](design-system.md) | Implemented | [terra-frontend-design-system](../adr/2026-03-25-terra-frontend-design-system.md), [hades-versioning-and-theme-surface-manifest](../adr/2026-10-11-hades-versioning-and-theme-surface-manifest.md), [hades-delivery-to-external-consumers](../adr/2026-10-11-hades-delivery-to-external-consumers.md) |
| [Hades Design System Hardening](terra-design-system-hardening.md) | Implemented | [terra-design-system-hardening](../adr/2026-05-04-terra-design-system-hardening.md) |
| [Hades Reusable Wizard Flow](terra-reusable-wizard-flow.md) | In Review | [terra-wizard-component](../adr/2026-08-03-terra-wizard-component.md) |
| [Frontend Component Consolidation](frontend-component-consolidation.md) | Implemented | [frontend-component-consolidation](../adr/2026-05-04-frontend-component-consolidation.md) |
| [Semantic HTML Consolidation](semantic-html-consolidation.md) | Implemented | [semantic-html-consolidation](../adr/2026-05-04-semantic-html-consolidation.md) |
| [Frontend Test Strategy](frontend-test-strategy.md) | Implemented | [frontend-test-strategy-and-toolchain](../adr/2026-05-08-frontend-test-strategy-and-toolchain.md) |
| [Nav Cleanup and Live Dashboard](nav-cleanup-and-live-dashboard.md) | Approved | [nav-cleanup-and-live-dashboard](../adr/2026-06-19-nav-cleanup-and-live-dashboard.md) |
| [Mobile & Tablet Responsive Design](mobile-responsive-design.md) | Approved | [mobile-responsive-design](../adr/2026-06-19-mobile-responsive-design.md) |
| [Multi-Account AWS Bedrock Support](multi-account-bedrock.md) | Approved | [multi-account-bedrock](../adr/2026-06-19-multi-account-bedrock.md) |
| [CRD-Driven Inference Providers](crd-inference-providers.md) | Approved | [crd-inference-providers](../adr/2026-10-01-crd-inference-providers.md) |
| [Non-Token Model Pricing](non-token-model-pricing.md) | Approved | [non-token-model-pricing](../adr/2026-07-24-non-token-model-pricing.md) |
| [Sandbox Environments](sandbox-environments.md) | Approved | [sandbox-environments](../adr/2026-10-03-sandbox-environments.md) |
| [Declarative Resources](declarative-resources.md) | Implemented | [declarative-resources](../adr/2026-10-24-declarative-resources.md) |
| [Bundled Sandbox Images](bundled-sandbox-images.md) | Approved | [bundled-sandbox-images](../adr/2026-10-07-bundled-sandbox-images.md) |
| [Prometheus Metrics Endpoints](prometheus-metrics-endpoints.md) | Approved | [prometheus-metrics-endpoints](../adr/2026-10-06-prometheus-metrics-endpoints.md) |
| [Profile Page](profile-page.md) | Draft | [profile-page-architecture](../adr/2026-05-13-profile-page-architecture.md), [integration-account-links-and-run-attribution](../adr/2026-12-01-integration-account-links-and-run-attribution.md) |
| [User App Preferences](user-app-preferences.md) | Approved | [user-app-preferences](../adr/2026-05-08-user-app-preferences.md) |
| [White-labelling](white-labelling.md) | Approved | [white-labelling-theme](../adr/2026-10-12-white-labelling-theme.md) |
| [Run Tracing](run-tracing.md) | Approved | [one-trace-per-run](../adr/2026-10-31-one-trace-per-run.md) |
| [Event Spine](event-spine.md) | Approved | [event-spine](../adr/2026-11-06-event-spine.md) |
| [Run Page](run-page.md) | Approved | [run-page-record](../adr/2026-11-11-run-page-record.md) |
| [Graders](graders.md) | In Review | [graders](../adr/2026-11-19-graders.md) |
| [Runs Tab](runs-tab.md) | Approved | [runs-list-live-stream](../adr/2026-11-25-runs-list-live-stream.md) |
| [Chat Page](chat-page.md) | Approved | [chat-page](../adr/2026-11-26-chat-page.md) |
| [Integrations](integrations.md) | Approved | [integrations-contract-and-projection](../adr/2026-12-01-integrations-contract-and-projection.md), [integration-account-links-and-run-attribution](../adr/2026-12-01-integration-account-links-and-run-attribution.md) |
| [Integration Providers](integration-providers.md) | Approved | [plane-integration](../adr/2026-12-02-plane-integration.md), [gitlab-integration](../adr/2026-12-03-gitlab-integration.md), [atlassian-integration](../adr/2026-12-03-atlassian-integration.md) |
| [Integration Feedback](integration-feedback.md) | Approved | [integration-feedback](../adr/2026-12-05-integration-feedback.md) |
| [Skill Bundles](skill-bundles.md) | Approved | [skill-bundles](../adr/2026-11-26-skill-bundles.md) |
| [Skill and Bundle Usage](skill-usage.md) | Approved | [skill-usage](../adr/2026-12-14-skill-usage.md) |

