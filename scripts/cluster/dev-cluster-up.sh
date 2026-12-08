#!/usr/bin/env bash
# =============================================================================
# dev-cluster-up.sh: bring up the kora local k3d development cluster
#
# This script creates the k3d cluster with CoreDNS aliases for the local domain.
# kora services are installed separately via `make cluster-deploy` (Helm).
#
# Prerequisites (install once via make install-tools-cluster):
#   - k3d    >= 5.6
#   - kubectl >= 1.29
#   - helm    >= 3.14
# =============================================================================
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
K3D_CONFIG="${REPO_ROOT}/infrastructure/bootstrap/k3d-config.yaml"

# Derive cluster name directly from k3d-config.yaml so this script never
# diverges from what k3d actually names the cluster.
CLUSTER_NAME="$(grep 'name:' "${K3D_CONFIG}" | head -1 | awk '{print $2}')"
# The k3s image pinned for the cluster. The charts' kubeVersion constraint
# tracks this minor, so a cluster running an older image fails at Helm render.
PINNED_IMAGE="$(grep '^image:' "${K3D_CONFIG}" | head -1 | awk '{print $2}')"

# Terminal colours
GREEN="\033[32m"
YELLOW="\033[33m"
BLUE="\033[36m"
RESET="\033[0m"

step()  { echo -e "\n${BLUE}▶ $*${RESET}"; }
ok()    { echo -e "${GREEN}✓ $*${RESET}"; }
warn()  { echo -e "${YELLOW}⚠ $*${RESET}"; }

# ── Preflight ─────────────────────────────────────────────────────────────
step "Checking prerequisites"
for cmd in k3d kubectl helm docker; do
  if ! command -v "${cmd}" &>/dev/null; then
    echo "  Missing: ${cmd}$([ "${cmd}" != "docker" ] && echo "; run 'make install-tools-cluster'" || echo "")"
    exit 1
  fi
done
ok "All prerequisites present"

# Check for postgres running
if ! docker inspect kora-postgres &>/dev/null; then
  echo "  ERROR: kora-postgres container not found."
  echo "  Start it first:  make dev-up   (or: docker compose up -d postgres)"
  exit 1
fi

# ── inotify headroom ──────────────────────────────────────────────────────
# Every meshed pod, the kubelet, and each kora service that hot-reloads a
# ConfigMap opens inotify instances. Docker's Linux VM ships with
# fs.inotify.max_user_instances=128, which a full kora cluster exhausts.
# kora-identity then cannot watch the tenant registry ("too many open files"),
# never picks up the tenant, and `make auth` fails with oidc_not_configured.
#
# The k3d nodes are containers sharing the VM's kernel, so raising it once from a
# privileged container fixes every node. It does not survive a VM restart, which
# is why this runs on every cluster creation.
INOTIFY_MIN_INSTANCES=1024

step "Ensuring inotify headroom in the Docker VM"
current="$(docker run --rm --privileged alpine:3.20 sysctl -n fs.inotify.max_user_instances 2>/dev/null || echo 0)"
if [ "${current}" -ge "${INOTIFY_MIN_INSTANCES}" ] 2>/dev/null; then
  ok "fs.inotify.max_user_instances=${current}"
elif docker run --rm --privileged alpine:3.20 \
    sysctl -w "fs.inotify.max_user_instances=${INOTIFY_MIN_INSTANCES}" >/dev/null 2>&1; then
  ok "fs.inotify.max_user_instances raised ${current} -> ${INOTIFY_MIN_INSTANCES}"
else
  warn "Could not raise fs.inotify.max_user_instances (currently ${current})."
  warn "ConfigMap hot-reload may fail with 'too many open files'."
fi

# ── Create k3d cluster ────────────────────────────────────────────────────
step "Creating k3d cluster '${CLUSTER_NAME}'"
if k3d cluster list | awk '{print $1}' | grep -qx "${CLUSTER_NAME}"; then
  # Creation is skipped for an existing cluster, so a k3s bump in
  # k3d-config.yaml never reaches a cluster created before it. The charts
  # then refuse to render ("chart requires kubeVersion ..."). Catch the drift
  # here, where the fix is obvious, instead of in a Helm error.
  server_node="k3d-${CLUSTER_NAME}-server-0"
  if ! running_image="$(docker inspect "${server_node}" --format '{{.Config.Image}}' 2>/dev/null)" \
    || [ -z "${running_image}" ]; then
    # Not drift: the node cannot be inspected at all. Do not suggest `make
    # reset` here; that would delete a cluster that may be healthy.
    echo "  ERROR: cluster '${CLUSTER_NAME}' is registered with k3d but '${server_node}' cannot be inspected."
    echo "  Check that Docker is running and the node exists:"
    echo "    docker ps -a --filter name=k3d-${CLUSTER_NAME}"
    exit 1
  fi
  if [ -n "${PINNED_IMAGE}" ] && [ "${running_image}" != "${PINNED_IMAGE}" ]; then
    echo "  ERROR: cluster '${CLUSTER_NAME}' runs ${running_image}, but k3d-config.yaml pins ${PINNED_IMAGE}."
    echo "  The charts require the pinned Kubernetes minor, so deploys will fail until the cluster is recreated."
    echo "  Recreate it (keeps Postgres and Redis data, rebuilds every image):"
    echo "    make reset"
    exit 1
  fi
  warn "Cluster '${CLUSTER_NAME}' already exists: skipping creation"
else
  # Inside a pod 127.0.0.1 is the pod itself, so the local domain's public
  # records are useless there. k3d writes these aliases into CoreDNS NodeHosts,
  # next to the kora-network containers (Postgres, Redis, Dex) it adds itself.
  # The Makefile sets KORA_LOCAL_DOMAIN. The fallback serves a direct run.
  DOMAIN="${KORA_LOCAL_DOMAIN:-local.runkora.io}"
  DOCKER_BRIDGE_IP="$(docker network inspect kora-network --format '{{(index .IPAM.Config 0).Gateway}}' 2>/dev/null || true)"
  DEX_IP="$(docker inspect kora-dex --format '{{with index .NetworkSettings.Networks "kora-network"}}{{.IPAddress}}{{end}}' 2>/dev/null || true)"
  if [[ -z "${DOCKER_BRIDGE_IP}" || -z "${DEX_IP}" ]]; then
    echo "  ERROR: could not read the kora-network gateway or the kora-dex IP. Run: make dev-up"
    exit 1
  fi
  k3d cluster create --config "${K3D_CONFIG}" \
    --host-alias "${DEX_IP}:dex.${DOMAIN}" \
    --host-alias "${DOCKER_BRIDGE_IP}:${DOMAIN},api.${DOMAIN}"
  ok "Cluster created: dex.${DOMAIN} → ${DEX_IP}, ${DOMAIN} and api.${DOMAIN} → ${DOCKER_BRIDGE_IP}"
fi

# A cluster left from an earlier run keeps its k3d entry but can lose its
# kubeconfig context; the skipped-creation path above never rewrites it.
# Re-merge to recover it without a manual delete-and-recreate.
if ! kubectl config get-contexts "k3d-${CLUSTER_NAME}" &>/dev/null; then
  step "Restoring kubeconfig context for '${CLUSTER_NAME}'"
  if ! k3d kubeconfig merge "${CLUSTER_NAME}" --kubeconfig-merge-default >/dev/null; then
    echo "  ERROR: failed to merge kubeconfig for cluster '${CLUSTER_NAME}'."
    echo "  The cluster may be half-created. Recreate it cleanly:"
    echo "    k3d cluster delete ${CLUSTER_NAME} && make dev-cluster"
    exit 1
  fi
fi

if kubectl config get-contexts "k3d-${CLUSTER_NAME}" &>/dev/null; then
  kubectl config use-context "k3d-${CLUSTER_NAME}"
else
  echo "  ERROR: kubectl context 'k3d-${CLUSTER_NAME}' not found after cluster creation."
  echo "  The cluster may be half-created. Recreate it cleanly:"
  echo "    k3d cluster delete ${CLUSTER_NAME} && make dev-cluster"
  exit 1
fi

# ── Summary ───────────────────────────────────────────────────────────────
echo ""
echo -e "${GREEN}══════════════════════════════════════════════════${RESET}"
echo -e "${GREEN}  k3d cluster ready: install kora next          ${RESET}"
echo -e "${GREEN}══════════════════════════════════════════════════${RESET}"
echo ""
echo "  Cluster:       k3d-${CLUSTER_NAME}"
echo "  Context:       k3d-${CLUSTER_NAME}"
echo ""
echo "  Next steps:"
echo ""
echo "    make cluster-platform   # SPIRE, Istio and kora from deploy/reference/helmfile.yaml.gotmpl"
echo "    make cluster-deploy     # build service images + apply workload fixtures"
echo ""
echo "  See deploy/local/README.md for the full annotated sequence."
echo ""
echo "  Other useful commands:"
echo "    kubectl get pods -A"
echo "    helm list -A"
echo "    make dev-cluster-down"
echo ""
