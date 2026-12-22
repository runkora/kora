#!/usr/bin/env bash
# =============================================================================
# redeploy.sh: build, push, and restart a single kora service in the k3d
# cluster. Driven by the per-service registry below so every service uses the
# same entry point, and edge cases (identity's mkcert CA layer, session-manager
# running as a tenant's pool pods, sandbox-base being build-only)
# are encoded in one place instead of scattered across the Makefile.
#
# Usage:
#   scripts/cluster/redeploy.sh <service> [--tenant <slug>] [--build-only] [--no-build]
#
# Examples:
#   scripts/cluster/redeploy.sh identity
#   scripts/cluster/redeploy.sh frontend
#   scripts/cluster/redeploy.sh session-manager --tenant example
#   scripts/cluster/redeploy.sh sandbox-base --build-only   # build & push only
#
# To add a new service, register it in the `service_spec` function below.
# =============================================================================

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT_DIR"

# Colors (matched to Makefile palette).
C_RESET=$'\033[0m'; C_BOLD=$'\033[1m'; C_RED=$'\033[31m'
C_GREEN=$'\033[32m'; C_YELLOW=$'\033[33m'; C_BLUE=$'\033[36m'

log()  { printf "%s\n" "${C_YELLOW}$*${C_RESET}"; }
ok()   { printf "%s\n" "${C_GREEN}✓ $*${C_RESET}"; }
err()  { printf "%s\n" "${C_RED}✗ $*${C_RESET}" >&2; }
info() { printf "%s\n" "${C_BLUE}ℹ $*${C_RESET}"; }

usage() {
  cat <<EOF
${C_BOLD}redeploy.sh${C_RESET}: build, push, and restart a kora service.

Usage:
  $0 <service> [--tenant <slug>] [--build-only] [--no-build]

Services:
$(list_services | sed 's/^/  /')

Flags:
  --tenant <slug>   Target tenant namespace (defaults to 'example' for tenant-scoped services)
  --build-only      Build and push to localhost:5001; skip the kubectl rollout
  --no-build        Skip build+push; only do the kubectl rollout
  --if-missing      Skip the build when the registry already holds the image for this commit (identity: with the current CA)
EOF
}

# ── service registry ──────────────────────────────────────────────────────────
# Each spec is whitespace-separated key=value, lowercase keys.
#
#   dockerfile  Path to the Dockerfile, relative to repo root.
#   context     Build context, relative to repo root.
#   build_arg   Optional --build-arg entries, space-separated KEY=VALUE pairs; empty if
#               not needed. {sha} is the git SHA and {go_version} is GO_VERSION
#               from versions.hcl.
#   image       Image name (without tag); IMAGE=kora-foo → kora-foo:latest.
#   namespace   Cluster namespace. Use {tenant} as a placeholder.
#   workload    Workload kind/name pair (deployment/kora-foo), 'sidecar' or
#               'release' for images with no workload of their own, rolled by
#               re-applying the kora release, or 'pool' for the session-manager's
#               pool and agent pods in the tenant namespace.
#   extra_workloads  Optional space-separated list of additional workloads that
#               run the same image and must be rolled alongside `workload`.
#   post_build  Optional script step run after the base image is built.
#               Currently used only by identity to layer the mkcert CA in.
#   restart     'true' to do a rollout restart, 'false' for build-only services.
#   tenant_default  Optional default tenant slug for {tenant} substitution.
#   values_key  The kora chart values key for this image; the pushed digest is
#               recorded under <values_key>.image.digest in
#               deploy/reference/environments/local.generated.yaml.

service_spec() {
  case "$1" in
    identity)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=identity
image=kora-identity
values_key=identity
namespace=kora-system
workload=deployment/kora-identity
post_build=layer_mkcert_ca
restart=true
EOF
      ;;
    identity-proxy)
      # Rendered into chart-templated system pods and webhook-injected tenant
      # pods; rolled by re-applying the kora release.
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=identity-proxy
image=kora-identity-proxy
values_key=identityProxy
namespace=kora-system
workload=sidecar
restart=true
EOF
      ;;
    workload-identity|envoy-config)
      local values_key=workloadIdentity
      if [ "$1" = envoy-config ]; then values_key=envoy.renderer; fi
      cat <<EOF
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=$1
image=kora-$1
values_key=$values_key
namespace=kora-system
workload=release
restart=true
EOF
      ;;
    cni)
      cat <<'EOF'
dockerfile=Dockerfile.cni
context=.
build_arg=
image=kora-cni
values_key=cni
namespace=kora-cni
workload=release
restart=true
EOF
      ;;
    inference-gateway)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=inference-gateway
image=kora-inference-gateway
values_key=inferenceGateway
namespace=kora-system
workload=deployment/kora-inference-gateway
restart=true
EOF
      ;;
    policy-service)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=policy-service
image=kora-policy-service
values_key=policyService
namespace=kora-system
workload=deployment/kora-policy-service
restart=true
EOF
      ;;
    egress-gateway)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=egress-gateway
image=kora-egress-gateway
values_key=egressGateway
namespace=kora-system
workload=deployment/kora-egress-gateway
restart=true
EOF
      ;;
    agents|kora-agents)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=kora-agents
image=kora-agents
values_key=agents
namespace=kora-system
workload=deployment/kora-agents
restart=true
EOF
      ;;
    frontend)
      cat <<'EOF'
dockerfile=frontend/Dockerfile
context=frontend
build_arg=NEXT_PUBLIC_APP_URL=https://local.runkora.io:8443
image=kora-frontend
values_key=frontend
namespace=kora-system
workload=deployment/kora-frontend
restart=true
EOF
      ;;
    kora-mcp)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=kora-mcp
image=kora-mcp
values_key=koraMcp
namespace=kora-system
workload=deployment/kora-mcp
restart=true
EOF
      ;;
    kora-slack-mcp)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=kora-slack-mcp
image=kora-slack-mcp
values_key=slackMcp
namespace=kora-system
workload=deployment/kora-slack-mcp
restart=true
EOF
      ;;
    kora-triggers)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=kora-triggers
image=kora-triggers
values_key=triggers
namespace=kora-system
workload=deployment/kora-triggers
restart=true
EOF
      ;;
    kora-events)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=kora-events
image=kora-events
values_key=koraEvents
namespace=kora-system
workload=deployment/kora-events
restart=true
EOF
      ;;
    skills-service)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=skills-service
image=kora-skills-service
values_key=skillsService
namespace=kora-system
workload=deployment/kora-skills-service
restart=true
EOF
      ;;
    tool-gateway)
      # The publisher runs the same kora-tool-gateway image in a different mode,
      # so it must be rolled with the gateway or it keeps serving the old build.
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=tool-gateway
image=kora-tool-gateway
values_key=toolGateway
namespace=kora-system
workload=deployment/kora-tool-gateway
extra_workloads=deployment/kora-tool-gateway-publisher
restart=true
EOF
      ;;
    migrate)
      # Runs as a pre-upgrade hook Job, not a Deployment; re-applying the kora
      # release with the new digest fires the hook.
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=migrate
image=kora-migrate
values_key=migrate
namespace=kora-system
workload=release
restart=true
EOF
      ;;
    operator)
      cat <<'EOF'
dockerfile=Dockerfile.operator
context=.
build_arg=
image=kora-operator
values_key=operator
namespace=kora-system
workload=deployment/kora-operator
restart=true
EOF
      ;;
    example)
      cat <<'EOF'
dockerfile=backend/Dockerfile
context=backend
build_arg=SERVICE=example
image=kora-example
namespace=
workload=on-demand
restart=false
EOF
      ;;
    session-manager)
      # The tenant's pool pods and the agent pods bound from them
      # (docs/adr/2026-11-22-agent-cold-tier.md). Only kora-agents writes the
      # pool Deployment, so the pods are replaced on the pushed :latest tag.
      cat <<'EOF'
dockerfile=backend/Dockerfile.session-manager
context=backend
build_arg=
image=kora-session-manager
namespace=kora-tenant-{tenant}
workload=pool
restart=true
tenant_default=example
EOF
      ;;
    sandbox-mount)
      # A chart DaemonSet in its own namespace, rolled by re-applying the kora release.
      cat <<'EOF'
dockerfile=backend/Dockerfile.sandbox-mount
context=backend
build_arg=
image=kora-sandbox-mount
values_key=sandboxMount
namespace=
workload=release
restart=true
EOF
      ;;
    sandbox-base)
      # Sandbox pods are created on demand and have no long-lived workload. The
      # operator resolves the new digest and the next sandbox picks it up.
      cat <<'EOF'
dockerfile=backend/Dockerfile.sandbox-exec
context=backend
build_arg=SANDBOX_BASE_VERSION={sha} GO_VERSION={go_version}
image=kora-sandbox-base
namespace=
workload=on-demand
restart=false
EOF
      ;;
    *) return 1 ;;
  esac
}

list_services() {
  cat <<'EOF'
identity            (deployment, kora-system, +mkcert CA layer)
identity-proxy      (sidecar; restart by deleting injected pods)
workload-identity   (issuer and workload helper)
envoy-config        (Envoy bootstrap renderer)
cni                 (CNI installer and pod capture check)
inference-gateway   (deployment, kora-system)
policy-service      (deployment, kora-system)
egress-gateway      (deployment, kora-system)
agents              (deployment, kora-system)
frontend            (deployment, kora-system)
kora-mcp            (deployment, kora-system)
kora-slack-mcp      (deployment, kora-system; 0 replicas until a Slack integration uses it)
tool-gateway        (deployment, kora-system; also rolls the publisher)
kora-triggers       (deployment, kora-system)
kora-events         (deployment, kora-system)
skills-service      (deployment, kora-system)
migrate             (hook Job; re-applies the kora release so the schema migration runs)
operator            (deployment, kora-system)
example             (build-only)
session-manager     (pool and agent pods, kora-tenant-<TENANT>)
sandbox-mount       (node agent DaemonSet; re-applies the kora release)
sandbox-base        (build-only; picked up by next sandbox)
EOF
}

# ── rollout ───────────────────────────────────────────────────────────────────

# Pin one workload to the exact digest we just pushed. Deterministic (kubelet
# always pulls exactly this image) and surfaces the running version in
# `kubectl describe`. Falls back to a plain rollout restart if we can't resolve
# the digest (e.g. registry hiccup). Reads $NAMESPACE/$IMAGE/$DIGEST/$GIT_SHA.
pin_workload() {
  local workload="$1"
  local kind="${workload%%/*}"
  local name="${workload##*/}"
  local containers container_name current

  # `|| true`: under `set -euo pipefail` a missing workload would otherwise kill
  # the script mid-run with no message; reachable when a chart hasn't created
  # the Deployment yet, or on a cluster predating an extra_workloads entry.
  containers=$(kubectl get "$kind" "$name" -n "$NAMESPACE" \
    -o jsonpath='{range .spec.template.spec.containers[*]}{.name} {.image}{"\n"}{end}' 2>/dev/null || true)
  if [ -z "$containers" ]; then
    info "$workload not found in $NAMESPACE; skipping rollout"
    return 0
  fi

  # Match the container running *this* image rather than taking the first one.
  # The publisher uses the tool gateway image under a different workload name.
  container_name=$(printf '%s\n' "$containers" | grep -E "/${IMAGE}[@:]" | awk '{print $1; exit}' || true)
  if [ -z "$container_name" ]; then
    container_name=$(printf '%s\n' "$containers" | awk 'NF {print $1; exit}')
  fi

  if [ -n "$DIGEST" ] && [ -n "$container_name" ]; then
    # Skip the rollout entirely when the workload is already pinned to this
    # exact digest. Saves ~30s of pod churn on a no-op redeploy. Even with
    # source unchanged, Docker often produces a fresh manifest digest because
    # the runtime-stage export isn't deterministic (timestamps, layer order).
    current=$(printf '%s\n' "$containers" | awk -v c="$container_name" '$1 == c {print $2; exit}')
    if [ "$current" = "kora-registry:5001/$IMAGE@$DIGEST" ]; then
      ok "$workload already at $IMAGE@${DIGEST:0:19}; no rollout needed"
      return 0
    fi
    log "Pinning $workload ($container_name) to $IMAGE@${DIGEST:0:19}..."
    # Push uses localhost:5001 (host perspective) but cluster nodes resolve
    # the registry as kora-registry:5001. Digests are content-addressed so
    # they're identical from either side.
    kubectl set image "$workload" \
      "$container_name=kora-registry:5001/$IMAGE@$DIGEST" \
      -n "$NAMESPACE"
  else
    log "Restarting $workload in $NAMESPACE (digest unavailable)..."
    kubectl rollout restart "$workload" -n "$NAMESPACE"
  fi
  kubectl rollout status "$workload" -n "$NAMESPACE" --timeout=180s
  ok "$workload updated to $IMAGE:$GIT_SHA"
}

# ── post-build hooks ──────────────────────────────────────────────────────────

require_ca_file() {
  if [ ! -f secrets/mkcert-ca.pem ]; then
    err "secrets/mkcert-ca.pem not found. The identity image needs it to verify Dex."
    echo "  Run: make setup-tls" >&2
    exit 1
  fi
}

# A registry tag that names the CA file the identity image was built with, so a
# changed or newly added CA reads as a missing image and gets rebuilt.
ca_tag() {
  printf 'ca-%s' "$(cksum < secrets/mkcert-ca.pem | cut -d' ' -f1)"
}

# `docker buildx imagetools inspect --format` is unreliable across versions,
# so grep the default output for the Digest line. awk reads to the end rather
# than exiting at the first match: an early exit closes the pipe while buildx
# is still writing, and under pipefail the script dies with buildx's status 255.
# A missing image prints nothing and must not trip set -e.
registry_digest() {
  docker buildx imagetools inspect "$1" 2>/dev/null | awk '/^Digest:/ {print $2}' || true
}

layer_mkcert_ca() {
  require_ca_file
  log "Layering mkcert CA into kora-identity for local Dex TLS trust..."
  # The base image runs as uid 65532; update-ca-certificates needs root to
  # write /etc/ssl/certs, so switch for that step and drop back.
  printf 'FROM kora-identity:latest\nUSER 0\nCOPY mkcert-ca.pem /usr/local/share/ca-certificates/mkcert-ca.crt\nRUN update-ca-certificates\nUSER 65532:65532\n' | \
    docker build -t kora-identity:latest -f - secrets/
  ok "kora-identity:latest (with mkcert CA)"
}

# ── argument parsing ──────────────────────────────────────────────────────────

SERVICE=""
TENANT=""
BUILD_ONLY=0
NO_BUILD=0
IF_MISSING=0

while [ $# -gt 0 ]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --tenant) TENANT="$2"; shift 2 ;;
    --build-only) BUILD_ONLY=1; shift ;;
    --no-build) NO_BUILD=1; shift ;;
    --if-missing) IF_MISSING=1; shift ;;
    --) shift; break ;;
    -*) err "Unknown flag: $1"; usage; exit 2 ;;
    *)
      if [ -z "$SERVICE" ]; then SERVICE="$1"; else err "Unexpected arg: $1"; exit 2; fi
      shift
      ;;
  esac
done

if [ -z "$SERVICE" ]; then
  usage
  exit 1
fi

if ! SPEC="$(service_spec "$SERVICE")"; then
  err "Unknown service: $SERVICE"
  echo
  echo "Known services:"
  list_services | sed 's/^/  /'
  exit 1
fi

# Parse spec.
DOCKERFILE=""; CONTEXT=""; BUILD_ARG=""; IMAGE=""; NAMESPACE=""
WORKLOAD=""; EXTRA_WORKLOADS=""; POST_BUILD=""; RESTART=""; TENANT_DEFAULT=""; VALUES_KEY=""
while IFS='=' read -r k v; do
  [ -z "$k" ] && continue
  case "$k" in
    dockerfile) DOCKERFILE="$v" ;;
    context) CONTEXT="$v" ;;
    build_arg) BUILD_ARG="$v" ;;
    image) IMAGE="$v" ;;
    namespace) NAMESPACE="$v" ;;
    workload) WORKLOAD="$v" ;;
    extra_workloads) EXTRA_WORKLOADS="$v" ;;
    post_build) POST_BUILD="$v" ;;
    restart) RESTART="$v" ;;
    tenant_default) TENANT_DEFAULT="$v" ;;
    values_key) VALUES_KEY="$v" ;;
  esac
done <<< "$SPEC"

# Default tenant if not provided but service needs one.
if [ -z "$TENANT" ] && [ -n "$TENANT_DEFAULT" ]; then
  TENANT="$TENANT_DEFAULT"
fi
# Substitute placeholders.
NAMESPACE="${NAMESPACE//\{tenant\}/$TENANT}"
WORKLOAD="${WORKLOAD//\{tenant\}/$TENANT}"
EXTRA_WORKLOADS="${EXTRA_WORKLOADS//\{tenant\}/$TENANT}"

if [[ "$NAMESPACE" == *"{tenant}"* ]] || [[ "$WORKLOAD" == *"{tenant}"* ]] || [[ "$EXTRA_WORKLOADS" == *"{tenant}"* ]]; then
  err "Service '$SERVICE' requires --tenant <slug>"
  exit 1
fi

# Fail before the build, not after it, when the identity image has no CA to layer.
if [ "$POST_BUILD" = layer_mkcert_ca ] && [ "$NO_BUILD" -eq 0 ]; then
  require_ca_file
fi

# ── preflight ─────────────────────────────────────────────────────────────────
# Without this, a stopped registry surfaces as a raw
# `dial tcp [::1]:5001: connect: connection refused` from `docker push`.
if ! docker ps --format '{{.Names}}' 2>/dev/null | grep -qx "kora-registry"; then
  err "The local image registry (kora-registry) is not running."
  echo "  It runs in Docker Compose. Start it with: make dev-up" >&2
  exit 1
fi
# Every kubectl and helmfile call below uses the current context. Refuse
# anything but the local cluster: a default context left on a shared cluster
# would receive the rollout. KORA_KUBE_CONTEXT overrides the expected name.
EXPECTED_CONTEXT="${KORA_KUBE_CONTEXT:-k3d-kora-local}"
CURRENT_CONTEXT="$(kubectl config current-context 2>/dev/null || echo '<none>')"
if [ "$CURRENT_CONTEXT" != "$EXPECTED_CONTEXT" ]; then
  err "kubectl context is '$CURRENT_CONTEXT', expected '$EXPECTED_CONTEXT'."
  echo "  Run with KUBECONFIG pointed at the local cluster, or set KORA_KUBE_CONTEXT." >&2
  exit 1
fi
if ! kubectl cluster-info >/dev/null 2>&1; then
  err "No reachable Kubernetes cluster for context '$CURRENT_CONTEXT'."
  echo "  Bring the cluster up with 'make up'." >&2
  exit 1
fi

# ── build + push ──────────────────────────────────────────────────────────────

# git-sha tag for this build; both :latest and :<sha> get pushed, and rollouts
# use the @sha256 digest so kubectl describe shows the actual image and there's
# no chance of pulling a stale :latest. SHA may include "-dirty" if the worktree
# has uncommitted changes; that's intentional, the image differs from HEAD.
GIT_SHA="$(git -C "$ROOT_DIR" rev-parse --short HEAD 2>/dev/null || echo unknown)"
if [ -n "$(git -C "$ROOT_DIR" status --porcelain 2>/dev/null)" ]; then
  GIT_SHA="${GIT_SHA}-dirty"
fi

DIGEST=""

# The registry outlives the cluster and other clones push to it, so :latest may
# hold another commit. Point it back at this commit's image. The digest is
# recorded below. A -dirty or unknown tag does not track edits, so those trees build.
# The identity image also has to carry the current CA file: its CA tag must name the same image.
COMMIT_DIGEST=""
if [ "$IF_MISSING" -eq 1 ] && [[ "$GIT_SHA" != *-dirty && "$GIT_SHA" != unknown ]]; then
  COMMIT_DIGEST="$(registry_digest "localhost:5001/$IMAGE:$GIT_SHA")"
  if [ "$POST_BUILD" = layer_mkcert_ca ] && [ "$COMMIT_DIGEST" != "$(registry_digest "localhost:5001/$IMAGE:$(ca_tag)")" ]; then
    COMMIT_DIGEST=""
  fi
fi
if [ -n "$COMMIT_DIGEST" ]; then
  NO_BUILD=1
  if [ "$COMMIT_DIGEST" != "$(registry_digest "localhost:5001/$IMAGE:latest")" ]; then
    docker buildx imagetools create -t "localhost:5001/$IMAGE:latest" "localhost:5001/$IMAGE:$GIT_SHA"
  fi
  info "$IMAGE:$GIT_SHA already in the registry; skipping the build"
fi

if [ "$NO_BUILD" -eq 0 ]; then
  log "Building $IMAGE:$GIT_SHA from $DOCKERFILE (context=$CONTEXT)..."
  # The frontend shows the version it was built from.
  build_args=(--build-arg "KORA_VERSION=$GIT_SHA")
  GO_VERSION="$(sed -n 's/^GO_VERSION *= *"\(.*\)"/\1/p' versions.hcl)"
  for arg in $BUILD_ARG; do
    arg="${arg//\{sha\}/$GIT_SHA}"
    build_args+=(--build-arg "${arg//\{go_version\}/$GO_VERSION}")
  done
  docker build "${build_args[@]+"${build_args[@]}"}" \
    -t "$IMAGE:latest" \
    -t "$IMAGE:$GIT_SHA" \
    -f "$DOCKERFILE" "$CONTEXT"
  ok "$IMAGE:latest, $IMAGE:$GIT_SHA"

  if [ -n "$POST_BUILD" ]; then
    "$POST_BUILD"
    # Re-tag git-sha after post-build hook (which rebuilds :latest).
    docker tag "$IMAGE:latest" "$IMAGE:$GIT_SHA"
  fi

  log "Pushing $IMAGE to localhost:5001 (latest + $GIT_SHA)..."
  docker tag "$IMAGE:latest" "localhost:5001/$IMAGE:latest"
  docker tag "$IMAGE:$GIT_SHA" "localhost:5001/$IMAGE:$GIT_SHA"
  docker push --quiet "localhost:5001/$IMAGE:latest"
  docker push --quiet "localhost:5001/$IMAGE:$GIT_SHA"
  if [ "$POST_BUILD" = layer_mkcert_ca ]; then
    docker tag "$IMAGE:latest" "localhost:5001/$IMAGE:$(ca_tag)"
    docker push --quiet "localhost:5001/$IMAGE:$(ca_tag)"
  fi
  ok "localhost:5001/$IMAGE:{latest,$GIT_SHA}"
fi

# Resolve the pushed digest: it pins the workload below and is recorded for
# Helmfile. Build-only runs (make up's missing-image pass) record it too, or
# a fresh cluster would render digests from the previous registry. Even with
# NO_BUILD=1 the registry is queried for a deterministic reference.
if [ -n "$VALUES_KEY" ] || { [ "$RESTART" = "true" ] && [ "$WORKLOAD" != "on-demand" ]; }; then
  DIGEST="$(registry_digest "localhost:5001/$IMAGE:latest")"
fi

# Record the pushed digest in local.generated.yaml for subsequent Helmfile renders.
GENERATED="$ROOT_DIR/deploy/reference/environments/local.generated.yaml"
if [ -n "$DIGEST" ] && [ -n "$VALUES_KEY" ]; then
  [ -f "$GENERATED" ] || echo "{}" > "$GENERATED"
  yq -i ".${VALUES_KEY}.image.digest = \"${DIGEST}\"" "$GENERATED"
fi

# ── restart ───────────────────────────────────────────────────────────────────

if [ "$BUILD_ONLY" -eq 1 ]; then
  ok "$SERVICE built and pushed (build-only); tag $GIT_SHA"
  exit 0
fi

if [ "$RESTART" != "true" ]; then
  ok "$SERVICE built and pushed; no long-lived workload to restart (picked up on next run)"
  exit 0
fi

case "$WORKLOAD" in
  sidecar|release)
    # Sidecars are referenced by chart templates and the operator's injection
    # config; hook Jobs run on upgrade. Re-applying the release with the new
    # digest rolls system pods (tenant pods on next creation) or fires the hook.
    log "Re-applying the kora release with the new $SERVICE digest..."
    (cd "$ROOT_DIR/deploy/reference" && helmfile -e local apply --selector name=kora)
    # Recorded only once the hook has run: `make redeploy` skips the migrate
    # rebuild while this hash matches the tree.
    if [ "$SERVICE" = "migrate" ]; then
      yq -i ".migrate.sourceHash = \"$(bash "$ROOT_DIR/scripts/cluster/migrations-hash.sh")\"" "$GENERATED"
    fi
    ok "$SERVICE rolled via the kora release"
    ;;
  on-demand)
    info "$SERVICE has no long-lived workload to restart"
    ;;
  pool)
    # Pool pods run the :latest tag this push replaced, and their ReplicaSet
    # recreates them on it. Each deleted agent pod drains, and the kora-agents
    # scaler binds its replacement from the new pool pods.
    log "Replacing the session-manager pool and agent pods in $NAMESPACE..."
    kubectl delete pods -l runkora.io/pool=true -n "$NAMESPACE" --ignore-not-found --wait=false
    kubectl delete pods -l runkora.io/agent-type -n "$NAMESPACE" --ignore-not-found --wait=false
    ok "$SERVICE pods replaced on $IMAGE:$GIT_SHA"
    ;;
  *)
    pin_workload "$WORKLOAD"
    for extra in $EXTRA_WORKLOADS; do
      pin_workload "$extra"
    done
    ;;
esac
