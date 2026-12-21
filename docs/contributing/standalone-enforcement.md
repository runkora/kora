# Test standalone workload enforcement

The [standalone enforcement PRD](../prd/standalone-workload-identity-and-enforcement.md) defines the acceptance criteria. These tests use disposable Linux amd64 k3d clusters. They require Docker, k3d, kubectl, Helm, OpenSSL and curl. Use a machine where the k3d containers can run privileged workloads. The tests never switch the default context.

## Check the primary network provider

Run each command separately. Both runs build the CNI image locally.

```bash
scripts/cluster/test-chained-capture.sh flannel
scripts/cluster/test-chained-capture.sh cilium
```

The Cilium test uses native routing, Kubernetes IPAM, kube-proxy replacement, host-only socket load balancing and a nonexclusive CNI configuration. Set `CILIUM_CHART` to an absolute path to a local chart archive for offline installation. The test checks capture again after a Cilium restart. Cloud IPAM and other kernel configurations need separate qualification.

Both tests check DNS, interception of a literal IPv4 destination, failure when the listener stops, isolation of another pod and restoration of the original provider list. A fresh protected pod must stay in initialization after removal. A fresh unrelated pod must start.

## Run the platform test

Build the chart dependencies and the local images from the checkout under test. Use a unique tag for the run.

```bash
helm dependency build charts/kora
export KORA_TEST_TAG="standalone-$(git rev-parse --short HEAD)"
for service in agents egress-gateway envoy-config events frontend identity identity-proxy \
    inference-gateway mcp migrate operator policy-service session-manager skills-service \
    slack-mcp tool-gateway triggers workload-identity
do
    REGISTRY=docker.io IMAGE_NAMESPACE=library IMAGE_TAG="$KORA_TEST_TAG" \
        docker buildx bake --load -f docker-bake.hcl -f versions.hcl "kora-$service" || break
done
scripts/cluster/test-chained-capture.sh cilium --platform
```

Set `KORA_TEST_AGENTS=2` to add two workers and exercise cross-node routing. On Cilium, the operator webhook accepts TCP 9443 from the API server identity even when the operator runs on a worker.

The platform test creates its own signing material, Postgres, Redis and Dex. It stages the capture installer before creating application pods. The chart takes ownership of those fresh test resources. Only use this procedure in the disposable test environment. A pod whose network namespace predates registration needs replacement after the installer becomes ready.

The test checks the gateway and policy bundle, provisions a tenant and starts the session manager with the injected sidecars. It seeds one agent record and submits a bind as the scheduler service account. The sandbox uses Alpine for network probes. The test checks SPIFFE issuance, token exchange, denial of a second bind, denial of an unauthorized sandbox and protection of the public trust bundle. It does not dispatch a model-backed run.

## Interpret failures

- If the installer is unavailable, verify the provider list and host binary directory on the selected workers. Cilium must allow chaining with `cni.exclusive=false`. With socket load balancing, set `socketLB.hostNamespaceOnly=true` on the provider. The installer reads the provider configuration and leaves these settings to the cluster owner.
- If a pod stops at `kora-capture-check`, check that it landed on a worker with the ready installer. The chart's capture node selector must cover every protected workload. A competing mesh must leave protected pods alone.
- If enrollment fails, inspect the issuer logs and the service account and controller of the pod. The system namespace needs a `kora-workload-issuer` Secret with the signing chain and key in `ca.crt` and `ca.key` and the issuer server chain and key in `tls.crt` and `tls.key`. The server certificate must cover `kora-workload-identity.<system namespace>.svc`. The `kora-workload-bundle` ConfigMap supplies the public trust roots in `bundle.pem`.
- If admission rejects a tenant service, check its MCP registration and explicit non-root UID. Pool and sandbox pods require disabled service account automount. Only the workload helper receives the enrollment proof.
- If the gateway responds with 403, verify OPA bundle activation before testing authentication. The gateway denies requests when it cannot obtain a decision.

The standalone chart values are in [the CI profile](../../charts/kora/ci/standalone-values.yaml). They leave NetworkPolicy enabled. The initial capture profile blocks external IPv6 and requires an IPv4 resolver. External trigger metrics scrapers and custom trigger caller lists are unsupported. The existing chart defaults still select the mesh path.
