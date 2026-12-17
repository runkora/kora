# Monitor runkora

In runkora, every service emits structured logs and OpenTelemetry traces and metrics. Metrics push over OTLP by default and can also be served for Prometheus. The console shows what runs, models and triggers are doing. The repository includes a Grafana dashboard for the inference gateway in [`scripts/inference/dashboard.json`](../../scripts/inference/dashboard.json). You send its telemetry to the observability stack you already run, and build alerts there.

## Export traces and metrics

Point kora at an OpenTelemetry collector with the chart's `global.observability` values:

```yaml
global:
  observability:
    otlpEndpoint: http://otel-collector.observability:4317
    samplingRate: "0.1"
    collectorNamespace: observability
    traceUrlTemplate: https://grafana.example.com/explore?...{trace_id}...
```

- **`otlpEndpoint`:** an OTLP gRPC endpoint, with `http://` for plaintext and `https://` for TLS. The chart passes it to every service and agent pod as `OTEL_EXPORTER_OTLP_ENDPOINT` with `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`. A component's `extraEnv` can set the standard `OTEL_EXPORTER_OTLP_*` variables instead, including `http/protobuf`.
- **`samplingRate`:** the share of traces kept, from 0 to 1. Empty keeps the production default of 0.1.
- **`collectorNamespace`:** the namespace of an in-cluster collector. kora opens egress to that namespace on the endpoint's port, and without it the default-deny policy drops the export.
- **`traceUrlTemplate`:** a trace viewer URL (e.g., a Grafana Explore URL) with `{trace_id}` where the trace ID goes. The run page links to the run's trace through it. Empty shows no link.

Runs on Claude Code export the harness's own traces, metrics and logs to the same endpoint, tagged with the run and tenant they belong to.

Every service tags its traces and metrics with `service.instance.id` set to its pod UID, plus `k8s.pod.name` and `k8s.namespace.name`. A collector keeps one series per replica.

A run is one trace, from the request or trigger fire that started it through every turn and gateway call. The run resource returns its `trace_id`. It is null when the run was not sampled. See [one trace per agent run](../adr/2026-10-31-one-trace-per-run.md).

kora propagates W3C `traceparent` headers. Export your mesh's spans to the same collector to see the proxy hop and the application span in one trace.

For a collector outside the cluster, leave `collectorNamespace` empty, add its CIDR and port to `networkPolicy.externalServices`, and register its host with the mesh in a `ServiceEntry`.

The collector is the only external host an agent pod can reach. On a shared SaaS endpoint, a prompt-injected agent could export data to an attacker's account on the same service. To prevent this, run an in-cluster collector that forwards to the external one, and point `otlpEndpoint` at it. See [agent pod egress lockdown](../adr/2026-09-30-agent-pod-egress-lockdown.md).

## Scrape metrics

Services push metrics over OTLP by default. Set `global.metrics.exporter` to `prometheus` or `prometheus,otlp` to have each kora service serve Prometheus metrics on port 9464 at `/metrics`. If you run the Prometheus Operator, turn on a `ServiceMonitor` for each service:

```yaml
global:
  metrics:
    exporter: prometheus
    scraperNamespace: monitoring
    serviceMonitor:
      enabled: true
```

The scraper must run in the mesh, in the namespace set by `scraperNamespace`. To scrape kora-triggers, add the scraper's mesh identity to `triggers.authorizationPolicy.metricsScraperPrincipals` as `ns/<namespace>/sa/<serviceaccount>`. If your Prometheus Operator selects ServiceMonitors by label, set the label in `global.metrics.serviceMonitor.additionalLabels`.

The kora operator has no ServiceMonitor. It serves controller metrics on port 8080 at `/metrics`, and its pods carry `prometheus.io/*` annotations for scrapers that discover targets that way.

| Metric | What it measures |
| --- | --- |
| `kora_<service>_http_requests_total` | Requests to each service, by route, method and status |
| `kora_<service>_http_request_duration_seconds` | Request latency for each service, by route |
| `kora_triggers_queue_depth` | Trigger deliveries waiting and claimed |
| `kora_triggers_queue_oldest_unclaimed_age_seconds` | How long the oldest waiting delivery has waited |
| `kora_triggers_auto_pauses_total` | Triggers paused after repeated failures |
| `kora_triggers_events_chain_fail_open_total` | Agent events that reached the event triggers without their run's chain, because kora-agents refused the read |
| `kora_triggers_sender_resolutions_total` | Lookups of the person behind an integration's delivery, by provider and result. The result `failed` counts lookups identity did not answer |
| `kora_inference_gateway_tokens_total` | Tokens of persisted inference usage, by provider model and token type |
| `kora_inference_gateway_cost_usd_total` | Estimated cost in USD of persisted inference usage, by provider model |
| `kora_inference_gateway_outcomes_total` | Persisted requests by dialect and outcome, including refusals |
| `kora_inference_gateway_request_seconds` | Measured request latency by dialect and outcome. Excludes unknown and sub-millisecond timings |
| `kora_inference_gateway_first_event_seconds` | Time to the first upstream stream event by dialect. This event can contain metadata |
| `kora_inference_gateway_successful_request_retries` | Additional attempts on successful requests by dialect and outcome |
| `kora_redis_available` | Whether each service can reach Redis |
| `kora_agents_runs_total` | Runs that reached a terminal state, by state and by whether a person or a trigger started them |
| `kora_agents_run_duration_seconds` | Time from run creation to its terminal state |
| `kora_agents_wake_bound_duration_seconds` | Time from the bind of a cold agent's pool pod to its first successful bound check |
| `kora_agents_wake_first_model_event_duration_seconds` | Time from the start of a cold wake to the run's first model event |
| `kora_agents_bind_refused_total` | Pool pod binds that the API server refused as forbidden or invalid |

When `kora_agents_bind_refused_total` rises, check the `kora-agent-bind` and `kora-agents-pod-updates` ValidatingAdmissionPolicies.

Policy decisions are not metrics yet. They are in the logs, traces and the console.

## Watch the inference gateway

Import [dashboard.json](../../scripts/inference/dashboard.json) into Grafana and select the Prometheus data source. The cluster needs a Prometheus scrape or an OTLP collector that exports the same series names.

The dashboard shows persisted request outcomes, retries on successful calls, p95 first upstream event and request latency, token rates and estimated hourly cost. The first event can carry metadata instead of a visible token. Request latency ends at the usage measurement, before the database write. The latency histogram excludes calls without a measured duration. The outcome counter includes all persisted calls. Read the status breakdown next to latency. A stream interrupted after the response starts can still return HTTP 200.

Check that a new agent's grant has propagated before attributing its first 403 to the provider.

[The inference workflow](../../.github/workflows/inference.yml) runs the offline fixtures and benchmarks weekly, on demand and on pull requests into `inference/` branches that change `backend/`, `scripts/inference/` or the workflow. It warns before the advisory context snapshot expires. Review changes from `scripts/update-inference-context.sh` before committing a refresh.

## Read the logs

kora logs JSON to stdout. A line logged inside a traced request carries the trace's `trace_id`. These messages are worth searching or alerting on:

| Message | Means |
| --- | --- |
| `egress denied by policy` | A request through a connection was refused by policy |
| `scope enforcement: denied` | A request was refused for a missing scope |
| `tools/call denied` | An MCP tool call was refused |
| `reaped stale runs` | Runs silent for 15 minutes, or pending for 30 minutes, were closed |
| `async provisioning failed` | An agent's workload could not be created |

## Check health

Check the kora services with `kubectl -n kora-system get pods`. Each tenant's agents and sandboxes run in its own namespace, `kora-tenant-<tenant>` by default. Each tenant keeps a `session-manager-pool` Deployment of unbound pods, and an agent's pods are pool pods bound to it with the label `app=<slug>`. Each sandbox is a pod named `sandbox-<run>`.

The resources platform teams register report whether kora accepted them:

| Resource | Healthy when |
| --- | --- |
| `KoraTenant` | Phase is `Ready` |
| `MCPServer` | Phase is `Aggregated` |
| `SandboxImage` | `Valid` is true |
| `InferenceProvider` | Phase is `Ready` |
| `Agent`, `Environment`, `PolicyRole`, `Trigger`, `TriggerSource`, `VirtualModel` | `Ready` is true |

## Watch the agent pod pool

List the unbound pool pods and an agent's bound pods:

```sh
kubectl -n kora-tenant-<tenant> get pods -l runkora.io/pool=true
kubectl -n kora-tenant-<tenant> get pods -l app=<slug>
```

A run that stays `pending` until `agents.scheduling.startBudgetSecs` (default 180) fails when no pod is ready or coming up for it. Check that the `session-manager-pool` Deployment has ready pods and that its nodes have room. See [prepare your cluster](prepare-your-cluster.md#size-the-agent-pod-pool).

## Watch runs

A run that stops early records why. `budget_exhausted` is its own state. Errors such as `sandbox_lost`, `loop_detected` or `run_stalled` appear in the run's events on its page, or through `GET /api/v1/runs/{id}/events`. A `sandbox_lost` message names the cause when the sandbox pod could not be placed or did not become ready, such as a container stuck in `PodInitializing`. kora closes an active run that records no events for 15 minutes as `run_stalled`, and a pending run after 30 minutes.

In the console, **Model Gateway** shows requests, spend, latency and error rates, with a log of every model call. **Triggers** shows each delivery and its outcome over the last 24 hours, the last 7 days or all history. **Settings** → **Access control** → **Check access** explains why a principal can or cannot reach something.
