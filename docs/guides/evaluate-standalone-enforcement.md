# Evaluate standalone enforcement on a fresh cluster

Use this path on an isolated Linux cluster to evaluate kora without running Istio or SPIRE. The [design decisions](../prd/standalone-workload-identity-and-enforcement.md#architecture-decisions) describe the trust boundary. Keep this evaluation separate from existing runs and production trust. Live migration, signing authority recovery and expiry of established streams still require qualification.

## Prepare the workers

Use Kubernetes 1.34 or later with native sidecars, validating admission policies and an IPv4 cluster resolver. Keep NetworkPolicy enforcement enabled. The worker must provide a primary CNI plugin list, writable CNI directories, `nsenter`, `iptables` and `ip6tables`. A privileged installer runs in its own namespace. Use dedicated workers for the test. A missing chained binary can affect unrelated pods on the same worker.

The chart defaults to the Cilium list at `/etc/cni/net.d/05-cilium.conflist` and the binary directory at `/opt/cni/bin`. Verify both against the node's active runtime configuration. Confirm `cni.exclusive=false` and, when using socket load balancing, `socketLB.hostNamespaceOnly=true`. The installer checks Cilium's configuration. The cluster owner controls these settings. Use the [provider tests](../contributing/standalone-enforcement.md) to check capture and rollback on a disposable cluster.

For Flannel on k3s, set `standalone.capture.confDir` to `/var/lib/rancher/k3s/agent/etc/cni/net.d`, `standalone.capture.conflist` to `10-flannel.conflist` and `standalone.capture.binDir` to `/var/lib/rancher/k3s/data/cni` after checking the node paths. The installer targets all Linux nodes by default. When setting `standalone.capture.nodeSelector`, constrain workload scheduling to the same workers.

## Provide trust and platform configuration

Create the system namespace with restricted Pod Security. Exclude the system, installer and tenant namespaces from mesh injection and ambient interception. Leave the installer namespace for the chart to create. Follow the [platform secret and database instructions](install-on-kubernetes.md#create-the-platform-secrets) with the `istio-injection=enabled` label omitted. Limit access to Secret reads, pod writes, token minting, exec and debugging to trusted administrators and controllers.

Provision a dedicated signing intermediate and a TLS server certificate covering `kora-workload-identity.kora-system.svc`. The public trust bundle must verify both chains. Keep the root private key outside the cluster. Provide these files through your secret manager or create the following resources from locally protected test files.

```bash
kubectl -n kora-system create secret generic kora-workload-issuer \
  --from-file=ca.crt --from-file=ca.key --from-file=tls.crt --from-file=tls.key
kubectl -n kora-system create configmap kora-workload-bundle --from-file=bundle.pem
```

Use the usual `kora.yaml` values for hosts, gateway HTTPS, trust domain, Postgres, Redis and their egress rules. The gateway needs its own public TLS Secret. Add the following settings in a second file named `standalone.yaml`.

```yaml
standalone:
  enabled: true
gateway:
  create: false
```

## Install in order

Use the packaged charts and matching images from the same build. Set `KORA_CHART` and `KORA_CRDS_CHART` to the chart archives. Use the same release name, namespace, profile and chart for both render and install. The first stage creates the installer resources with release metadata. Stop on conflicts and inspect the existing owner. Helm checks ownership when it installs the remaining resources.

```bash
set -euo pipefail
helm install kora-crds "$KORA_CRDS_CHART" -n kora-system
helm template kora "$KORA_CHART" -n kora-system -f kora.yaml -f standalone.yaml \
  --show-only templates/capture/installer.yaml | kubectl create -f -
kubectl -n kora-cni rollout status daemonset/kora-cni --timeout=180s
helm install kora "$KORA_CHART" -n kora-system -f kora.yaml -f standalone.yaml \
  --wait --timeout=10m
helm test kora -n kora-system
```

A protected pod created without capture stays in initialization. Inspect installer readiness and the capture check before replacing that pod. Verify a fresh unrelated pod can still reach its own services. Verify that the edge denies unauthenticated requests and that the tenant policy bundle activates before sending work.
