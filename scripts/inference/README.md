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
