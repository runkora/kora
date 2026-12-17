# Local inference conformance

These opt-in checks spend real provider tokens. Run against explicitly authorized virtual models in k3d after `make auth`. Use the public TLS certificate from the local ingress. Probes never fetch a provider credential. The API probe emits JSON lines without model output and exits nonzero on any failed assertion.

```bash
export CA_FILE="$(mktemp)"
kubectl --context k3d-kora-local -n kora-system get secret kora-gateway-tls -o jsonpath='{.data.tls\.crt}' | base64 -d > "$CA_FILE"
timeout 180 scripts/inference/probe.py --ca "$CA_FILE" anthropic/haiku --features text tools schema
CLIENT=claude scripts/inference/harness.sh anthropic/haiku
CLIENT=codex scripts/inference/harness.sh anthropic/haiku
CLIENT=opencode scripts/inference/harness.sh anthropic/haiku
rm -f "$CA_FILE"
```

Text tests use streaming and buffered responses on all three APIs. Tool probes validate the name, argument, call ID and a synthetic result on a second turn. Schema checks require a structured response. CLI probes run a separate, isolated text turn and remove temporary client state. Set OPENCODE_BIN to the installed executable if the package launcher is unavailable. For Codex, CODEX_LOOPBACK_PORT is reserved for an explicitly trusted local test relay that validates ingress TLS. Report relayed runs separately. A marker mismatch requires inspection and may reflect model behavior.

## Operations

Import [dashboard.json](dashboard.json) into Grafana and select the Prometheus data source. The cluster needs a Prometheus scrape or an OTLP collector that exports the same series names. The default local chart uses OTLP. For direct scrapes include `prometheus` in `global.metrics.exporter` and use the chart's metrics port and network policy.

The dashboard covers persisted request outcomes, retries on successful calls, p95 first upstream event and request latency, token rates and estimated hourly cost. The first event may carry metadata. It is not necessarily a visible token. Request latency ends at the usage measurement, before database persistence. The latency histogram excludes calls without a measured duration. The outcome counter includes all persisted calls. Check the status breakdown alongside latency. An interruption after the streaming response starts can still yield an HTTP 200.

Compare a failing cell with a native route on the same deployment. Verify the provider's region, profile, eligibility and retention requirements. A protocol error, timeout, missing marker and a rejected deployment are different outcomes. Check the grant has propagated before attributing a new agent's first 403 to the provider.

[The compatibility workflow](../../.github/workflows/inference.yml) runs offline fixtures and benchmarks weekly, on demand and for changes targeting the inference stack. It checks the advisory snapshot age. Review changes from `scripts/update-inference-context.sh` before committing a refresh. Live tests stay opt-in to avoid recurring provider charges.

To cover the deployed Session Manager, run `scripts/inference/session.py --ca "$CA_FILE" --framework codex --mode autonomous anthropic/haiku` before removing the certificate. The command creates a temporary local agent with only its model grants, waits 80 seconds for policy propagation, sends two synthetic turns, checks the corresponding assistant events, terminates the run and deletes the agent. Adjust `--propagation-seconds` for the configured bundle intervals. Run IDs and audit records remain in the local database. Use a fresh platform session so cleanup can authenticate. An abrupt process termination can require manual cleanup using the printed IDs.
